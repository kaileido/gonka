package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/testutil"
	keepertest "github.com/productscience/inference/testutil/keeper"
	"github.com/productscience/inference/x/inference/keeper"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

// Test flow:
//  1. Submit one accepted PoC v2 validation for a registered validator inside the validation window.
//  2. Record the gas the handler consumed and the event types it emitted.
//  3. The gas equals the pinned value and the emitted events equal the pinned list.
func TestMsgServer_SubmitPocValidationsV2_GasAndEvents(t *testing.T) {
	k, ctx, _ := keepertest.InferenceKeeperReturningMocks(t)
	sdkCtx := sdk.UnwrapSDKContext(ctx).WithBlockHeight(160)
	params, err := k.GetParams(sdkCtx)
	require.NoError(t, err)
	params.PocParams = &types.PocParams{PocV2Enabled: true}
	params.EpochParams = &types.EpochParams{
		PocStageDuration:      50,
		PocExchangeDuration:   20,
		PocValidationDelay:    5,
		PocValidationDuration: 100,
	}
	require.NoError(t, k.SetParams(sdkCtx, params))
	k.SetEffectiveEpochIndex(sdkCtx, 0)
	k.SetEpoch(sdkCtx, &types.Epoch{Index: 1, PocStartBlockHeight: 100})
	registerPoCParticipant(t, k, sdkCtx, testutil.Validator)
	seedPocValidationAdmission(t, k, sdkCtx, testutil.Executor, testPoCModelID, 100)
	msgServer := keeper.NewMsgServerImpl(k)

	const expectedGasConsumed = uint64(37324)
	gasBefore := sdkCtx.GasMeter().GasConsumed()
	eventsBefore := len(sdkCtx.EventManager().Events())

	_, err = msgServer.SubmitPocValidationsV2(sdkCtx, &types.MsgSubmitPocValidationsV2{
		Creator:                  testutil.Validator,
		PocStageStartBlockHeight: 100,
		Validations: []*types.PoCValidationEntryV2{
			{ParticipantAddress: testutil.Executor, ModelId: testPoCModelID, ValidatedWeight: 100},
		},
	})
	require.NoError(t, err)

	var eventTypes []string
	for _, event := range sdkCtx.EventManager().Events()[eventsBefore:] {
		eventTypes = append(eventTypes, event.Type)
	}
	require.Equal(t, expectedGasConsumed, sdkCtx.GasMeter().GasConsumed()-gasBefore)
	require.Equal(t, []string(nil), eventTypes)
}
