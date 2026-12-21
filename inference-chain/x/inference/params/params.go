package params

import (
	"context"

	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

const defaultGenesisGuardianNetworkMaturityThreshold int64 = 2_000_000 // 2M
const defaultGenesisGuardianNetworkMaturityMinHeight int64 = 0

const defaultDeveloperAccessUntilBlockHeight int64 = 0
const defaultNewParticipantRegistrationStartHeight int64 = 0

type paramsKey struct{}

func (k Keeper) getParamsFromStore(ctx context.Context) (params types.Params, err error) {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return params, nil
	}
	if err := k.cdc.Unmarshal(bz, &params); err != nil {
		return types.Params{}, err
	}
	return params, nil
}

// GetParams get all parameters as types.Params
func (k Keeper) GetParams(ctx context.Context) (params types.Params, err error) {
	if cached, ok := ctx.Value(paramsKey{}).(*types.Params); ok && cached != nil {
		return *cached, nil
	}
	return k.getParamsFromStore(ctx)
}

// InjectParamsIntoContext returns a new context with the params cached.
func (k Keeper) InjectParamsIntoContext(ctx sdk.Context) (sdk.Context, error) {
	params, err := k.getParamsFromStore(ctx)
	if err != nil {
		return ctx, err
	}
	return ctx.WithValue(paramsKey{}, &params), nil
}

// SetParams set the params
func (k Keeper) SetParams(ctx context.Context, params types.Params) error {
	oldParams, _ := k.getParamsFromStore(ctx)

	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	bz, err := k.cdc.Marshal(&params)
	if err != nil {
		return err
	}
	store.Set(types.ParamsKey, bz)

	// Auto-set grace epoch when poc_v2_enabled transitions false -> true
	if params.PocParams != nil && params.PocParams.PocV2Enabled {
		wasV2Disabled := oldParams.PocParams == nil || !oldParams.PocParams.PocV2Enabled
		if wasV2Disabled {
			if _, exists := k.GetPocV2EnabledEpoch(ctx); !exists {
				if epoch, found := k.GetEffectiveEpochIndex(ctx); found {
					_ = k.SetPocV2EnabledEpoch(ctx, epoch)
				}
			}
		}
	}

	return nil
}

func (k Keeper) GetV1Params(ctx context.Context) (params types.ParamsV1, err error) {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return params, nil
	}

	err = k.cdc.Unmarshal(bz, &params)
	if err != nil {
		return types.ParamsV1{}, err
	}
	return params, nil
}
