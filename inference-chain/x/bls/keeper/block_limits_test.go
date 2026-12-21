package keeper

import (
	"bytes"
	"encoding/binary"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/x/bls/types"
)

const productionExpiredRequestsPerBlock = 200
const productionRetriesPerBlock = 100

func requestIndexedSignatures(t *testing.T, k Keeper, ctx sdk.Context, epochID uint64, count int) [][]byte {
	t.Helper()

	requestIDs := make([][]byte, 0, count)
	for index := 0; index < count; index++ {
		requestID := make([]byte, 32)
		binary.BigEndian.PutUint32(requestID, uint32(index))
		require.NoError(t, k.RequestThresholdSignature(ctx, types.SigningData{
			CurrentEpochId: epochID,
			ChainId:        bytes.Repeat([]byte{0x11}, 32),
			RequestId:      requestID,
			Data:           [][]byte{bytes.Repeat([]byte{0x22}, 32)},
		}))
		requestIDs = append(requestIDs, requestID)
	}

	return requestIDs
}

func countRequestsWithStatus(t *testing.T, k Keeper, ctx sdk.Context, requestIDs [][]byte, status types.ThresholdSigningStatus) int {
	t.Helper()

	count := 0
	for _, requestID := range requestIDs {
		request, err := k.GetSigningStatus(ctx, requestID)
		require.NoError(t, err)
		if request.Status == status {
			count++
		}
	}

	return count
}

// Test flow:
//  1. Build a keeper with no options, the way ProvideModule does, and another with zero limits, and file 201 requests that share one deadline on each.
//  2. Run the deadline pass at that height and check exactly 200 requests expired and one is still collecting.
//  3. Run the next block and check the last request expired.
func TestProcessThresholdSigningDeadlines_DefaultLimitExpiresTwoHundredPerBlock(t *testing.T) {
	cases := map[string][]Option{
		"no option":   nil,
		"zero limits": {WithBlockLimits(BlockLimits{})},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			k, ctx := setupBlsKeeperForRetryTests(t, opts...)
			epochID := uint64(406)
			setSignedEpochForRetryTests(t, k, ctx, epochID)
			setMaxSigningAttemptsForRetryTests(t, k, ctx, 1)

			requestIDs := requestIndexedSignatures(t, k, ctx, epochID, productionExpiredRequestsPerBlock+1)
			request, err := k.GetSigningStatus(ctx, requestIDs[0])
			require.NoError(t, err)

			expiryCtx := ctx.WithBlockHeight(request.DeadlineBlockHeight)
			require.NoError(t, k.ProcessThresholdSigningDeadlines(expiryCtx))
			require.Equal(t, productionExpiredRequestsPerBlock, countRequestsWithStatus(t, k, expiryCtx, requestIDs, types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED))
			require.Equal(t, 1, countRequestsWithStatus(t, k, expiryCtx, requestIDs, types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES))

			nextBlockCtx := expiryCtx.WithBlockHeight(expiryCtx.BlockHeight() + 1)
			require.NoError(t, k.ProcessThresholdSigningDeadlines(nextBlockCtx))
			require.Equal(t, productionExpiredRequestsPerBlock+1, countRequestsWithStatus(t, k, nextBlockCtx, requestIDs, types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED))
		})
	}
}

// Test flow:
//  1. Build a keeper whose completion-retry limit is one and queue two completed requests.
//  2. Run the retry pass once and check one queue entry is cleared and one remains.
//  3. Run it again and check the queue is empty.
func TestProcessCompletedPostProcessRetries_RespectsPerBlockLimit(t *testing.T) {
	k, ctx := setupBlsKeeperForRetryTests(t, WithBlockLimits(BlockLimits{MaxCompletedPostProcessRetries: 1}))

	requestIDs := [][]byte{bytes.Repeat([]byte{0x31}, 32), bytes.Repeat([]byte{0x32}, 32)}
	for _, requestID := range requestIDs {
		require.NoError(t, k.storeThresholdSigningRequest(ctx, &types.ThresholdSigningRequest{
			RequestId:      requestID,
			CurrentEpochId: 778,
			Status:         types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED,
		}))
		k.enqueueCompletedPostProcessRetry(ctx, requestID)
	}

	queuedCount := func() int {
		kvStore := k.storeService.OpenKVStore(ctx)
		count := 0
		for _, requestID := range requestIDs {
			value, err := kvStore.Get(types.CompletedPostProcessRetryKey(requestID))
			require.NoError(t, err)
			if value != nil {
				count++
			}
		}
		return count
	}

	require.NoError(t, k.ProcessCompletedPostProcessRetries(ctx))
	require.Equal(t, 1, queuedCount())

	require.NoError(t, k.ProcessCompletedPostProcessRetries(ctx))
	require.Equal(t, 0, queuedCount())
}

// Test flow:
//  1. Build a keeper with no options and queue 101 completed requests for a post-process retry.
//  2. Run the retry pass and check 100 entries left the queue and one remains.
func TestProcessCompletedPostProcessRetries_DefaultLimitIsOneHundred(t *testing.T) {
	k, ctx := setupBlsKeeperForRetryTests(t)

	requestIDs := make([][]byte, 0, productionRetriesPerBlock+1)
	for index := 0; index < productionRetriesPerBlock+1; index++ {
		requestID := make([]byte, 32)
		binary.BigEndian.PutUint32(requestID, uint32(index))
		require.NoError(t, k.storeThresholdSigningRequest(ctx, &types.ThresholdSigningRequest{
			RequestId:      requestID,
			CurrentEpochId: 779,
			Status:         types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED,
		}))
		k.enqueueCompletedPostProcessRetry(ctx, requestID)
		requestIDs = append(requestIDs, requestID)
	}

	require.NoError(t, k.ProcessCompletedPostProcessRetries(ctx))

	kvStore := k.storeService.OpenKVStore(ctx)
	queued := 0
	for _, requestID := range requestIDs {
		value, err := kvStore.Get(types.CompletedPostProcessRetryKey(requestID))
		require.NoError(t, err)
		if value != nil {
			queued++
		}
	}
	require.Equal(t, 1, queued)
}
