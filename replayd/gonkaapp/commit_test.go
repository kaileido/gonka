package gonkaapp

import (
	"bytes"
	"encoding/json"
	"testing"

	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	inferencemodule "github.com/productscience/inference/x/inference/module"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"replayd/compare"
)

const (
	testChainID           = "replayd-test-chain"
	genesisValidatorStake = 10_000_000_000
)

func genesisBytes(t testing.TB, app *App, consensusKey *ed25519.PrivKey) []byte {
	t.Helper()
	operator := sdk.AccAddress(consensusKey.PubKey().Address())
	validatorAddress := sdk.ValAddress(operator)
	tokens := math.NewInt(genesisValidatorStake)
	publicKey, err := codectypes.NewAnyWithValue(consensusKey.PubKey())
	if err != nil {
		t.Fatal(err)
	}
	genesis := app.app.DefaultGenesis()
	codec := app.app.AppCodec()
	bank := banktypes.DefaultGenesisState()
	bank.DenomMetadata = []banktypes.Metadata{{
		Base: inferencetypes.BaseCoin, Display: inferencetypes.NativeCoin, Name: "Gonka", Symbol: "GONKA",
		DenomUnits: []*banktypes.DenomUnit{{Denom: inferencetypes.BaseCoin, Exponent: 0}, {Denom: inferencetypes.NativeCoin, Exponent: 9}},
	}}
	bank.Balances = []banktypes.Balance{{
		Address: authtypes.NewModuleAddress(stakingtypes.BondedPoolName).String(),
		Coins:   sdk.NewCoins(sdk.NewCoin(inferencetypes.BaseCoin, tokens)),
	}}
	genesis[banktypes.ModuleName] = codec.MustMarshalJSON(bank)
	staking := stakingtypes.DefaultGenesisState()
	staking.Params.BondDenom = inferencetypes.BaseCoin
	staking.Validators = []stakingtypes.Validator{{
		OperatorAddress: validatorAddress.String(), ConsensusPubkey: publicKey, Status: stakingtypes.Bonded,
		Tokens: tokens, DelegatorShares: math.LegacyNewDecFromInt(tokens), Description: stakingtypes.Description{Moniker: "genesis-validator"},
		Commission: stakingtypes.NewCommission(math.LegacyZeroDec(), math.LegacyOneDec(), math.LegacyZeroDec()), MinSelfDelegation: math.OneInt(),
	}}
	staking.Delegations = []stakingtypes.Delegation{{
		DelegatorAddress: operator.String(), ValidatorAddress: validatorAddress.String(), Shares: math.LegacyNewDecFromInt(tokens),
	}}
	genesis[stakingtypes.ModuleName] = codec.MustMarshalJSON(staking)
	encoded, err := json.Marshal(genesis)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func commitFirstBlock(t *testing.T, consensusKey *ed25519.PrivKey) (*App, *abci.ResponseFinalizeBlock) {
	t.Helper()
	app, err := Open(Options{Home: t.TempDir(), ChainID: testChainID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	consensusParams := cmttypes.DefaultConsensusParams().ToProto()
	_, err = app.app.InitChain(&abci.RequestInitChain{
		ChainId:         testChainID,
		AppStateBytes:   genesisBytes(t, app, consensusKey),
		ConsensusParams: &consensusParams,
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	return app, response
}

// Test flow:
// 1. Open two apps on separate temporary homes, give both the same genesis with one validator, and run block 1 through the adapter's FinalizeBlock and Commit.
// 2. LastCommit equals the block's app hash and TakeChanges returns the store writes of the commit.
// 3. Validators returns the genesis validator, and the summaries of the two apps are equal.
func TestAdapterCommitsABlockOfTheRealApp(t *testing.T) {
	inferencemodule.IgnoreDuplicateDenomRegistration = true
	consensusKey := ed25519.GenPrivKeyFromSecret([]byte("replayd adapter test validator"))
	first, firstResponse := commitFirstBlock(t, consensusKey)
	second, secondResponse := commitFirstBlock(t, consensusKey)
	height, hash := first.LastCommit()
	if height != 1 || len(hash) == 0 || !bytes.Equal(hash, firstResponse.AppHash) {
		t.Fatalf("committed %d/%X, block app hash %X", height, hash, firstResponse.AppHash)
	}
	firstChanges, err := first.TakeChanges()
	if err != nil || len(firstChanges) == 0 {
		t.Fatalf("changes %d, error %v", len(firstChanges), err)
	}
	validators, err := first.Validators()
	if err != nil || len(validators) != 1 || !bytes.Equal(validators[0].PubKey.Bytes(), consensusKey.PubKey().Bytes()) {
		t.Fatalf("validators %v, error %v", validators, err)
	}
	secondChanges, err := second.TakeChanges()
	if err != nil {
		t.Fatal(err)
	}
	firstSummary, err := compare.Summarize(firstResponse, firstChanges)
	if err != nil {
		t.Fatal(err)
	}
	secondSummary, err := compare.Summarize(secondResponse, secondChanges)
	if err != nil {
		t.Fatal(err)
	}
	if _, mismatches := compare.Compare(1, firstSummary, secondSummary); len(mismatches) != 0 {
		t.Fatalf("two apps from the same genesis differ in %v", mismatches)
	}
}
