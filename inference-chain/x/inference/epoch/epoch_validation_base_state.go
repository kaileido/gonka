package epoch

import (
	"cmp"
	"context"
	"encoding/hex"
	"slices"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

type effectiveValidationBaseState struct {
	participants              []*types.ActiveParticipant
	weights                   map[string]int64
	totalWeight               int64
	existingModelVotingPowers []*types.ModelVotingPowers
}

// getEffectiveValidationBaseState reads consensus weights and per-model voting
// powers from EpochGroupData, filtered by SDK group membership. Members removed
// mid-epoch (weight set to 0 in SDK group) are excluded because GetGroupMembers
// does not return them.
//
// Epoch 0 has no model-aware voting powers yet. Zero-voter confirmation
// accounting models stay on ConfirmationWeightScales, not here, so they
// are not treated as already-active by regular PoC bootstrap.
func (am Module) getEffectiveValidationBaseState(ctx context.Context) effectiveValidationBaseState {
	epochIndex, found := am.keeper.GetEffectiveEpochIndex(ctx)
	if !found {
		return emptyValidationBaseState()
	}

	if epochIndex == 0 {
		return am.getEpochZeroValidationBaseState(ctx)
	}

	currentGroup, err := am.keeper.GetCurrentEpochGroup(ctx)
	if err != nil || currentGroup == nil {
		am.LogError("getEffectiveValidationBaseState: failed to get current epoch group", types.PoC, "error", err)
		return emptyValidationBaseState()
	}

	rootMembers, err := currentGroup.GetGroupMembers(ctx)
	if err != nil {
		am.LogError("getEffectiveValidationBaseState: failed to get root group members", types.PoC, "error", err)
		return emptyValidationBaseState()
	}
	liveMemberSet := make(map[string]bool, len(rootMembers))
	for _, m := range rootMembers {
		liveMemberSet[m.Member.Address] = true
	}

	rootGroupData := currentGroup.GroupData
	trustWeights := map[string]int64{}
	if activeParticipants, found := am.keeper.GetActiveParticipants(ctx, epochIndex); found {
		trustWeights = resolveTrustWeights(activeParticipants.Participants, activeParticipants.CapWeightApplied)
	}
	consensusWeights := make(map[string]int64, len(rootGroupData.ValidationWeights))
	totalWeight := int64(0)
	participants := make([]*types.ActiveParticipant, 0, len(rootGroupData.ValidationWeights))
	for _, vw := range rootGroupData.ValidationWeights {
		if vw == nil || !liveMemberSet[vw.MemberAddress] {
			continue
		}
		weight := vw.Weight
		if trustWeight, ok := trustWeights[vw.MemberAddress]; ok {
			weight = trustWeight
		}
		consensusWeights[vw.MemberAddress] = weight
		totalWeight += weight
		participants = append(participants, &types.ActiveParticipant{
			Index:  vw.MemberAddress,
			Weight: weight,
		})
	}

	modelVPMap := make(map[string]map[string]int64)
	for _, modelID := range rootGroupData.SubGroupModels {
		subGroup, err := currentGroup.GetSubGroup(ctx, modelID)
		if err != nil || subGroup == nil {
			continue
		}
		subMembers, err := subGroup.GetGroupMembers(ctx)
		if err != nil {
			continue
		}
		liveSubSet := make(map[string]bool, len(subMembers))
		for _, m := range subMembers {
			liveSubSet[m.Member.Address] = true
		}
		for _, vw := range subGroup.GroupData.ValidationWeights {
			if vw == nil || !liveSubSet[vw.MemberAddress] {
				continue
			}
			if vw.VotingPower > 0 {
				if modelVPMap[modelID] == nil {
					modelVPMap[modelID] = make(map[string]int64)
				}
				modelVPMap[modelID][vw.MemberAddress] = vw.VotingPower
			}
		}
	}

	return effectiveValidationBaseState{
		participants:              participants,
		weights:                   consensusWeights,
		totalWeight:               totalWeight,
		existingModelVotingPowers: modelVPMapToSlice(modelVPMap),
	}
}

func modelHasActiveVotingPower(mvp *types.ModelVotingPowers) bool {
	if mvp == nil || mvp.ModelId == "" {
		return false
	}
	for _, vp := range mvp.VotingPowers {
		if vp != nil && vp.VotingPower > 0 {
			return true
		}
	}
	return false
}

func modelVPMapToSlice(modelVPMap map[string]map[string]int64) []*types.ModelVotingPowers {
	modelWeights := make([]*types.ModelVotingPowers, 0, len(modelVPMap))
	for modelID, vps := range modelVPMap {
		modelWeights = append(modelWeights, &types.ModelVotingPowers{
			ModelId:      modelID,
			VotingPowers: types.VotingPowerMapToSlice(vps),
		})
	}
	slices.SortFunc(modelWeights, func(a, b *types.ModelVotingPowers) int {
		return cmp.Compare(a.ModelId, b.ModelId)
	})
	return modelWeights
}

func emptyValidationBaseState() effectiveValidationBaseState {
	return effectiveValidationBaseState{
		weights: map[string]int64{},
	}
}

// computeStoreCommitVotingPowers builds validation-time voting powers by combining:
// - existing model voting powers from the provided base state
// - bootstrap-model voting powers derived from bootstrap delegation + consensus weights + store commits
func (am Module) computeStoreCommitVotingPowers(ctx context.Context, baseState effectiveValidationBaseState, snapshotKey int64, logContext string) ([]*types.ModelVotingPowers, int64) {
	consensusWeights := baseState.weights
	totalNetworkWeight := baseState.totalWeight
	if totalNetworkWeight == 0 {
		return nil, 0
	}

	mergedValidationVotingPowers := make(map[string]map[string]int64, len(baseState.existingModelVotingPowers))
	for _, mvw := range baseState.existingModelVotingPowers {
		if !modelHasActiveVotingPower(mvw) {
			continue
		}
		mergedValidationVotingPowers[mvw.ModelId] = types.VotingPowerSliceToMap(mvw.VotingPowers)
	}

	_, bootstrapDelegations, _, found := am.loadBootstrapSnapshotState(ctx)
	if !found {
		am.LogError("computeStoreCommitVotingPowers: bootstrap delegation snapshot not found", types.PoC,
			"context", logContext)
		bootstrapDelegations = map[string]map[string]string{}
	}

	allStoreCommits, err := am.keeper.GetAllPoCV2StoreCommitsForStage(ctx, snapshotKey)
	if err != nil {
		am.LogError("computeStoreCommitVotingPowers: Failed to get store commits", types.PoC,
			"context", logContext, "error", err)
		return nil, totalNetworkWeight
	}
	// Bootstrap intent is frozen at start_poc - deploy_window. If a participant
	// switches from intent to delegation after that snapshot, the late delegation
	// is intentionally ignored for the current bootstrap-model validation path.
	bootstrapModelStoreCommitKeys := make([]types.PoCParticipantModelKey, 0, len(allStoreCommits))
	for _, key := range sortedStoreCommitKeys(allStoreCommits) {
		if _, alreadyActive := mergedValidationVotingPowers[key.ModelID]; alreadyActive {
			continue
		}
		bootstrapModelStoreCommitKeys = append(bootstrapModelStoreCommitKeys, key)
	}

	bootstrapModelVotingPowers := ComputeModelVotingPowers(bootstrapModelStoreCommitKeys, consensusWeights, bootstrapDelegations)
	for _, modelID := range sortedKeys(bootstrapModelVotingPowers) {
		vps := bootstrapModelVotingPowers[modelID]
		mergedValidationVotingPowers[modelID] = vps
	}
	if len(allStoreCommits) > 0 && len(mergedValidationVotingPowers) == 0 {
		am.LogError("computeStoreCommitVotingPowers: store commits exist but validation snapshot has no models", types.PoC,
			"context", logContext,
			"numStoreCommits", len(allStoreCommits),
		)
	}

	var modelWeights []*types.ModelVotingPowers
	for modelID, vps := range mergedValidationVotingPowers {
		modelWeights = append(modelWeights, &types.ModelVotingPowers{
			ModelId:      modelID,
			VotingPowers: types.VotingPowerMapToSlice(vps),
		})
	}
	slices.SortFunc(modelWeights, func(a, b *types.ModelVotingPowers) int {
		return cmp.Compare(a.ModelId, b.ModelId)
	})
	return modelWeights, totalNetworkWeight
}

// writeValidationSnapshot writes a PoCValidationSnapshot with the given voting powers.
func (am Module) writeValidationSnapshot(
	ctx context.Context, blockHeight, snapshotKey int64, logContext string,
	modelWeights []*types.ModelVotingPowers, totalWeight int64,
) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	blockTime := sdkCtx.BlockTime().Unix()

	var generationStartTimestamp int64
	existingSnapshot, found, _ := am.keeper.GetPoCValidationSnapshot(ctx, snapshotKey)
	if found {
		generationStartTimestamp = existingSnapshot.GenerationStartTimestamp
	}

	snapshot := types.PoCValidationSnapshot{
		PocStageStartHeight:      snapshotKey,
		SnapshotHeight:           blockHeight,
		AppHash:                  hex.EncodeToString(sdkCtx.HeaderInfo().AppHash),
		ModelVotingPowers:        modelWeights,
		TotalNetworkWeight:       totalWeight,
		GenerationStartTimestamp: generationStartTimestamp,
		ExchangeEndTimestamp:     blockTime,
	}

	if err := am.keeper.SetPoCValidationSnapshot(ctx, snapshot); err != nil {
		am.LogError("writeValidationSnapshot: Failed to store", types.PoC,
			"context", logContext, "error", err)
		return
	}

	am.LogInfo("writeValidationSnapshot: Stored validation snapshot", types.PoC,
		"context", logContext,
		"snapshotKey", snapshotKey,
		"snapshotHeight", blockHeight,
		"numModels", len(modelWeights),
		"totalNetworkWeight", totalWeight,
		"exchangeEndTimestamp", blockTime,
	)
}
