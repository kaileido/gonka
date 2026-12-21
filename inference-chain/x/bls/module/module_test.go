package bls_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/stretchr/testify/require"

	keepertest "github.com/productscience/inference/testutil/keeper"
	bls "github.com/productscience/inference/x/bls/module"
	"github.com/productscience/inference/x/bls/types"
)

const (
	productionExpiredRequestsPerBlock = 200
	signingEpochID                    = uint64(9)
)

// Test flow:
//  1. Build the keeper the way ProvideModule does, with no options, and file 201 signing requests that share one deadline.
//  2. Run the module EndBlock at that height and check 200 requests expired and one is still collecting.
//  3. Run EndBlock on the next block and check the last request expired.
func TestEndBlockExpiresTwoHundredSigningRequestsPerBlock(t *testing.T) {
	k, ctx := keepertest.BlsKeeper(t)
	params := types.DefaultParams()
	params.MaxSigningAttempts = 1
	require.NoError(t, k.SetParams(ctx, params))
	require.NoError(t, k.SetEpochBLSData(ctx, types.EpochBLSData{
		EpochId:        signingEpochID,
		DkgPhase:       types.DKGPhase_DKG_PHASE_SIGNED,
		GroupPublicKey: []byte{1},
	}))

	requestIDs := make([][]byte, 0, productionExpiredRequestsPerBlock+1)
	for index := 0; index <= productionExpiredRequestsPerBlock; index++ {
		requestID := make([]byte, 32)
		binary.BigEndian.PutUint32(requestID, uint32(index))
		require.NoError(t, k.RequestThresholdSignature(ctx, types.SigningData{
			CurrentEpochId: signingEpochID,
			ChainId:        bytes.Repeat([]byte{0x11}, 32),
			RequestId:      requestID,
			Data:           [][]byte{bytes.Repeat([]byte{0x22}, 32)},
		}))
		requestIDs = append(requestIDs, requestID)
	}
	first, err := k.GetSigningStatus(ctx, requestIDs[0])
	require.NoError(t, err)

	countExpired := func(blockHeight int64) int {
		count := 0
		for _, requestID := range requestIDs {
			request, err := k.GetSigningStatus(ctx.WithBlockHeight(blockHeight), requestID)
			require.NoError(t, err)
			if request.Status == types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED {
				count++
			}
		}
		return count
	}

	module := bls.NewAppModule(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), k, nil, nil)

	require.NoError(t, module.EndBlock(ctx.WithBlockHeight(first.DeadlineBlockHeight)))
	require.Equal(t, productionExpiredRequestsPerBlock, countExpired(first.DeadlineBlockHeight))

	require.NoError(t, module.EndBlock(ctx.WithBlockHeight(first.DeadlineBlockHeight+1)))
	require.Equal(t, productionExpiredRequestsPerBlock+1, countExpired(first.DeadlineBlockHeight+1))
}
