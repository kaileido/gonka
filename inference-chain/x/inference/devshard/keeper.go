package devshard

import (
	"context"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/productscience/inference/x/inference/types"
)

// Host is what the devshard unit needs from the inference keeper: params, epochs, participants, challenges, balances and logging.
type Host interface {
	types.InferenceLogger
	GetParams(ctx context.Context) (types.Params, error)
	SetParams(ctx context.Context, params types.Params) error
	GetDevshardEscrowParams(ctx context.Context) *types.DevshardEscrowParams
	GetEffectiveEpochIndex(ctx context.Context) (uint64, bool)
	GetEpochGroup(ctx context.Context, epochIndex uint64, modelId string) (*epochgroup.EpochGroup, error)
	IsUnderChallenge(ctx context.Context, addr string) bool
	GetParticipant(ctx context.Context, index string) (types.Participant, bool)
	SetParticipant(ctx context.Context, participant types.Participant) error
	GetEpochPerformanceSummary(ctx context.Context, epochIndex uint64, participantId string) (types.EpochPerformanceSummary, bool)
	AddToCoinBalance(ctx context.Context, participant *types.Participant, amount uint64, memo string) error
	ResolveClaimRecipientAddress(ctx context.Context, participant string, epoch uint64) (sdk.AccAddress, error)
	ApplyWorkCoinsBurn(ctx context.Context, gross map[string]uint64, rateBps uint32) (map[string]uint64, error)
	WorkEpochOpen(ctx context.Context, epoch uint64) (bool, error)
	AddWorkCost(ctx context.Context, epoch uint64, model, version, participant string, cost uint64) error
	WaiveDevshardMissesForActiveChallenge(ctx context.Context, host string, hostStats types.DevshardSettlementHostStats, assignedToSlot uint64) (types.DevshardSettlementHostStats, uint64)
}

// Keeper owns devshard escrow creation and settlement, approved versions and host stats; its collections are the inference keeper's own.
type Keeper struct {
	Host
	BankKeeper                  types.BookkeepingBankKeeper
	BankView                    types.BankKeeper
	AuthzKeeper                 types.AuthzKeeper
	ActiveParticipantsSet       collections.KeySet[collections.Pair[uint64, sdk.AccAddress]]
	DevshardEscrows             collections.Map[uint64, types.DevshardEscrow]
	DevshardEscrowCounter       collections.Item[uint64]
	DevshardEscrowEpochCount    collections.Map[uint64, uint64]
	DevshardHostEpochStatsMap   collections.Map[collections.Pair[uint64, sdk.AccAddress], types.DevshardHostEpochStats]
	DevshardEscrowsByEpoch      collections.Map[collections.Pair[uint64, uint64], collections.NoValue]
	DevshardApprovedVersionsMap collections.Map[string, types.DevshardApprovedVersion]
	DevshardVersionPoliciesMap  collections.Map[string, types.DevshardVersionPolicy]
}
