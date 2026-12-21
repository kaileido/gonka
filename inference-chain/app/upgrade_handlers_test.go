//go:build !upgraded

package app_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/app/upgrades/v0_2_17"
	"github.com/productscience/inference/app/upgrades/v0_2_18"
)

// Test flow:
// 1. Build the app the way a node starts it.
// 2. Require a handler for v0.2.17, the last upgrade the chain applied: the SDK refuses to start without it.
// 3. Require a handler for v0.2.18, the pending upgrade.
func TestUpgradeHandlersCoverAppliedAndPending(t *testing.T) {
	testApp := createTestApp(t)

	require.True(t, testApp.UpgradeKeeper.HasHandler(v0_2_17.UpgradeName), "no handler for the last applied upgrade")
	require.True(t, testApp.UpgradeKeeper.HasHandler(v0_2_18.UpgradeName), "no handler for the pending upgrade")
}
