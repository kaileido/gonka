package settle

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/store"
	"cosmossdk.io/log/v2"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/productscience/inference/x/inference/types"
	"github.com/shopspring/decimal"
)

// Host is what the settle unit needs from the inference keeper: params, epochs, participants, payments, maintenance, delegation transfers, claim recipients, other units' pruning and logging.
type Host interface {
	Logger() log.Logger
	LogInfo(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogError(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogWarn(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogDebug(msg string, subSystem types.SubSystem, keyVals ...interface{})
	GetParams(ctx context.Context) (params types.Params, err error)
	InjectParamsIntoContext(ctx sdk.Context) (sdk.Context, error)
	GetGenesisOnlyParams(ctx context.Context) (val types.GenesisOnlyParams, found bool)
	GetPunishmentGraceEpoch(ctx context.Context, epochIndex uint64) (*types.GraceEpochParams, bool)
	GetModelLoadRollingAveragePerBlock(ctx context.Context, modelID string, windowBlocks uint64) (decimal.Decimal, bool, error)
	GetEffectiveEpochIndex(ctx context.Context) (uint64, bool)
	GetEpoch(ctx context.Context, epochIndex uint64) (*types.Epoch, bool)
	GetEffectiveEpoch(ctx context.Context) (*types.Epoch, bool)
	GetCurrentEpochGroup(ctx context.Context) (*epochgroup.EpochGroup, error)
	GetEpochGroupData(ctx context.Context, epochIndex uint64, modelId string) (val types.EpochGroupData, found bool)
	GetAllEpochGroupData(ctx context.Context) (list []types.EpochGroupData)
	GetEpochGroupValidations(ctx context.Context, participant string, epochIndex uint64) (val types.EpochGroupValidations, found bool)
	GetInferenceValidationDetailsForEpoch(ctx context.Context, epochId uint64) (list []types.InferenceValidationDetails)
	GetActiveParticipants(ctx context.Context, epochId uint64) (val types.ActiveParticipants, found bool)
	GetParticipants(ctx context.Context, addresses []string) (participants []types.Participant)
	SetParticipant(ctx context.Context, participant types.Participant) error
	GetEpochPerformanceSummary(ctx context.Context, epochIndex uint64, participantId string) (val types.EpochPerformanceSummary, found bool)
	SetEpochPerformanceSummary(ctx context.Context, epochPerformanceSummary types.EpochPerformanceSummary) error
	GetAccountPubKeysWithGrantees(ctx context.Context, granterAddress string) ([]string, error)
	GetTokenomicsData(ctx context.Context) (val types.TokenomicsData, found bool)
	AddTokenomicsData(ctx context.Context, tokenomicsData *types.TokenomicsData) error
	MintRewardCoins(ctx context.Context, newCoins int64, memo string) error
	PayParticipantFromEscrow(ctx context.Context, address string, amount int64, memo string, vestingPeriods *uint64) error
	PayParticipantFromModule(ctx context.Context, address string, amount int64, moduleName string, memo string, vestingPeriods *uint64) error
	SafeLogSubAccountTransaction(ctx context.Context, recipient, sender, subaccount string, amount int64, memo string)
	SafeLogSubAccountTransactionUint(ctx context.Context, recipient, sender, subaccount string, amount uint64, memo string)
	GetMaintenanceState(ctx context.Context, participant sdk.AccAddress) (types.MaintenanceState, bool)
	MaintenanceStateCoversEpoch(ctx context.Context, state types.MaintenanceState, epochIndex uint64) bool
	GrantMaintenanceCredit(ctx context.Context, participant string, epochIndex uint64) error
	GetDelegationRewardTransferSnapshot(ctx context.Context) (types.DelegationRewardTransferSnapshot, bool)
	GetDelegationRewardTransfersForEpoch(ctx context.Context, epochIndex uint64) ([]*types.DelegationRewardTransfer, error)
	GetDelegationRewardPenaltiesForEpoch(ctx context.Context, epochIndex uint64) ([]*types.DelegationRewardPenalty, error)
	ResolveClaimRecipientAddress(ctx context.Context, participant string, epoch uint64) (sdk.AccAddress, error)
	RemoveClaimRecipientForEpoch(ctx sdk.Context, participant sdk.AccAddress, epoch uint64) error
	GetDevshardEscrow(ctx context.Context, id uint64) (types.DevshardEscrow, bool)
	PruneConfirmationPoC(ctx context.Context, currentEpochIndex int64) error
	ApplyWorkCoinsBurn(ctx context.Context, gross map[string]uint64, rateBps uint32) (map[string]uint64, error)
	PayDevshardParticipant(ctx context.Context, participant string, epoch, payout uint64, memo string) error
	ApplyAdditionalWorkCoins(ctx sdk.Context, epoch uint64, participants []types.Participant, amounts []*SettleResult, rate uint32) error
}

// Keeper owns claim rewards, account settlement, bitcoin rewards, dynamic pricing, developer stats and pruning; its collections are the inference keeper's own.
type Keeper struct {
	Host
	BankKeeper                types.BookkeepingBankKeeper
	AccountKeeper             types.AccountKeeper
	SettleAmounts             collections.Map[sdk.AccAddress, types.SettleAmount]
	ModelCurrentPriceMap      collections.Map[string, uint64]
	ModelCapacityMap          collections.Map[string, uint64]
	PruningState              collections.Item[types.PruningState]
	Inferences                collections.Map[string, types.Inference]
	InferencesToPrune         collections.Map[collections.Pair[int64, string], collections.NoValue]
	EpochGroupValidationEntry collections.KeySet[collections.Triple[uint64, string, string]]
	PoCBatches                collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.PoCBatch]
	PoCValidations            collections.Map[collections.Triple[int64, sdk.AccAddress, sdk.AccAddress], types.PoCValidation]
	PoCValidationsV2          collections.Map[collections.Triple[int64, sdk.AccAddress, collections.Pair[string, sdk.AccAddress]], types.PoCValidationV2]
	PoCV2StoreCommits         collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.PoCV2StoreCommit]
	MLNodeWeightDistributions collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.MLNodeWeightDistribution]
	PoCValidationSnapshots    collections.Map[int64, types.PoCValidationSnapshot]
	ClaimRecipientsByEpoch    collections.KeySet[collections.Pair[uint64, sdk.AccAddress]]
	DevshardEscrows           collections.Map[uint64, types.DevshardEscrow]
	DevshardEscrowEpochCount  collections.Map[uint64, uint64]
	DevshardEscrowsByEpoch    collections.Map[collections.Pair[uint64, uint64], collections.NoValue]
	DevshardHostEpochStatsMap collections.Map[collections.Pair[uint64, sdk.AccAddress], types.DevshardHostEpochStats]
	WorkOpenEpoch             collections.Item[uint64]
	storeService              store.KVStoreService
	cdc                       codec.BinaryCodec
}

// WithStore returns the unit reading developer stats from the keeper's own store service and codec.
func (k Keeper) WithStore(storeService store.KVStoreService, cdc codec.BinaryCodec) Keeper {
	k.storeService = storeService
	k.cdc = cdc
	return k
}
