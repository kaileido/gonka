package inference_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	authztypes "github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/cosmos/cosmos-sdk/x/group"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/productscience/inference/testutil"
	keepertest "github.com/productscience/inference/testutil/keeper"
	inference "github.com/productscience/inference/x/inference/module"
	"github.com/productscience/inference/x/inference/types"
)

const (
	pinEpochIndex    = uint64(1)
	pinPocStart      = int64(100)
	pinNextPocStart  = int64(140)
	pinModelID       = "pin-model"
	pinGroupID       = uint64(7)
	pinNewGroupID    = uint64(8)
	pinValidatorKey  = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	pinGroupMetadata = "pin-metadata"
)

// Test flow:
// 1. Seed epoch 1 (PoC start 100) with an epoch group, two participants and the PoC data of the next PoC stage.
// 2. Run AppModule.EndBlock at every height from the block before the next PoC start to five blocks after the set-new-validators stage.
// 3. Hash the sorted store diff and the ordered events of each height and compare them, with the gas used, with the values pinned from the base.
func TestEndBlockEpochTransitionPinsStoreWritesAndEvents(t *testing.T) {
	k, ctx, mocks := keepertest.InferenceKeeperReturningMocks(t)

	params, err := k.GetParams(ctx)
	require.NoError(t, err)
	one := types.DecimalFromFloat(1)
	params.PocParams.Models = []*types.PoCModelConfig{{
		ModelId: pinModelID,
		Schemes: []*types.PocSchemeParams{
			{
				Scheme: types.PocScheme_POC_SCHEME_PREFILL,
				SeqLen: 128,
				DynamicCoefficient: &types.DynamicCoefficientModelConfig{
					CoeffMin: one, CoeffMax: one, RelativeDifficulty: one, TargetShareBps: 10_000,
				},
			},
			{
				Scheme:      types.PocScheme_POC_SCHEME_DECODE,
				SeqLen:      256,
				DecodeSteps: 256,
				DynamicCoefficient: &types.DynamicCoefficientModelConfig{
					CoeffMin: one, CoeffMax: one, RelativeDifficulty: one, TargetShareBps: 10_000,
				},
			},
		},
	}}
	params.PocParams.ValidationSlots = 0
	params.DelegationParams = &types.DelegationParams{
		InitialModelId:  pinModelID,
		WThreshold:      types.DecimalFromFloat(0),
		VMin:            1,
		CapFactor:       types.DecimalFromFloat(1),
		DelegationShare: types.DecimalFromFloat(0.1),
	}
	params.CollateralParams.GracePeriodEndEpoch = 0
	params.CollateralParams.BaseWeightRatio = types.DecimalFromFloat(0)
	params.CollateralParams.CollateralPerWeightUnit = types.DecimalFromFloat(1)
	require.NoError(t, k.SetParams(ctx, params))

	require.NoError(t, k.SetEffectiveEpochIndex(ctx, pinEpochIndex))
	require.NoError(t, k.SetEpoch(ctx, &types.Epoch{Index: pinEpochIndex, PocStartBlockHeight: pinPocStart}))
	k.SetModel(ctx, &types.Model{Id: pinModelID, ProposedBy: "genesis"})
	k.SetEpochGroupData(ctx, types.EpochGroupData{
		EpochIndex:          pinEpochIndex,
		EpochGroupId:        pinGroupID,
		PocStartBlockHeight: uint64(pinPocStart),
		SubGroupModels:      []string{pinModelID},
		ValidationWeights: []*types.ValidationWeight{
			{MemberAddress: testutil.Validator, Weight: 100, Reputation: 100},
			{MemberAddress: testutil.Validator2, Weight: 50, Reputation: 100},
		},
	})
	k.SetEpochGroupData(ctx, types.EpochGroupData{
		EpochIndex:          pinEpochIndex,
		EpochGroupId:        pinGroupID,
		ModelId:             pinModelID,
		PocStartBlockHeight: uint64(pinPocStart),
		TotalWeight:         150,
		ValidationWeights: []*types.ValidationWeight{
			{MemberAddress: testutil.Validator, Weight: 100, VotingPower: 100, MlNodes: []*types.MLNodeInfo{{NodeId: testutil.Validator + "-node", PocWeight: 100}}},
			{MemberAddress: testutil.Validator2, Weight: 50, VotingPower: 50, MlNodes: []*types.MLNodeInfo{{NodeId: testutil.Validator2 + "-node", PocWeight: 50}}},
		},
	})
	require.NoError(t, k.SetActiveParticipants(ctx, types.ActiveParticipants{
		EpochId:             pinEpochIndex,
		EpochGroupId:        pinGroupID,
		PocStartBlockHeight: pinPocStart,
		Participants: []*types.ActiveParticipant{
			{Index: testutil.Validator, Weight: 100},
			{Index: testutil.Validator2, Weight: 50},
		},
	}))
	for _, address := range []string{testutil.Validator, testutil.Validator2} {
		require.NoError(t, k.SetParticipant(ctx, types.Participant{
			Index:             address,
			Address:           address,
			Status:            types.ParticipantStatus_ACTIVE,
			ValidatorKey:      pinValidatorKey,
			InferenceUrl:      "http://" + address,
			CurrentEpochStats: types.NewCurrentEpochStats(),
		}))
		require.NoError(t, k.SetHardwareNodes(ctx, &types.HardwareNodes{
			Participant:   address,
			HardwareNodes: []*types.HardwareNode{{LocalId: address + "-node", Models: []string{pinModelID}}},
		}))
		require.NoError(t, k.SetPoCV2StoreCommit(ctx, types.PoCV2StoreCommit{
			ParticipantAddress:       address,
			PocStageStartBlockHeight: pinNextPocStart,
			Count:                    10,
			ModelId:                  pinModelID,
		}))
		for _, validator := range []string{testutil.Validator, testutil.Validator2} {
			require.NoError(t, k.SetPocValidationV2(ctx, types.PoCValidationV2{
				ParticipantAddress:          address,
				ValidatorParticipantAddress: validator,
				PocStageStartBlockHeight:    pinNextPocStart,
				ValidatedWeight:             10,
				ModelId:                     pinModelID,
			}))
		}
		require.NoError(t, k.SetRandomSeed(ctx, types.RandomSeed{Participant: address, EpochIndex: pinEpochIndex, Signature: "seed-" + address}))
		require.NoError(t, k.SetRandomSeed(ctx, types.RandomSeed{Participant: address, EpochIndex: pinEpochIndex + 1, Signature: "next-seed-" + address}))
		require.NoError(t, k.SetMLNodeWeightDistribution(ctx, types.MLNodeWeightDistribution{
			ParticipantAddress:       address,
			PocStageStartBlockHeight: pinNextPocStart,
			ModelId:                  pinModelID,
			Weights:                  []*types.MLNodeWeight{{NodeId: address + "-node", Weight: 10}},
		}))
	}

	mocks.GroupKeeper.EXPECT().CreateGroupWithPolicy(gomock.Any(), gomock.Any()).
		Return(&group.MsgCreateGroupWithPolicyResponse{GroupId: pinNewGroupID, GroupPolicyAddress: testutil.Validator}, nil).AnyTimes()
	mocks.GroupKeeper.EXPECT().GroupInfo(gomock.Any(), gomock.Any()).
		DoAndReturn(func(goCtx context.Context, _ *group.QueryGroupInfoRequest) (*group.QueryGroupInfoResponse, error) {
			metadata := pinGroupMetadata
			if sdk.UnwrapSDKContext(goCtx).BlockHeight() == pinNextPocStart+20 {
				metadata = "changed"
			}
			return &group.QueryGroupInfoResponse{Info: &group.GroupInfo{Id: pinGroupID, Metadata: metadata}}, nil
		}).AnyTimes()
	mocks.GroupKeeper.EXPECT().GroupMembers(gomock.Any(), gomock.Any()).
		Return(&group.QueryGroupMembersResponse{Members: []*group.GroupMember{
			{Member: &group.Member{Address: testutil.Validator, Weight: "100", Metadata: pinValidatorKey}},
			{Member: &group.Member{Address: testutil.Validator2, Weight: "50", Metadata: pinValidatorKey}},
		}}, nil).AnyTimes()
	mocks.GroupKeeper.EXPECT().UpdateGroupMembers(gomock.Any(), gomock.Any()).
		Return(&group.MsgUpdateGroupMembersResponse{}, nil).AnyTimes()
	mocks.GroupKeeper.EXPECT().UpdateGroupMetadata(gomock.Any(), gomock.Any()).
		Return(&group.MsgUpdateGroupMetadataResponse{}, nil).AnyTimes()
	mocks.CollateralKeeper.EXPECT().GetCollateral(gomock.Any(), gomock.Any()).
		Return(sdk.NewInt64Coin("gonka", 1_000_000), true).AnyTimes()
	mocks.CollateralKeeper.EXPECT().AdvanceEpoch(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().MintCoins(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().BurnCoins(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().SendCoinsFromModuleToAccount(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().SendCoinsFromAccountToModule(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.BankKeeper.EXPECT().LogSubAccountTransaction(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	mocks.StreamVestingKeeper.EXPECT().AdvanceEpoch(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mocks.StreamVestingKeeper.EXPECT().AddVestedRewards(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	for _, address := range []string{testutil.Validator, testutil.Validator2} {
		accAddress := sdk.MustAccAddressFromBech32(address)
		account := authtypes.NewBaseAccount(accAddress, secp256k1.GenPrivKeyFromSecret([]byte(address)).PubKey(), 0, 0)
		mocks.AccountKeeper.EXPECT().GetAccount(gomock.Any(), accAddress).Return(account).AnyTimes()
	}
	mocks.AuthzKeeper.EXPECT().GranterGrants(gomock.Any(), gomock.Any()).Return(&authztypes.QueryGranterGrantsResponse{}, nil).AnyTimes()
	setComputeValidatorsHeights := []int64{}
	mocks.StakingKeeper.EXPECT().SetComputeValidators(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(c sdk.Context, results []stakingkeeper.ComputeResult, _ bool) ([]stakingtypes.Validator, error) {
			setComputeValidatorsHeights = append(setComputeValidatorsHeights, c.BlockHeight())
			return nil, nil
		}).AnyTimes()

	am := inference.NewAppModule(nil, k, mocks.AccountKeeper, nil, nil, nil)

	inferenceStore, ok := ctx.MultiStore().(interface {
		GetStoreByName(string) storetypes.Store
	}).GetStoreByName(types.StoreKey).(storetypes.KVStore)
	require.True(t, ok, "inference store must be a KV store")
	dump := func() map[string]string {
		out := map[string]string{}
		iterator := inferenceStore.Iterator(nil, nil)
		defer iterator.Close()
		for ; iterator.Valid(); iterator.Next() {
			out[string(iterator.Key())] = string(iterator.Value())
		}
		return out
	}

	before := dump()
	steps := make([]string, 0, 32)
	for height := pinNextPocStart - 1; height <= pinNextPocStart+25; height++ {
		stepCtx := ctx.WithBlockHeight(height).
			WithBlockTime(time.Unix(1_700_000_000+height*5, 0)).
			WithGasMeter(storetypes.NewInfiniteGasMeter()).
			WithEventManager(sdk.NewEventManager())
		require.NoError(t, am.EndBlock(stepCtx), "height %d", height)

		after := dump()
		changed := make([]string, 0)
		for key, value := range after {
			if old, found := before[key]; !found || old != value {
				changed = append(changed, key+"="+value)
			}
		}
		for key := range before {
			if _, found := after[key]; !found {
				changed = append(changed, key+"=<deleted>")
			}
		}
		sort.Strings(changed)
		before = after

		var events strings.Builder
		for _, event := range stepCtx.EventManager().Events() {
			events.WriteString(event.Type)
			for _, attribute := range event.Attributes {
				events.WriteString("|" + attribute.Key + "=" + attribute.Value)
			}
			events.WriteString("\n")
		}
		digest := sha256.Sum256([]byte(strings.Join(changed, "\n") + "\n--events--\n" + events.String()))
		steps = append(steps, fmt.Sprintf("%d writes=%d events=%d gas=%d digest=%s",
			height, len(changed), len(stepCtx.EventManager().Events()), stepCtx.GasMeter().GasConsumed(),
			hex.EncodeToString(digest[:8])))
	}
	require.Equal(t, []int64{pinNextPocStart + 20}, setComputeValidatorsHeights)
	require.Equal(t, pinExpectedSteps, steps)
}

var pinExpectedSteps = []string{
	"139 writes=2 events=0 gas=29060 digest=1ff6f4cd6d2e7a41",
	"140 writes=6 events=0 gas=104198 digest=2f324fabbb86bd2d",
	"141 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"142 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"143 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"144 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"145 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"146 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"147 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"148 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"149 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"150 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"151 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"152 writes=2 events=0 gas=66652 digest=e280d24b624c43e1",
	"153 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"154 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"155 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"156 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"157 writes=0 events=0 gas=29180 digest=ae1fe4a06ef96be3",
	"158 writes=14 events=1 gas=336650 digest=6ab506e9c3dfe81a",
	"159 writes=6 events=0 gas=125994 digest=2f4b6a87150a0c76",
	"160 writes=0 events=0 gas=56912 digest=ae1fe4a06ef96be3",
	"161 writes=0 events=0 gas=30950 digest=ae1fe4a06ef96be3",
	"162 writes=0 events=0 gas=30950 digest=ae1fe4a06ef96be3",
	"163 writes=0 events=0 gas=30950 digest=ae1fe4a06ef96be3",
	"164 writes=0 events=0 gas=30950 digest=ae1fe4a06ef96be3",
	"165 writes=0 events=0 gas=30950 digest=ae1fe4a06ef96be3",
}
