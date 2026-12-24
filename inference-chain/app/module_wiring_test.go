package app_test

import (
	"testing"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/log/v2"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/server"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/app"
	blstypes "github.com/productscience/inference/x/bls/types"
	inferencemodule "github.com/productscience/inference/x/inference/module"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	restrictionstypes "github.com/productscience/inference/x/restrictions/types"
)

func newWiringTestApp(t *testing.T) *app.App {
	t.Helper()
	inferencemodule.IgnoreDuplicateDenomRegistration = true

	config := sdk.GetConfig()
	config.SetBech32PrefixForAccount("gonka", "gonkapub")
	config.SetBech32PrefixForValidator("gonkavaloper", "gonkavaloperpub")
	config.SetBech32PrefixForConsensusNode("gonkavalcons", "gonkavalconspub")

	appOptions := make(simtestutil.AppOptionsMap, 0)
	appOptions[flags.FlagHome] = t.TempDir()
	appOptions[server.FlagInvCheckPeriod] = uint(0)
	var emptyWasmOpts []wasmkeeper.Option

	testApp, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), true, appOptions, emptyWasmOpts)
	require.NoError(t, err)
	return testApp
}

// Test flow:
// 1. Build the full app through depinject with the module keeper interfaces as they are wired.
// 2. Store an active maintenance reservation for a participant in the inference keeper.
// 3. Assert the collateral keeper reports that participant as in active maintenance, and another address as not.
// 4. Assert the restrictions module is still registered with an end blocker.
func TestAppWiresCollateralMaintenanceAndRestrictionsEndBlocker(t *testing.T) {
	testApp := newWiringTestApp(t)
	ctx := testApp.NewUncachedContext(false, cmtproto.Header{Height: 1})

	participant := sdk.AccAddress("maintenance_particip")
	other := sdk.AccAddress("other_participant___")
	const reservationID = 7
	require.NoError(t, testApp.InferenceKeeper.SetMaintenanceReservation(ctx, inferencetypes.MaintenanceReservation{
		ReservationId: reservationID,
		Participant:   participant.String(),
		Status:        inferencetypes.MaintenanceReservationStatus_MAINTENANCE_RESERVATION_STATUS_ACTIVE,
	}))
	require.NoError(t, testApp.InferenceKeeper.SetMaintenanceState(ctx, inferencetypes.MaintenanceState{
		Participant:         participant.String(),
		ActiveReservationId: reservationID,
	}))

	require.True(t, testApp.CollateralKeeper.IsParticipantInActiveMaintenance(ctx, participant))
	require.False(t, testApp.CollateralKeeper.IsParticipantInActiveMaintenance(ctx, other))

	restrictionsModule, found := testApp.ModuleManager.Modules[restrictionstypes.ModuleName]
	require.True(t, found)
	_, hasEndBlocker := restrictionsModule.(appmodule.HasEndBlocker)
	require.True(t, hasEndBlocker)
}

// Test flow:
//  1. Build the full app through depinject with the narrowed bls module inputs.
//  2. Assert the bls module is registered and still implements an end blocker.
//  3. Assert the module manager runs bls in its end-block order.
func TestAppRunsBlsEndBlocker(t *testing.T) {
	testApp := newWiringTestApp(t)

	blsModule, found := testApp.ModuleManager.Modules[blstypes.ModuleName]
	require.True(t, found)
	_, hasEndBlocker := blsModule.(appmodule.HasEndBlocker)
	require.True(t, hasEndBlocker)
	require.Contains(t, testApp.ModuleManager.OrderEndBlockers, blstypes.ModuleName)
}
