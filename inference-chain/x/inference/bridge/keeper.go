package bridge

import (
	"context"

	"cosmossdk.io/collections"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/productscience/inference/x/inference/types"
)

// Host is what the bridge unit needs from the inference keeper.
type Host interface {
	LogInfo(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogError(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogWarn(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogDebug(msg string, subSystem types.SubSystem, keyVals ...interface{})
	GetAuthority() string
	GetWasmKeeper() wasmkeeper.Keeper
	GetCurrentEpochGroup(ctx context.Context) (*epochgroup.EpochGroup, error)
	GetEpochGroup(ctx context.Context, epochIndex uint64, modelId string) (*epochgroup.EpochGroup, error)
}

// Keeper owns bridge transactions, wrapped tokens, the liquidity pool, refunds and recheck; its collections are the inference keeper's own.
type Keeper struct {
	Host
	BankKeeper                     types.BookkeepingBankKeeper
	BankView                       types.BankKeeper
	AccountKeeper                  types.AccountKeeper
	BlsKeeper                      types.BlsKeeper
	ActiveParticipantsSet          collections.KeySet[collections.Pair[uint64, sdk.AccAddress]]
	EffectiveEpochIndex            collections.Item[uint64]
	mintTokensFn                   func(ctx sdk.Context, contractAddr, recipient, amount string) error
	BridgeContractAddresses        collections.Map[collections.Pair[string, string], types.BridgeContractAddress]
	BridgeTransactionsMap          collections.Map[collections.Triple[string, string, string], types.BridgeTransaction]
	BridgeTransactionValidators    collections.KeySet[collections.Quad[string, string, string, string]]
	BridgeKeyLinks                 collections.Map[string, types.BridgeKeyLink]
	BridgePendingByEpoch           collections.KeySet[collections.Pair[uint64, string]]
	BridgeRecheckEpochs            collections.Map[uint64, string]
	BridgeRecheckRestart           collections.KeySet[uint64]
	BridgeMintRefundsMap           collections.Map[string, types.MsgRequestBridgeMint]
	BridgeWithdrawalRefundsMap     collections.Map[string, types.MsgRequestBridgeWithdrawal]
	BridgeWithdrawalTokenRefsMap   collections.Map[string, types.BridgeTokenReference]
	WrappedTokenCodeIDItem         collections.Item[uint64]
	WrappedTokenMetadataMap        collections.Map[collections.Pair[string, string], types.BridgeTokenMetadata]
	WrappedTokenContractsMap       collections.Map[collections.Pair[string, string], types.BridgeWrappedTokenContract]
	WrappedContractReverseIndex    collections.Map[string, types.BridgeTokenReference]
	LiquidityPoolItem              collections.Item[types.LiquidityPool]
	LiquidityPoolApprovedTokensMap collections.Map[collections.Pair[string, string], types.BridgeTokenReference]
}

// WithMintTokensFn returns a copy that mints through mintTokensFn instead of the wasm contract.
func (k Keeper) WithMintTokensFn(mintTokensFn func(ctx sdk.Context, contractAddr, recipient, amount string) error) Keeper {
	k.mintTokensFn = mintTokensFn
	return k
}
