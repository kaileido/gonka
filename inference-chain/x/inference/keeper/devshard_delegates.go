package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) GetDevshardEscrow(ctx context.Context, id uint64) (types.DevshardEscrow, bool) {
	return k.devshardUnit().GetDevshardEscrow(ctx, id)
}

func (k Keeper) GetApprovedVersions(ctx context.Context) ([]types.DevshardApprovedVersion, error) {
	return k.devshardUnit().GetApprovedVersions(ctx)
}

func (k Keeper) GetDevshardHostEpochStats(ctx context.Context, epochIndex uint64, participant sdk.AccAddress) (types.DevshardHostEpochStats, bool) {
	return k.devshardUnit().GetDevshardHostEpochStats(ctx, epochIndex, participant)
}

func (k Keeper) SetApprovedVersion(ctx context.Context, v types.DevshardApprovedVersion) error {
	return k.devshardUnit().SetApprovedVersion(ctx, v)
}

func (k Keeper) StoreDevshardEscrow(ctx context.Context, escrow *types.DevshardEscrow, nextID uint64) (uint64, error) {
	return k.devshardUnit().StoreDevshardEscrow(ctx, escrow, nextID)
}

func (k Keeper) SetDevshardEscrow(ctx context.Context, escrow types.DevshardEscrow) error {
	return k.devshardUnit().SetDevshardEscrow(ctx, escrow)
}

func (k Keeper) GetDevshardEscrowEpochCount(ctx context.Context, epochIndex uint64) uint64 {
	return k.devshardUnit().GetDevshardEscrowEpochCount(ctx, epochIndex)
}

func (k Keeper) IncrementDevshardEscrowEpochCount(ctx context.Context, epochIndex uint64) error {
	return k.devshardUnit().IncrementDevshardEscrowEpochCount(ctx, epochIndex)
}

func (k Keeper) DeleteApprovedVersion(ctx context.Context, name string) error {
	return k.devshardUnit().DeleteApprovedVersion(ctx, name)
}

func (k Keeper) GetApprovedVersion(ctx context.Context, name string) (types.DevshardApprovedVersion, bool) {
	return k.devshardUnit().GetApprovedVersion(ctx, name)
}

func (k Keeper) HasApprovedVersion(ctx context.Context, name string) bool {
	return k.devshardUnit().HasApprovedVersion(ctx, name)
}

func (k Keeper) ApprovedVersionCount(ctx context.Context) (int, error) {
	return k.devshardUnit().ApprovedVersionCount(ctx)
}

func (k Keeper) AggregateDevshardHostStats(ctx context.Context, epochIndex uint64, participant sdk.AccAddress, slotStats types.DevshardSettlementHostStats) error {
	return k.devshardUnit().AggregateDevshardHostStats(ctx, epochIndex, participant, slotStats)
}

func (k Keeper) IncrementDevshardHostEscrowCount(ctx context.Context, epochIndex uint64, participant sdk.AccAddress) error {
	return k.devshardUnit().IncrementDevshardHostEscrowCount(ctx, epochIndex, participant)
}

func (k Keeper) UpdateDevshardHostEpochStats(
	ctx context.Context,
	epochIndex uint64,
	participant sdk.AccAddress,
	slotStats types.DevshardSettlementHostStats,
	incrementEscrowCount bool,
) error {
	return k.devshardUnit().UpdateDevshardHostEpochStats(ctx, epochIndex, participant, slotStats, incrementEscrowCount)
}

func (k Keeper) HasWarmKeyGrant(ctx context.Context, granter, grantee string) (bool, error) {
	return k.devshardUnit().HasWarmKeyGrant(ctx, granter, grantee)
}

func (k Keeper) PayDevshardParticipant(ctx context.Context, participant string, epoch, payout uint64, memo string) error {
	return k.devshardUnit().PayDevshardParticipant(ctx, participant, epoch, payout, memo)
}

func (k Keeper) SetVersionPolicy(ctx context.Context, p types.DevshardVersionPolicy) error {
	return k.devshardUnit().SetVersionPolicy(ctx, p)
}

func (k Keeper) GetVersionPolicy(ctx context.Context, name string) (types.DevshardVersionPolicy, bool, error) {
	return k.devshardUnit().GetVersionPolicy(ctx, name)
}

func (k Keeper) PassCountFor(ctx context.Context, version string) (types.DevshardPassCount, error) {
	return k.devshardUnit().PassCountFor(ctx, version)
}

func (k Keeper) GetVersionPolicies(ctx context.Context) ([]types.DevshardVersionPolicy, error) {
	return k.devshardUnit().GetVersionPolicies(ctx)
}
