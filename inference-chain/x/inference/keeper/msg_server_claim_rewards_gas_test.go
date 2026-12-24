package keeper_test

import (
	"encoding/binary"
	"encoding/hex"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authztypes "github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/productscience/inference/testutil"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// Test flow:
//  1. Claim the settle amount of the previous epoch for a participant that was active in both epochs, paying work and reward coins with vesting.
//  2. Record the gas the claim handler consumed and the event types it emitted.
//  3. The gas equals the pinned value and no event is emitted.
func TestMsgServer_ClaimRewards_GasAndEvents(t *testing.T) {
	k, ms, ctx, mocks := setupKeeperWithMocks(t)
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	mockAccount := NewMockAccount(testutil.Creator)
	seedBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(seedBytes, 1)
	signature, err := mockAccount.key.Sign(seedBytes)
	require.NoError(t, err)

	const claimedEpochIndex = uint64(100)
	const currentEpochIndex = uint64(101)
	k.SetEpoch(ctx, &types.Epoch{Index: claimedEpochIndex, PocStartBlockHeight: 1000})
	k.SetEpoch(ctx, &types.Epoch{Index: currentEpochIndex, PocStartBlockHeight: 2000})
	require.NoError(t, k.SetEffectiveEpochIndex(ctx, currentEpochIndex))
	weights := []*types.ValidationWeight{{MemberAddress: testutil.Creator, Weight: 10}}
	k.SetEpochGroupData(sdkCtx, types.EpochGroupData{EpochIndex: currentEpochIndex, EpochGroupId: 101, PocStartBlockHeight: currentEpochIndex, ValidationWeights: weights})
	k.SetEpochGroupData(sdkCtx, types.EpochGroupData{EpochIndex: claimedEpochIndex, EpochGroupId: 100, PocStartBlockHeight: claimedEpochIndex, ValidationWeights: weights})
	creatorAddr, err := sdk.AccAddressFromBech32(testutil.Creator)
	require.NoError(t, err)
	require.NoError(t, k.Participants.Set(ctx, creatorAddr, types.Participant{Index: testutil.Creator, Address: testutil.Creator, Status: types.ParticipantStatus_ACTIVE}))
	for _, epochID := range []uint64{claimedEpochIndex, currentEpochIndex} {
		k.SetActiveParticipants(ctx, types.ActiveParticipants{EpochId: epochID, Participants: []*types.ActiveParticipant{{Index: testutil.Creator}}})
	}
	require.NoError(t, k.SetSettleAmount(sdkCtx, types.SettleAmount{
		Participant:   testutil.Creator,
		EpochIndex:    claimedEpochIndex,
		WorkCoins:     1000,
		RewardCoins:   500,
		SeedSignature: hex.EncodeToString(signature),
	}))
	k.SetEpochPerformanceSummary(sdkCtx, types.EpochPerformanceSummary{EpochIndex: claimedEpochIndex, ParticipantId: testutil.Creator})
	require.NoError(t, k.SeedEpochGroupValidationEntries(sdkCtx, types.EpochGroupValidations{
		Participant:         testutil.Creator,
		EpochIndex:          claimedEpochIndex,
		ValidatedInferences: []string{"inference1"},
	}))
	mocks.AccountKeeper.EXPECT().HasAccount(gomock.Any(), creatorAddr).Return(true).AnyTimes()
	mocks.AccountKeeper.EXPECT().GetAccount(gomock.Any(), creatorAddr).Return(mockAccount).AnyTimes()
	mocks.AuthzKeeper.EXPECT().GranterGrants(gomock.Any(), gomock.Any()).Return(&authztypes.QueryGranterGrantsResponse{}, nil).AnyTimes()
	mocks.BankKeeper.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), types.ModuleName, creatorAddr, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName, "streamvesting", gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.StreamVestingKeeper.EXPECT().AddVestedRewards(gomock.Any(), testutil.Creator, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	const expectedGasConsumed = uint64(31324)
	claimCtx := ctx.WithBlockHeight(claimDebounceBlocks + 1)
	gasBefore := claimCtx.GasMeter().GasConsumed()
	eventsBefore := len(claimCtx.EventManager().Events())

	resp, err := ms.ClaimRewards(claimCtx, &types.MsgClaimRewards{Creator: testutil.Creator, EpochIndex: claimedEpochIndex, Seed: 1})
	require.NoError(t, err)
	require.Equal(t, "Rewards claimed successfully", resp.Result)

	var eventTypes []string
	for _, event := range claimCtx.EventManager().Events()[eventsBefore:] {
		eventTypes = append(eventTypes, event.Type)
	}
	require.Equal(t, expectedGasConsumed, claimCtx.GasMeter().GasConsumed()-gasBefore)
	require.Empty(t, eventTypes)
}
