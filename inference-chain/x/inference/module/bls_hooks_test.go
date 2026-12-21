package inference_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/testutil"
	keepertest "github.com/productscience/inference/testutil/keeper"
	inference "github.com/productscience/inference/x/inference/module"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// Test flow:
//  1. Store a pending bridge mint under a BLS request id and expect the escrow refund payment to the creator.
//  2. Report the signing as failed through the module's BLS hooks.
//  3. The hook closes the retry, pays the refund, clears the pending entry and emits bridge_operation_auto_refunded.
func TestBlsHooks_FailedSigningRefundsPendingMint(t *testing.T) {
	k, ctx, mocks := keepertest.InferenceKeeperReturningMocks(t)
	requestID := bytes.Repeat([]byte{0x51}, 32)
	requestKey := hex.EncodeToString(requestID)
	require.NoError(t, k.BridgeMintRefundsMap.Set(ctx, requestKey, types.MsgRequestBridgeMint{
		Creator:            testutil.Creator,
		Amount:             "1000",
		DestinationAddress: "0xabc",
		ChainId:            "ethereum",
	}))
	creatorAddr, err := sdk.AccAddressFromBech32(testutil.Creator)
	require.NoError(t, err)
	refundCoins := sdk.NewCoins(sdk.NewCoin(types.BaseCoin, math.NewInt(1000)))
	mocks.BankKeeper.EXPECT().
		SendCoinsFromModuleToAccount(gomock.Any(), types.BridgeEscrowAccName, creatorAddr, refundCoins, "bridge_release").
		Return(nil).
		Times(1)

	closeRetry, err := inference.NewBlsHooks(k).AfterThresholdSigningFailed(ctx, requestID, 7, "deadline expired")

	require.NoError(t, err)
	require.True(t, closeRetry)
	_, err = k.BridgeMintRefundsMap.Get(ctx, requestKey)
	require.ErrorIs(t, err, collections.ErrNotFound)
	var autoRefundEvents int
	for _, event := range ctx.EventManager().Events() {
		if event.Type == "bridge_operation_auto_refunded" {
			autoRefundEvents++
		}
	}
	require.Equal(t, 1, autoRefundEvents)
}

// Test flow:
//  1. Store a pending bridge mint under a BLS request id and another under an unrelated id.
//  2. Report the first signing as completed through the module's BLS hooks.
//  3. Only the completed request's pending entry is cleared and no refund is paid.
func TestBlsHooks_CompletedSigningClearsOnlyItsPendingEntry(t *testing.T) {
	k, ctx, _ := keepertest.InferenceKeeperReturningMocks(t)
	completedID := bytes.Repeat([]byte{0x52}, 32)
	otherID := bytes.Repeat([]byte{0x53}, 32)
	pending := types.MsgRequestBridgeMint{Creator: testutil.Creator, Amount: "1000", DestinationAddress: "0xabc", ChainId: "ethereum"}
	require.NoError(t, k.BridgeMintRefundsMap.Set(ctx, hex.EncodeToString(completedID), pending))
	require.NoError(t, k.BridgeMintRefundsMap.Set(ctx, hex.EncodeToString(otherID), pending))

	require.NoError(t, inference.NewBlsHooks(k).AfterThresholdSigningCompleted(ctx, completedID, 7))

	_, err := k.BridgeMintRefundsMap.Get(ctx, hex.EncodeToString(completedID))
	require.ErrorIs(t, err, collections.ErrNotFound)
	_, err = k.BridgeMintRefundsMap.Get(ctx, hex.EncodeToString(otherID))
	require.NoError(t, err)
}
