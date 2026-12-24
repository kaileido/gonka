package poc

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/log/v2"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

// Host is what the poc unit needs from the inference keeper.
type Host interface {
	Logger() log.Logger
	LogInfo(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogError(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogWarn(msg string, subSystem types.SubSystem, keyvals ...interface{})
	GetParams(ctx context.Context) (params types.Params, err error)
	GetEpoch(ctx context.Context, epochIndex uint64) (*types.Epoch, bool)
	GetEffectiveEpochIndex(ctx context.Context) (uint64, bool)
	GetEffectiveEpoch(ctx context.Context) (*types.Epoch, bool)
	GetUpcomingEpoch(ctx context.Context) (*types.Epoch, bool)
	GetActiveParticipants(ctx context.Context, epochId uint64) (val types.ActiveParticipants, found bool)
	GetParticipant(ctx context.Context, index string) (val types.Participant, found bool)
	GetRootGroupDataWithLiveMembers(ctx context.Context) (types.EpochGroupData, map[string]bool, error)
	GetGovernanceModel(ctx context.Context, id string) (*types.Model, bool)
	IsValidGovernanceModel(ctx context.Context, id string) bool
	IsPoCParticipantBlocked(ctx context.Context, address string) bool
	IsAllowedEscrowCreator(ctx context.Context, address string) bool
	GetMaintenanceState(ctx context.Context, participant sdk.AccAddress) (types.MaintenanceState, bool)
	GetMaintenanceReservation(ctx context.Context, id uint64) (types.MaintenanceReservation, bool)
	GetGenesisGuardianEnabled(ctx context.Context) bool
	GetGenesisGuardianAddresses(ctx context.Context) []string
	PayParticipantFromModule(ctx context.Context, address string, amount int64, moduleName string, memo string, vestingPeriods *uint64) error
	ChargeStoreCommitGas(ctx sdk.Context, signer sdk.AccAddress, msg *types.MsgPoCV2StoreCommit, totalCountDelta uint64, newCommitKeyCount uint64, firstOfPeriod bool) error
}

// Keeper owns the poc v2 commit and validation, challenges, confirmation poc events, delegation state and the poc stage recipe; its collections are the inference keeper's own.
type Keeper struct {
	Host
	BankKeeper                       types.BookkeepingBankKeeper
	AccountKeeper                    types.AccountKeeper
	PoCBatches                       collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.PoCBatch]
	PoCValidations                   collections.Map[collections.Triple[int64, sdk.AccAddress, sdk.AccAddress], types.PoCValidation]
	PoCValidationsV2                 collections.Map[collections.Triple[int64, sdk.AccAddress, collections.Pair[string, sdk.AccAddress]], types.PoCValidationV2]
	PoCV2StoreCommits                collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.PoCV2StoreCommit]
	MLNodeWeightDistributions        collections.Map[collections.Triple[int64, sdk.AccAddress, string], types.MLNodeWeightDistribution]
	ConfirmationPoCEvents            collections.Map[collections.Pair[uint64, uint64], types.ConfirmationPoCEvent]
	ActiveConfirmationPoCEventItem   collections.Item[types.ConfirmationPoCEvent]
	PocV2EnabledEpoch                collections.Item[uint64]
	LatestPocStageRecipe             collections.Item[types.PocStageRecipe]
	RetainedPocStageRecipe           collections.Item[types.PocStageRecipe]
	PoCValidationSnapshots           collections.Map[int64, types.PoCValidationSnapshot]
	PoCDelegations                   collections.Map[collections.Pair[string, string], types.PoCDelegation]
	PoCRefusals                      collections.KeySet[collections.Pair[string, string]]
	PoCDirectIntents                 collections.KeySet[collections.Pair[string, string]]
	DelegationSnapshot               collections.Item[types.DelegationSnapshot]
	BootstrapDelegationSnapshot      collections.Item[types.BootstrapDelegationSnapshot]
	DelegationRewardTransferSnapshot collections.Item[types.DelegationRewardTransferSnapshot]
	PoCChallenges                    collections.Map[sdk.AccAddress, types.PoCChallenge]
	PoCChallengeCommits              collections.Map[collections.Pair[sdk.AccAddress, string], types.PoCV2StoreCommit]
	PoCChallengeValidations          collections.Map[collections.Triple[sdk.AccAddress, string, sdk.AccAddress], types.PoCValidationV2]
	logger                           log.Logger
}

// WithLogger returns the unit logging through the keeper's own logger.
func (k Keeper) WithLogger(logger log.Logger) Keeper {
	k.logger = logger
	return k
}
