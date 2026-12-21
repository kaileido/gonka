package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keepertest "github.com/productscience/inference/testutil/keeper"
	"github.com/productscience/inference/x/inference/types"
)

// Test flow:
//  1. Store params and read them through a plain context: the read charges store gas.
//  2. Inject the params into the context, then store different params.
//  3. Read through the injected context: it returns the first params and charges no gas.
//  4. Read through the plain context: it sees the new params.
func TestGetParams_ContextCacheSkipsStore(t *testing.T) {
	k, ctx := keepertest.InferenceKeeper(t)
	sdkCtx := sdk.UnwrapSDKContext(ctx)

	first := types.DefaultParams()
	first.TokenomicsParams.WorkVestingPeriod = 11
	require.NoError(t, k.SetParams(sdkCtx, first))

	gasBefore := sdkCtx.GasMeter().GasConsumed()
	got, err := k.GetParams(sdkCtx)
	require.NoError(t, err)
	require.Equal(t, first, got)
	require.Greater(t, sdkCtx.GasMeter().GasConsumed(), gasBefore)

	cachedCtx, err := k.InjectParamsIntoContext(sdkCtx)
	require.NoError(t, err)

	second := types.DefaultParams()
	second.TokenomicsParams.WorkVestingPeriod = 22
	require.NoError(t, k.SetParams(sdkCtx, second))

	gasBefore = cachedCtx.GasMeter().GasConsumed()
	got, err = k.GetParams(cachedCtx)
	require.NoError(t, err)
	require.Equal(t, first, got)
	require.Equal(t, gasBefore, cachedCtx.GasMeter().GasConsumed())

	got, err = k.GetParams(sdkCtx)
	require.NoError(t, err)
	require.Equal(t, second, got)
}
