package driver

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"replayd/changeset"
)

var errFake = errors.New("fake app failure")

const (
	bankStore      = "bank"
	inferenceStore = "inference"
	updateHeight   = 2
)

func testValidator(name string, power int64) *cmttypes.Validator {
	return cmttypes.NewValidator(ed25519.GenPrivKeyFromSecret([]byte("replayd test key "+name)).PubKey(), power)
}

func initialValidators() []*cmttypes.Validator {
	return []*cmttypes.Validator{testValidator("a", 10), testValidator("b", 10)}
}

func validatorsAt(height int64) *cmttypes.ValidatorSet {
	validators := initialValidators()
	if height >= updateHeight+2 {
		validators = append(validators, testValidator("c", 10))
	}
	return cmttypes.NewValidatorSet(validators)
}

type fakeApp struct {
	state    map[string]string
	staged   map[string]string
	pending  []changeset.Change
	height   int64
	hash     []byte
	requests []*abci.RequestFinalizeBlock
	tamper   func(height int64, change *changeset.Change)

	dropChanges    bool
	extraEvent     bool
	committed      bool
	failFinalizeAt int64
	failCommitAt   int64
	dropTxResults  bool
	heightDrift    int64
	hashDrift      bool
	paramUpdates   *cmtproto.ConsensusParams
	logText        string
	codespace      string
	mutateRequest  func(*abci.RequestFinalizeBlock)
}

func newFakeApp() *fakeApp {
	return &fakeApp{state: map[string]string{}}
}

func (app *fakeApp) FinalizeBlock(request *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error) {
	if app.failFinalizeAt == request.Height {
		return nil, errFake
	}
	app.requests = append(app.requests, request)
	app.staged = map[string]string{}
	for key, value := range app.state {
		app.staged[key] = value
	}
	app.pending = nil
	response := &abci.ResponseFinalizeBlock{}
	for _, raw := range request.Txs {
		key, value, _ := strings.Cut(string(raw), "=")
		app.write(request.Height, changeset.Change{Store: bankStore, Key: []byte(key), Value: []byte(value)})
		response.TxResults = append(response.TxResults, &abci.ExecTxResult{GasWanted: 10, GasUsed: 5, Data: []byte(key), Log: app.logText, Codespace: app.codespace})
	}
	app.write(request.Height, changeset.Change{Store: inferenceStore, Key: []byte("height"), Value: []byte(strconv.FormatInt(request.Height, 10))})
	if request.Height == updateHeight {
		response.ValidatorUpdates = []abci.ValidatorUpdate{cmttypes.TM2PB.ValidatorUpdate(testValidator("c", 10))}
	}
	if app.extraEvent {
		response.Events = []abci.Event{{Type: "extra"}}
	}
	if request.Height == updateHeight {
		response.ConsensusParamUpdates = app.paramUpdates
	}
	response.AppHash = hashOf(app.staged)
	if app.mutateRequest != nil {
		app.mutateRequest(request)
	}
	if app.dropTxResults {
		response.TxResults = nil
	}
	return response, nil
}

func (app *fakeApp) write(height int64, change changeset.Change) {
	if app.tamper != nil {
		app.tamper(height, &change)
	}
	app.staged[change.Store+"/"+string(change.Key)] = string(change.Value)
	app.pending = append(app.pending, change)
}

func (app *fakeApp) Commit() error {
	if app.failCommitAt == app.height+1 {
		return errFake
	}
	app.state = app.staged
	app.height++
	app.hash = hashOf(app.state)
	app.committed = true
	return nil
}

func (app *fakeApp) LastCommit() (int64, []byte) {
	hash := app.hash
	if app.hashDrift && app.committed {
		hash = append([]byte{0xff}, hash...)
	}
	return app.height + app.heightDrift*boolToInt(app.committed), hash
}

func boolToInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func (app *fakeApp) Validators() ([]*cmttypes.Validator, error) {
	return validatorsAt(app.height + 2).Validators, nil
}

func (app *fakeApp) TakeChanges() ([]changeset.Change, error) {
	if !app.committed {
		return nil, fmt.Errorf("fake app has no commit")
	}
	app.committed = false
	if app.dropChanges {
		return nil, nil
	}
	return app.pending, nil
}

func hashOf(state map[string]string) []byte {
	keys := make([]string, 0, len(state))
	for key := range state {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	hasher := sha256.New()
	for _, key := range keys {
		_, _ = fmt.Fprintf(hasher, "%s=%s\n", key, state[key])
	}
	return hasher.Sum(nil)
}

type fakeChain struct {
	blocks  map[int64]*cmttypes.Block
	results map[int64]*abci.ResponseFinalizeBlock
}

func (chain *fakeChain) Block(height int64) (*cmttypes.Block, error) {
	block, ok := chain.blocks[height]
	if !ok {
		return nil, fmt.Errorf("no block %d", height)
	}
	return block, nil
}

func (chain *fakeChain) Results(height int64) (*abci.ResponseFinalizeBlock, error) {
	response, ok := chain.results[height]
	if !ok {
		return nil, fmt.Errorf("no results %d", height)
	}
	return response, nil
}

func buildChain(last int64) *fakeChain {
	chain := &fakeChain{blocks: map[int64]*cmttypes.Block{}, results: map[int64]*abci.ResponseFinalizeBlock{}}
	scratch := newFakeApp()
	for height := int64(1); height <= last+1; height++ {
		signatures := make([]cmttypes.CommitSig, 0)
		if height > 1 {
			for _, validator := range validatorsAt(height - 1).Validators {
				signatures = append(signatures, cmttypes.CommitSig{BlockIDFlag: cmttypes.BlockIDFlagCommit, ValidatorAddress: validator.Address, Timestamp: time.Unix(height, 0)})
			}
		}
		txs := []cmttypes.Tx{cmttypes.Tx(fmt.Sprintf("k%d=value%d", height, height))}
		block := cmttypes.MakeBlock(height, txs, &cmttypes.Commit{Height: height - 1, Signatures: signatures}, nil)
		block.Time = time.Unix(height, 0).UTC()
		block.ValidatorsHash = validatorsAt(height).Hash()
		block.NextValidatorsHash = validatorsAt(height + 1).Hash()
		block.ProposerAddress = validatorsAt(height).Validators[0].Address
		if previous, ok := chain.results[height-1]; ok {
			block.AppHash = previous.AppHash
			block.LastResultsHash = cmttypes.NewResults(previous.TxResults).Hash()
		}
		chain.blocks[height] = block
		if height > last {
			break
		}
		response, _ := scratch.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Txs: block.Txs.ToSliceOfBytes()})
		_ = scratch.Commit()
		chain.results[height] = response
	}
	return chain
}
