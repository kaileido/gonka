package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/group"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) NextMaintenanceReservationID(ctx context.Context) (uint64, error) {
	return k.opsUnit().NextMaintenanceReservationID(ctx)
}

func (k Keeper) SetMaintenanceReservation(ctx context.Context, r types.MaintenanceReservation) error {
	return k.opsUnit().SetMaintenanceReservation(ctx, r)
}

func (k Keeper) GetMaintenanceReservation(ctx context.Context, id uint64) (types.MaintenanceReservation, bool) {
	return k.opsUnit().GetMaintenanceReservation(ctx, id)
}

func (k Keeper) SetMaintenanceState(ctx context.Context, state types.MaintenanceState) error {
	return k.opsUnit().SetMaintenanceState(ctx, state)
}

func (k Keeper) GetMaintenanceState(ctx context.Context, participant sdk.AccAddress) (types.MaintenanceState, bool) {
	return k.opsUnit().GetMaintenanceState(ctx, participant)
}

func (k Keeper) GetOrCreateMaintenanceState(ctx context.Context, participant sdk.AccAddress) types.MaintenanceState {
	return k.opsUnit().GetOrCreateMaintenanceState(ctx, participant)
}

func (k Keeper) SetMaintenanceTransition(ctx context.Context, blockHeight int64, reservationID uint64, transitionType uint32) error {
	return k.opsUnit().SetMaintenanceTransition(ctx, blockHeight, reservationID, transitionType)
}

func (k Keeper) DeleteMaintenanceTransition(ctx context.Context, blockHeight int64, reservationID uint64) error {
	return k.opsUnit().DeleteMaintenanceTransition(ctx, blockHeight, reservationID)
}

func (k Keeper) IterateMaintenanceTransitionsAtHeight(ctx context.Context, blockHeight int64, fn func(reservationID uint64, transitionType uint32) (stop bool, err error)) error {
	return k.opsUnit().IterateMaintenanceTransitionsAtHeight(ctx, blockHeight, fn)
}

func (k Keeper) MaintenanceStateCoversEpoch(ctx context.Context, state types.MaintenanceState, epochIndex uint64) bool {
	return k.opsUnit().MaintenanceStateCoversEpoch(ctx, state, epochIndex)
}

func (k Keeper) GrantMaintenanceCredit(ctx context.Context, participant string, epochIndex uint64) error {
	return k.opsUnit().GrantMaintenanceCredit(ctx, participant, epochIndex)
}

func (k Keeper) IsParticipantInActiveMaintenance(ctx context.Context, participant sdk.AccAddress) bool {
	return k.opsUnit().IsParticipantInActiveMaintenance(ctx, participant)
}

func (k Keeper) IsParticipantAddressInActiveMaintenance(ctx context.Context, address string) bool {
	return k.opsUnit().IsParticipantAddressInActiveMaintenance(ctx, address)
}

func (k Keeper) FilterOutMaintenanceParticipants(ctx context.Context, members []*group.GroupMember) []*group.GroupMember {
	return k.opsUnit().FilterOutMaintenanceParticipants(ctx, members)
}

func (k Keeper) CollectActiveMaintenanceAddresses(ctx context.Context) map[string]struct{} {
	return k.opsUnit().CollectActiveMaintenanceAddresses(ctx)
}

func (k Keeper) ProcessMaintenanceTransitions(ctx context.Context) error {
	return k.opsUnit().ProcessMaintenanceTransitions(ctx)
}

func (k Keeper) IsParticipantAllowlistActive(ctx context.Context, height int64) bool {
	return k.opsUnit().IsParticipantAllowlistActive(ctx, height)
}

func (k Keeper) IsAllowlistedParticipant(ctx context.Context, address string) (bool, error) {
	return k.opsUnit().IsAllowlistedParticipant(ctx, address)
}

func (k Keeper) IsParticipantAllowed(ctx context.Context, height int64, address string) bool {
	return k.opsUnit().IsParticipantAllowed(ctx, height, address)
}

func (k Keeper) SetPartialUpgrade(ctx context.Context, partialUpgrade types.PartialUpgrade) error {
	return k.opsUnit().SetPartialUpgrade(ctx, partialUpgrade)
}

func (k Keeper) GetPartialUpgrade(
	ctx context.Context,
	height uint64,

) (val types.PartialUpgrade, found bool) {
	return k.opsUnit().GetPartialUpgrade(ctx, height)
}

func (k Keeper) RemovePartialUpgrade(
	ctx context.Context,
	height uint64,

) {
	k.opsUnit().RemovePartialUpgrade(ctx, height)
}

func (k Keeper) GetAllPartialUpgrade(ctx context.Context) (list []types.PartialUpgrade) {
	return k.opsUnit().GetAllPartialUpgrade(ctx)
}

func (k Keeper) GetUpgradePlan(ctx context.Context) (upgradetypes.Plan, error) {
	return k.opsUnit().GetUpgradePlan(ctx)
}

func (k Keeper) SetLastUpgradeHeight(ctx context.Context, height int64) error {
	return k.opsUnit().SetLastUpgradeHeight(ctx, height)
}

func (k Keeper) GetLastUpgradeHeight(ctx context.Context) (int64, bool) {
	return k.opsUnit().GetLastUpgradeHeight(ctx)
}

func (k Keeper) HasUpgradeInWindow(ctx context.Context, currentHeight int64, windowSize int64) (bool, string, error) {
	return k.opsUnit().HasUpgradeInWindow(ctx, currentHeight, windowSize)
}

func (k Keeper) SetParticipant(ctx context.Context, participant types.Participant) error {
	return k.opsUnit().SetParticipant(ctx, participant)
}

func (k Keeper) GetParticipants(
	ctx context.Context,
	addresses []string) (participants []types.Participant) {
	return k.opsUnit().GetParticipants(ctx, addresses)
}

func (k Keeper) GetParticipant(
	ctx context.Context,
	index string,
) (val types.Participant, found bool) {
	return k.opsUnit().GetParticipant(ctx, index)
}

func (k Keeper) RemoveParticipant(
	ctx context.Context,
	index string,
) {
	k.opsUnit().RemoveParticipant(ctx, index)
}

func (k Keeper) GetAllParticipant(ctx context.Context) (list []types.Participant) {
	return k.opsUnit().GetAllParticipant(ctx)
}

func (k Keeper) CountAllParticipants(ctx context.Context) int64 {
	return k.opsUnit().CountAllParticipants(ctx)
}

func (k Keeper) MaintenanceCredit(ctx context.Context, req *types.QueryMaintenanceCreditRequest) (*types.QueryMaintenanceCreditResponse, error) {
	return k.opsUnit().MaintenanceCredit(ctx, req)
}

func (k Keeper) MaintenanceScheduled(ctx context.Context, req *types.QueryMaintenanceScheduledRequest) (*types.QueryMaintenanceScheduledResponse, error) {
	return k.opsUnit().MaintenanceScheduled(ctx, req)
}

func (k Keeper) MaintenanceActive(ctx context.Context, req *types.QueryMaintenanceActiveRequest) (*types.QueryMaintenanceActiveResponse, error) {
	return k.opsUnit().MaintenanceActive(ctx, req)
}

func (k Keeper) MaintenanceStatus(ctx context.Context, req *types.QueryMaintenanceStatusRequest) (*types.QueryMaintenanceStatusResponse, error) {
	return k.opsUnit().MaintenanceStatus(ctx, req)
}

func (k Keeper) MaintenanceConcurrency(ctx context.Context, req *types.QueryMaintenanceConcurrencyRequest) (*types.QueryMaintenanceConcurrencyResponse, error) {
	return k.opsUnit().MaintenanceConcurrency(ctx, req)
}

func (k Keeper) MaintenanceSchedulability(ctx context.Context, req *types.QueryMaintenanceSchedulabilityRequest) (*types.QueryMaintenanceSchedulabilityResponse, error) {
	return k.opsUnit().MaintenanceSchedulability(ctx, req)
}

func (k Keeper) ScheduleMaintenance(goCtx context.Context, msg *types.MsgScheduleMaintenance) (*types.MsgScheduleMaintenanceResponse, error) {
	return k.opsUnit().ScheduleMaintenance(goCtx, msg)
}

func (k Keeper) CancelMaintenance(goCtx context.Context, msg *types.MsgCancelMaintenance) (*types.MsgCancelMaintenanceResponse, error) {
	return k.opsUnit().CancelMaintenance(goCtx, msg)
}

func (k Keeper) AddParticipantsToAllowList(goCtx context.Context, msg *types.MsgAddParticipantsToAllowList) (*types.MsgAddParticipantsToAllowListResponse, error) {
	return k.opsUnit().AddParticipantsToAllowList(goCtx, msg)
}

func (k Keeper) RemoveParticipantsFromAllowList(goCtx context.Context, msg *types.MsgRemoveParticipantsFromAllowList) (*types.MsgRemoveParticipantsFromAllowListResponse, error) {
	return k.opsUnit().RemoveParticipantsFromAllowList(goCtx, msg)
}

func (k Keeper) SubmitHardwareDiff(goCtx context.Context, msg *types.MsgSubmitHardwareDiff) (*types.MsgSubmitHardwareDiffResponse, error) {
	return k.opsUnit().SubmitHardwareDiff(goCtx, msg)
}

func (k Keeper) CreatePartialUpgrade(goCtx context.Context, msg *types.MsgCreatePartialUpgrade) (*types.MsgCreatePartialUpgradeResponse, error) {
	return k.opsUnit().CreatePartialUpgrade(goCtx, msg)
}

func (k Keeper) SubmitNewParticipant(goCtx context.Context, msg *types.MsgSubmitNewParticipant) (*types.MsgSubmitNewParticipantResponse, error) {
	return k.opsUnit().SubmitNewParticipant(goCtx, msg)
}

func (k Keeper) SubmitNewUnfundedParticipant(goCtx context.Context, msg *types.MsgSubmitNewUnfundedParticipant) (*types.MsgSubmitNewUnfundedParticipantResponse, error) {
	return k.opsUnit().SubmitNewUnfundedParticipant(goCtx, msg)
}

func (k Keeper) ProcessPartialUpgrades(ctx context.Context, blockHeight int64) {
	k.opsUnit().ProcessPartialUpgrades(ctx, blockHeight)
}
