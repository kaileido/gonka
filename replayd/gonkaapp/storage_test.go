package gonkaapp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	inferenceapp "github.com/productscience/inference/app"
	inferencemodule "github.com/productscience/inference/x/inference/module"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"replayd/changeset"
	"replayd/compare"
)

// The bank store's keys in the application database start with bankStorePrefix, and IAVL keeps its fast-node index under the next byte fastNodeKeyPrefix.
const (
	senderCount       = 2
	sendersBalance    = 1_000_000_000
	sendAmount        = 1_000
	sendGasLimit      = 200_000
	sendFeeAmount     = 5_000_000
	firstSendHeight   = 2
	lastSendHeight    = 5
	blockInterval     = 5 * time.Second
	valueFlipMask     = 0xFF
	bankStorePrefix   = "s/k:bank/"
	fastNodeKeyPrefix = 'f'
)

var genesisTime = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

func senderKeys() []*secp256k1.PrivKey {
	keys := make([]*secp256k1.PrivKey, senderCount)
	for index := range keys {
		keys[index] = secp256k1.GenPrivKeyFromSecret([]byte{'s', 't', 'o', 'r', 'a', 'g', 'e', ' ', 't', 'e', 's', 't', ' ', 'k', 'e', 'y', byte(index)})
	}
	return keys
}

// fundedGenesisBytes extends the genesis of genesisBytes with accounts and balances for the senders.
func fundedGenesisBytes(t testing.TB, app *App, consensusKey *ed25519.PrivKey, senders []*secp256k1.PrivKey) []byte {
	t.Helper()
	var genesis map[string]json.RawMessage
	if err := json.Unmarshal(genesisBytes(t, app, consensusKey), &genesis); err != nil {
		t.Fatal(err)
	}
	codec := app.app.AppCodec()
	var auth authtypes.GenesisState
	codec.MustUnmarshalJSON(genesis[authtypes.ModuleName], &auth)
	var bank banktypes.GenesisState
	codec.MustUnmarshalJSON(genesis[banktypes.ModuleName], &bank)
	for _, sender := range senders {
		address := sdk.AccAddress(sender.PubKey().Address())
		account, err := codectypes.NewAnyWithValue(authtypes.NewBaseAccountWithAddress(address))
		if err != nil {
			t.Fatal(err)
		}
		auth.Accounts = append(auth.Accounts, account)
		bank.Balances = append(bank.Balances, banktypes.Balance{
			Address: address.String(),
			Coins:   sdk.NewCoins(sdk.NewInt64Coin(inferencetypes.BaseCoin, sendersBalance)),
		})
	}
	genesis[authtypes.ModuleName] = codec.MustMarshalJSON(&auth)
	genesis[banktypes.ModuleName] = codec.MustMarshalJSON(&bank)
	encoded, err := json.Marshal(genesis)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func openFundedChain(t testing.TB, options Options, consensusKey *ed25519.PrivKey, senders []*secp256k1.PrivKey) *App {
	t.Helper()
	options.Home = t.TempDir()
	options.ChainID = testChainID
	app, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	consensusParams := cmttypes.DefaultConsensusParams().ToProto()
	if _, err := app.app.InitChain(&abci.RequestInitChain{
		ChainId:         testChainID,
		Time:            genesisTime,
		AppStateBytes:   fundedGenesisBytes(t, app, consensusKey, senders),
		ConsensusParams: &consensusParams,
	}); err != nil {
		t.Fatal(err)
	}
	return app
}

// hasFastNodeIndex reports whether the app's database holds the IAVL fast-node index of the bank store.
func hasFastNodeIndex(t *testing.T, app *App) bool {
	t.Helper()
	start := []byte(bankStorePrefix + string(rune(fastNodeKeyPrefix)))
	end := []byte(bankStorePrefix + string(rune(fastNodeKeyPrefix+1)))
	iterator, err := app.db.Iterator(start, end)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = iterator.Close() }()
	return iterator.Valid()
}

// signedSend returns a signed bank send of sendAmount from the sender to the recipient.
func signedSend(t testing.TB, app *App, sender *secp256k1.PrivKey, recipient sdk.AccAddress, sequence uint64) []byte {
	t.Helper()
	from := sdk.AccAddress(sender.PubKey().Address())
	height, _ := app.LastCommit()
	state := sdk.NewContext(app.app.CommitMultiStore().CacheMultiStore(), cmtproto.Header{ChainID: testChainID, Height: height}, false, log.NewNopLogger())
	account := app.app.AccountKeeper.GetAccount(state, from)
	if account == nil {
		t.Fatalf("no account for %s", from)
	}
	builder := app.app.TxConfig().NewTxBuilder()
	if err := builder.SetMsgs(banktypes.NewMsgSend(from, recipient, sdk.NewCoins(sdk.NewInt64Coin(inferencetypes.BaseCoin, sendAmount)))); err != nil {
		t.Fatal(err)
	}
	builder.SetGasLimit(sendGasLimit)
	builder.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin(inferencetypes.BaseCoin, sendFeeAmount)))
	signature := signing.SignatureV2{PubKey: sender.PubKey(), Data: &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT}, Sequence: sequence}
	if err := builder.SetSignatures(signature); err != nil {
		t.Fatal(err)
	}
	signBytes, err := authsigning.GetSignBytesAdapter(context.Background(), app.app.TxConfig().SignModeHandler(), signing.SignMode_SIGN_MODE_DIRECT, authsigning.SignerData{
		Address: from.String(), ChainID: testChainID, AccountNumber: account.GetAccountNumber(), Sequence: sequence, PubKey: sender.PubKey(),
	}, builder.GetTx())
	if err != nil {
		t.Fatal(err)
	}
	signature.Data = &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT, Signature: mustSign(t, sender, signBytes)}
	if err := builder.SetSignatures(signature); err != nil {
		t.Fatal(err)
	}
	encoded, err := app.app.TxConfig().TxEncoder()(builder.GetTx())
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func mustSign(t testing.TB, key *secp256k1.PrivKey, message []byte) []byte {
	t.Helper()
	signature, err := key.Sign(message)
	if err != nil {
		t.Fatal(err)
	}
	return signature
}

// commitBlock runs one block through FinalizeBlock and Commit and returns the response and the store writes.
func commitBlock(t testing.TB, app *App, height int64, proposer []byte, transactions [][]byte) (*abci.ResponseFinalizeBlock, []changeset.Change) {
	t.Helper()
	response, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{
		Height: height, Txs: transactions, ProposerAddress: proposer, Time: genesisTime.Add(time.Duration(height) * blockInterval),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	changes, err := app.TakeChanges()
	if err != nil {
		t.Fatal(err)
	}
	return response, changes
}

// Test flow:
// 1. Open two apps from one genesis with funded secp256k1 accounts: goleveldb with fast node off and the SDK default IAVL cache, and Pebble with fast node on and the shipped IAVL cache size.
// 2. Both apps run an empty block and then blocks that each carry one signed bank send per account, fee included, and every transaction succeeds.
// 3. At every height the committed app hash, the transaction results with their gas, the events and the store writes of the two apps are equal.
// 4. After the blocks only the Pebble app holds the IAVL fast-node index, so the two apps really ran with different storage settings.
// 5. Changing one value byte of the Pebble app's store writes is reported as a mismatch, so the comparison would catch a storage-dependent write.
func TestStorageSettingsLeaveTheAppHashAndWritesUnchanged(t *testing.T) {
	inferencemodule.IgnoreDuplicateDenomRegistration = true
	consensusKey := ed25519.GenPrivKeyFromSecret([]byte("replayd storage test validator"))
	senders := senderKeys()
	recipient := sdk.AccAddress(secp256k1.GenPrivKeyFromSecret([]byte("storage test recipient")).PubKey().Address())
	proposer := consensusKey.PubKey().Address()
	reference := openFundedChain(t, Options{DBBackend: dbm.GoLevelDBBackend, IAVLDisableFastNode: true, IAVLCacheSize: int(serverconfig.DefaultConfig().IAVLCacheSize)}, consensusKey, senders)
	candidate := openFundedChain(t, Options{DBBackend: dbm.PebbleDBBackend, IAVLDisableFastNode: false, IAVLCacheSize: inferenceapp.DefaultIAVLCacheSize}, consensusKey, senders)
	if _, ok := reference.db.(*dbm.GoLevelDB); !ok {
		t.Fatalf("reference database is %T", reference.db)
	}
	if _, ok := candidate.db.(*dbm.PebbleDB); !ok {
		t.Fatalf("candidate database is %T", candidate.db)
	}

	var lastReference compare.Summary
	var lastCandidateResponse *abci.ResponseFinalizeBlock
	var lastCandidateChanges []changeset.Change
	for height := int64(1); height <= lastSendHeight; height++ {
		var referenceTxs, candidateTxs [][]byte
		if height >= firstSendHeight {
			for index, sender := range senders {
				sequence := uint64(height - firstSendHeight)
				referenceTxs = append(referenceTxs, signedSend(t, reference, sender, recipient, sequence))
				candidateTxs = append(candidateTxs, signedSend(t, candidate, sender, recipient, sequence))
				if !bytes.Equal(referenceTxs[index], candidateTxs[index]) {
					t.Fatalf("height %d sender %d: the two apps were given different transactions", height, index)
				}
			}
		}
		referenceResponse, referenceChanges := commitBlock(t, reference, height, proposer, referenceTxs)
		candidateResponse, candidateChanges := commitBlock(t, candidate, height, proposer, candidateTxs)
		if len(referenceResponse.TxResults) != len(referenceTxs) {
			t.Fatalf("height %d: %d results for %d transactions", height, len(referenceResponse.TxResults), len(referenceTxs))
		}
		for _, result := range append(slices.Clone(referenceResponse.TxResults), candidateResponse.TxResults...) {
			if result.Code != 0 || result.GasUsed == 0 {
				t.Fatalf("height %d: transaction failed or used no gas: code %d, gas %d, log %q", height, result.Code, result.GasUsed, result.Log)
			}
		}
		referenceHeight, referenceHash := reference.LastCommit()
		candidateHeight, candidateHash := candidate.LastCommit()
		if referenceHeight != height || candidateHeight != height || !bytes.Equal(referenceHash, candidateHash) {
			t.Fatalf("height %d: committed %d/%X on goleveldb and %d/%X on Pebble", height, referenceHeight, referenceHash, candidateHeight, candidateHash)
		}
		referenceSummary, err := compare.Summarize(referenceResponse, referenceChanges)
		if err != nil {
			t.Fatal(err)
		}
		candidateSummary, err := compare.Summarize(candidateResponse, candidateChanges)
		if err != nil {
			t.Fatal(err)
		}
		if _, mismatches := compare.Compare(height, referenceSummary, candidateSummary); len(mismatches) != 0 {
			t.Fatalf("height %d: goleveldb and Pebble differ in %v", height, mismatches)
		}
		lastReference, lastCandidateResponse, lastCandidateChanges = referenceSummary, candidateResponse, candidateChanges
	}

	if hasFastNodeIndex(t, reference) || !hasFastNodeIndex(t, candidate) {
		t.Fatal("the fast-node index must exist only in the Pebble app, whose fast node is on")
	}

	flipped := slices.Clone(lastCandidateChanges)
	position := slices.IndexFunc(flipped, func(change changeset.Change) bool { return !change.Delete && len(change.Value) > 0 })
	if position < 0 {
		t.Fatal("the last block wrote no value to flip")
	}
	flipped[position].Value = slices.Clone(flipped[position].Value)
	flipped[position].Value[0] ^= valueFlipMask
	mutatedSummary, err := compare.Summarize(lastCandidateResponse, flipped)
	if err != nil {
		t.Fatal(err)
	}
	if _, mismatches := compare.Compare(lastSendHeight, lastReference, mutatedSummary); len(mismatches) == 0 {
		t.Fatal("a flipped value byte in the Pebble app's store writes was not reported")
	}
}
