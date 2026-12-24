// Package driver replays blocks into a reference app and a candidate app and compares what they produce at each height.
// See proposals/replayd/README.md.
package driver

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	abci "github.com/cometbft/cometbft/abci/types"
	sm "github.com/cometbft/cometbft/state"
	cmttypes "github.com/cometbft/cometbft/types"

	"replayd/bundle"
	"replayd/changeset"
	"replayd/compare"
	"replayd/layout"
	"replayd/msgindex"
	"replayd/source"
)

// App is the part of an app that the driver drives; the reference and the candidate each implement it.
type App interface {
	// FinalizeBlock executes one block request.
	FinalizeBlock(request *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error)
	// Commit persists the executed block.
	Commit() error
	// LastCommit returns the height and hash of the latest committed state.
	LastCommit() (height int64, hash []byte)
	// Validators returns the validator set that the app's state holds after its latest commit.
	Validators() ([]*cmttypes.Validator, error)
	// TakeChanges returns the store writes of the latest commit.
	TakeChanges() ([]changeset.Change, error)
}

// Config describes one replay of Count heights starting at StartHeight.
// Lines receives one JSON line per replayed height, and OutDir receives divergence/<height>/ on the first divergence.
// Index and Decode, when both are set, record the message types of each block.
type Config struct {
	Source        source.BlockSource
	Reference     App
	Candidate     App
	InitialHeight int64
	StartHeight   int64
	Count         int64
	Lines         io.Writer
	OutDir        string
	Index         *msgindex.Index
	Decode        msgindex.Decoder
}

// Divergence is the first height at which the candidate differs from the reference.
type Divergence struct {
	Height     int64
	Mismatches []string
	BundleDir  string
	First      *changeset.Difference
}

// Result reports a finished replay; Divergence is nil when every height matched.
type Result struct {
	Replayed   int64
	Divergence *Divergence
}

// Names of the checks that compare the reference with the recorded chain.
const (
	CheckAppHash                = "app hash"
	CheckLastResultsHash        = "last results hash"
	CheckRecordedTxResults      = "recorded tx results"
	CheckRecordedEvents         = "recorded events"
	CheckRecordedValidators     = "recorded validator updates"
	CheckRecordedParamUpdates   = "recorded consensus param updates"
	CheckValidatorsHash         = "validators hash"
	CheckNextValidatorsHash     = "next validators hash"
	CheckPreviousValidatorsHash = "previous validators hash"
)

// ChainMismatchError reports that the reference disagrees with the recorded chain, so the replay itself is not trustworthy.
type ChainMismatchError struct {
	Height int64
	Check  string
	Want   string
	Got    string
}

func (err *ChainMismatchError) Error() string {
	return fmt.Sprintf("height %d: %s mismatch: chain has %s, reference produced %s", err.Height, err.Check, err.Want, err.Got)
}

// Run replays the heights and stops at the first divergence or error. It needs the blocks of StartHeight-1 through StartHeight+Count, because the next header carries the expected hashes and the previous one the validator set that signs the first last commit.
// An error before the reference commits a height leaves both apps at the previous height, so the run can resume.
func Run(config Config) (*Result, error) {
	if config.Count <= 0 {
		return nil, errors.New("count must be positive")
	}
	tracker, err := newValidatorTracker(config.Reference)
	if err != nil {
		return nil, err
	}
	if config.StartHeight > config.InitialHeight {
		previous, err := config.Source.Block(config.StartHeight - 1)
		if err != nil {
			return nil, err
		}
		if err := tracker.checkStart(previous); err != nil {
			return nil, err
		}
	}
	block, err := config.Source.Block(config.StartHeight)
	if err != nil {
		return nil, err
	}
	result := &Result{}
	for height := config.StartHeight; height < config.StartHeight+config.Count; height++ {
		nextBlock, err := config.Source.Block(height + 1)
		if err != nil {
			return result, err
		}
		divergence, err := replayHeight(&config, tracker, block, nextBlock)
		if err != nil {
			return result, err
		}
		if divergence != nil {
			result.Divergence = divergence
			return result, nil
		}
		result.Replayed++
		block = nextBlock
	}
	return result, nil
}

func replayHeight(config *Config, tracker *validatorTracker, block, nextBlock *cmttypes.Block) (*Divergence, error) {
	height := block.Height
	if err := tracker.checkHeader(block); err != nil {
		return nil, err
	}
	request, err := buildRequest(block, tracker.last, config.InitialHeight)
	if err != nil {
		return nil, err
	}
	referenceResponse, err := finalize(config.Reference, request)
	if err != nil {
		return nil, fmt.Errorf("reference at height %d: %w", height, err)
	}
	if err := checkAgainstChain(config.Source, block, nextBlock, referenceResponse); err != nil {
		return nil, err
	}
	candidateResponse, err := finalize(config.Candidate, request)
	if err != nil {
		return nil, fmt.Errorf("candidate at height %d: %w", height, err)
	}
	referenceChanges, err := commit(config.Reference, request, referenceResponse)
	if err != nil {
		return nil, fmt.Errorf("reference at height %d: %w", height, err)
	}
	candidateChanges, err := commit(config.Candidate, request, candidateResponse)
	if err != nil {
		return nil, fmt.Errorf("candidate at height %d: %w; the reference is already at height %d", height, err, height)
	}
	referenceSummary, err := compare.Summarize(referenceResponse, referenceChanges)
	if err != nil {
		return nil, err
	}
	candidateSummary, err := compare.Summarize(candidateResponse, candidateChanges)
	if err != nil {
		return nil, err
	}
	line, mismatches := compare.Compare(height, referenceSummary, candidateSummary)
	if err := writeLine(config.Lines, line); err != nil {
		return nil, err
	}
	if config.Index != nil && config.Decode != nil {
		config.Index.Add(height, block.Txs.ToSliceOfBytes(), config.Decode)
	}
	if len(mismatches) > 0 {
		return writeDivergence(config, height, mismatches,
			bundle.Side{Name: layout.ReferenceSide, Changes: referenceChanges, Response: referenceResponse},
			bundle.Side{Name: layout.CandidateSide, Changes: candidateChanges, Response: candidateResponse})
	}
	return nil, tracker.advance(referenceResponse.ValidatorUpdates)
}

// finalize executes the block on a private copy of the request, so one app cannot change what the other receives.
func finalize(app App, request *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error) {
	own, err := cloneRequest(request)
	if err != nil {
		return nil, err
	}
	response, err := app.FinalizeBlock(own)
	if err != nil {
		return nil, fmt.Errorf("FinalizeBlock: %w", err)
	}
	if len(response.TxResults) != len(request.Txs) {
		return nil, fmt.Errorf("FinalizeBlock returned %d tx results for %d txs", len(response.TxResults), len(request.Txs))
	}
	return response, nil
}

// commit persists the executed block and returns the store writes of the commit.
func commit(app App, request *abci.RequestFinalizeBlock, response *abci.ResponseFinalizeBlock) ([]changeset.Change, error) {
	_, previousHash := app.LastCommit()
	if err := app.Commit(); err != nil {
		return nil, fmt.Errorf("Commit: %w", err)
	}
	committedHeight, committedHash := app.LastCommit()
	if committedHeight != request.Height || !bytes.Equal(committedHash, response.AppHash) {
		return nil, fmt.Errorf("committed state %d/%X does not match the FinalizeBlock app hash %X", committedHeight, committedHash, response.AppHash)
	}
	changes, err := app.TakeChanges()
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 && !bytes.Equal(previousHash, response.AppHash) {
		return nil, errors.New("the app hash changed but the capture hook recorded no store writes")
	}
	return changes, nil
}

func cloneRequest(request *abci.RequestFinalizeBlock) (*abci.RequestFinalizeBlock, error) {
	encoded, err := request.Marshal()
	if err != nil {
		return nil, fmt.Errorf("encode the FinalizeBlock request: %w", err)
	}
	clone := &abci.RequestFinalizeBlock{}
	if err := clone.Unmarshal(encoded); err != nil {
		return nil, fmt.Errorf("decode the FinalizeBlock request: %w", err)
	}
	return clone, nil
}

// buildRequest mirrors the request CometBFT builds in BlockExecutor.applyBlock.
func buildRequest(block *cmttypes.Block, lastValidators *cmttypes.ValidatorSet, initialHeight int64) (*abci.RequestFinalizeBlock, error) {
	if block.Height != initialHeight && block.LastCommit.Size() != len(lastValidators.Validators) {
		return nil, fmt.Errorf("height %d: last commit has %d signatures but the validator set at the previous height has %d", block.Height, block.LastCommit.Size(), len(lastValidators.Validators))
	}
	if block.Height != initialHeight {
		for index, signature := range block.LastCommit.Signatures {
			if signature.BlockIDFlag != cmttypes.BlockIDFlagAbsent && !bytes.Equal(signature.ValidatorAddress, lastValidators.Validators[index].Address) {
				return nil, fmt.Errorf("height %d: last commit signature %d is by %X but the tracked validator at that index is %X", block.Height, index, signature.ValidatorAddress, lastValidators.Validators[index].Address)
			}
		}
	}
	return &abci.RequestFinalizeBlock{
		Hash:               block.Hash(),
		NextValidatorsHash: block.NextValidatorsHash,
		ProposerAddress:    block.ProposerAddress,
		Height:             block.Height,
		Time:               block.Time,
		DecidedLastCommit:  sm.BuildLastCommitInfo(block, lastValidators, initialHeight),
		Misbehavior:        block.Evidence.Evidence.ToABCI(),
		Txs:                block.Txs.ToSliceOfBytes(),
	}, nil
}

// checkAgainstChain proves the reference matches the chain: the next header carries the app hash and the results hash of this height, and /block_results records the rest of the response.
func checkAgainstChain(blocks source.BlockSource, block, nextBlock *cmttypes.Block, response *abci.ResponseFinalizeBlock) error {
	height := block.Height
	if !bytes.Equal(response.AppHash, nextBlock.AppHash) {
		return &ChainMismatchError{Height: height, Check: CheckAppHash, Want: hex.EncodeToString(nextBlock.AppHash), Got: hex.EncodeToString(response.AppHash)}
	}
	resultsHash := cmttypes.NewResults(response.TxResults).Hash()
	if !bytes.Equal(resultsHash, nextBlock.LastResultsHash) {
		return &ChainMismatchError{Height: height, Check: CheckLastResultsHash, Want: hex.EncodeToString(nextBlock.LastResultsHash), Got: hex.EncodeToString(resultsHash)}
	}
	recorded, err := blocks.Results(height)
	if err != nil {
		return err
	}
	got, err := compare.Summarize(response, nil)
	if err != nil {
		return err
	}
	want, err := compare.Summarize(recorded, nil)
	if err != nil {
		return err
	}
	if !slices.Equal(got.Txs, want.Txs) {
		return &ChainMismatchError{Height: height, Check: CheckRecordedTxResults, Want: fmt.Sprint(want.Txs), Got: fmt.Sprint(got.Txs)}
	}
	for _, check := range []struct{ name, want, got string }{
		{CheckRecordedEvents, want.EventsSHA256, got.EventsSHA256},
		{CheckRecordedValidators, want.ValidatorUpdatesSHA256, got.ValidatorUpdatesSHA256},
		{CheckRecordedParamUpdates, want.ConsensusParamUpdatesSHA256, got.ConsensusParamUpdatesSHA256},
	} {
		if check.got != check.want {
			return &ChainMismatchError{Height: height, Check: check.name, Want: check.want, Got: check.got}
		}
	}
	return nil
}

func writeDivergence(config *Config, height int64, mismatches []string, reference, candidate bundle.Side) (*Divergence, error) {
	first := changeset.FirstDifference(reference.Changes, candidate.Changes)
	dir, err := bundle.Write(config.OutDir, height, mismatches, first, reference, candidate)
	if err != nil {
		return nil, err
	}
	return &Divergence{Height: height, Mismatches: mismatches, BundleDir: dir, First: first}, nil
}

func writeLine(writer io.Writer, line compare.Line) error {
	encoded, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode line for height %d: %w", line.Height, err)
	}
	if _, err := writer.Write(append(encoded, '\n')); err != nil {
		return fmt.Errorf("write line for height %d: %w", line.Height, err)
	}
	return nil
}
