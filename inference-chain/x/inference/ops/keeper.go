package ops

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/log/v2"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

// Host is what the ops unit needs from the inference keeper: params, epochs, permissions, gas, logging and the stores that stay with other contexts.
type Host interface {
	GetParams(ctx context.Context) (types.Params, error)
	GetMaintenanceParams(ctx context.Context) *types.MaintenanceParams
	GetParticipantAccessParams(ctx context.Context) *types.ParticipantAccessParams
	GetEpoch(ctx context.Context, epochIndex uint64) (*types.Epoch, bool)
	GetEffectiveEpoch(ctx context.Context) (*types.Epoch, bool)
	GetEffectiveEpochIndex(ctx context.Context) (uint64, bool)
	UpdateParticipantStatus(ctx context.Context, participant *types.Participant) error
	IsValidGovernanceModel(ctx context.Context, id string) bool
	IsUnderChallenge(ctx context.Context, addr string) bool
	GetHardwareNodes(ctx context.Context, participantId string) (*types.HardwareNodes, bool)
	SetHardwareNodes(ctx context.Context, hardwareNodes *types.HardwareNodes) error
	GetAllHardwareNodes(ctx context.Context) ([]*types.HardwareNodes, error)
	SetMLNodeVersion(ctx context.Context, mlNodeVersion types.MLNodeVersion) error
	ChargeStaticGas(ctx sdk.Context, msg sdk.Msg) error
	ChargeExtraGas(ctx sdk.Context, signer sdk.AccAddress, msg sdk.Msg, qty uint64, firstOfPeriod bool) error
	Logger() log.Logger
	LogInfo(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogError(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogWarn(msg string, subSystem types.SubSystem, keyvals ...interface{})
	LogDebug(msg string, subSystem types.SubSystem, keyVals ...interface{})
}

// Keeper owns the maintenance, participant, allow-list and partial-upgrade logic; its collections are the inference keeper's own.
type Keeper struct {
	Host
	Staking                       types.StakingKeeper
	UpgradeKeeper                 types.UpgradeKeeper
	Participants                  collections.Map[sdk.AccAddress, types.Participant]
	PartialUpgrades               collections.Map[uint64, types.PartialUpgrade]
	ParticipantAllowListSet       collections.KeySet[sdk.AccAddress]
	LastUpgradeHeightItem         collections.Item[int64]
	MaintenanceReservations       collections.Map[uint64, types.MaintenanceReservation]
	MaintenanceReservationCounter collections.Item[uint64]
	MaintenanceStates             collections.Map[sdk.AccAddress, types.MaintenanceState]
	MaintenanceTransitions        collections.Map[collections.Pair[int64, uint64], uint32]
	MaintenanceActiveIndex        collections.KeySet[uint64]
	MaintenanceScheduledIndex     collections.KeySet[uint64]
}
