package keeper_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	keepertest "github.com/productscience/inference/testutil/keeper"
	"github.com/productscience/inference/x/inference/types"
)

// Test flow:
//  1. Store a partial upgrade at height 100 and process the block before it: nothing changes.
//  2. Process block 100: the MLNode version and the last upgrade height are set and the upgrade stays.
//  3. Process block 101: the passed upgrade is removed and the recorded height stays.
//  4. An upgrade at height 200 without a node version records the height but sets no MLNode version.
func TestProcessPartialUpgrades(t *testing.T) {
	k, ctx := keepertest.InferenceKeeper(t)

	require.NoError(t, k.SetPartialUpgrade(ctx, types.PartialUpgrade{Height: 100, NodeVersion: "v9"}))

	k.ProcessPartialUpgrades(ctx, 99)
	_, found := k.GetMLNodeVersion(ctx)
	require.False(t, found)
	_, found = k.GetLastUpgradeHeight(ctx)
	require.False(t, found)
	_, found = k.GetPartialUpgrade(ctx, 100)
	require.True(t, found)

	k.ProcessPartialUpgrades(ctx, 100)
	version, found := k.GetMLNodeVersion(ctx)
	require.True(t, found)
	require.Equal(t, "v9", version.CurrentVersion)
	height, found := k.GetLastUpgradeHeight(ctx)
	require.True(t, found)
	require.Equal(t, int64(100), height)
	_, found = k.GetPartialUpgrade(ctx, 100)
	require.True(t, found)

	k.ProcessPartialUpgrades(ctx, 101)
	_, found = k.GetPartialUpgrade(ctx, 100)
	require.False(t, found)
	height, found = k.GetLastUpgradeHeight(ctx)
	require.True(t, found)
	require.Equal(t, int64(100), height)

	require.NoError(t, k.SetPartialUpgrade(ctx, types.PartialUpgrade{Height: 200}))
	k.ProcessPartialUpgrades(ctx, 200)
	height, found = k.GetLastUpgradeHeight(ctx)
	require.True(t, found)
	require.Equal(t, int64(200), height)
	version, _ = k.GetMLNodeVersion(ctx)
	require.Equal(t, "v9", version.CurrentVersion)
}
