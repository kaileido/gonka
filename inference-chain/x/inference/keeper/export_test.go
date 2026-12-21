package keeper

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/log/v2"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/calculations"
	"github.com/productscience/inference/x/inference/types"
)

func PruneDevshardForTesting(k Keeper, ctx sdk.Context, currentEpoch int64) error {
	params, err := k.GetParams(ctx)
	if err != nil {
		return err
	}
	return PruneDevshardWithParamsForTesting(k, ctx, params, currentEpoch)
}

func PruneDevshardWithParamsForTesting(k Keeper, ctx sdk.Context, params types.Params, currentEpoch int64) error {
	unit := k.settleUnit()
	return unit.GetDevshardPruner(params).Prune(ctx, unit, currentEpoch)
}

func CheckPoCV2StoreCommitRecheckOverlapForTesting(k Keeper, ctx sdk.Context, msg *types.MsgPoCV2StoreCommit) error {
	return k.checkPoCV2StoreCommitRecheckOverlap(ctx, msg)
}

func (k *Keeper) SetLoggerForTesting(logger log.Logger) {
	k.logger = logger
}

func SetRawStoreBytesForTesting(k Keeper, ctx context.Context, key, bz []byte) error {
	return k.storeService.OpenKVStore(ctx).Set(key, bz)
}

func SetPoCV2StoreCommitRawBytesForTesting(k Keeper, ctx sdk.Context, startHeight int64, addr sdk.AccAddress, modelID string, bz []byte) error {
	pk := pocV2StoreCommitKey(startHeight, addr, modelID)
	keyBz, err := collections.EncodeKeyWithPrefix(
		types.PoCV2StoreCommitPrefix,
		collections.TripleKeyCodec(collections.Int64Key, sdk.AccAddressKey, collections.StringKey),
		pk,
	)
	if err != nil {
		return err
	}
	return k.storeService.OpenKVStore(ctx).Set(keyBz, bz)
}

// SetConfirmationCleanupFailAfterForTest fails the Nth confirmation-prefix
// removal. The hook clears itself when it fires.
func SetConfirmationCleanupFailAfterForTest(n int) {
	confirmationCleanupFailAfter = n
}

func (k Keeper) RemoveFromEpochGroupsForTesting(ctx sdk.Context, participant *types.Participant, reason calculations.ParticipantStatusReason) error {
	return k.removeFromEpochGroups(ctx, participant, reason)
}

// PlantActiveParticipantsForTest writes an active-participant record without
// the cache address check, so a test can store a legacy invalid index.
func PlantActiveParticipantsForTest(k Keeper, ctx context.Context, record types.ActiveParticipants) error {
	storeAdapter := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	store := prefix.NewStore(storeAdapter, []byte{})
	bz, err := k.cdc.Marshal(&record)
	if err != nil {
		return err
	}
	store.Set(types.ActiveParticipantsFullKey(record.EpochId), bz)
	return nil
}

func (k Keeper) SetRawDevshardEscrowForTest(ctx context.Context, id uint64, data []byte) error {
	key, err := collections.EncodeKeyWithPrefix(types.DevshardEscrowsPrefix, collections.Uint64Key, id)
	if err != nil {
		return err
	}
	return k.storeService.OpenKVStore(ctx).Set(key, data)
}
