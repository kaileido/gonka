package epoch

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/productscience/inference/x/inference/types"
)

func createNewEpoch(prevEpoch types.Epoch, blockHeight int64) *types.Epoch {
	return &types.Epoch{
		Index:               getNextEpochIndex(prevEpoch),
		PocStartBlockHeight: int64(blockHeight),
	}
}

func (am Module) initializeUpcomingEpochModelGroups(ctx context.Context, parentGroup *epochgroup.EpochGroup) error {
	if parentGroup == nil {
		return nil
	}

	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		return err
	}

	for _, modelConfig := range params.PocParams.GetModelConfigs() {
		if modelConfig == nil || modelConfig.ModelId == "" {
			continue
		}

		model, found := am.keeper.GetGovernanceModel(ctx, modelConfig.ModelId)
		if !found || model == nil {
			return fmt.Errorf("poc model %q missing from governance models", modelConfig.ModelId)
		}

		if _, err := parentGroup.CreateSubGroup(ctx, model); err != nil {
			return err
		}
	}

	return nil
}

func getNextEpochIndex(prevEpoch types.Epoch) uint64 {
	return prevEpoch.Index + 1
}

type weightPipelineResult struct {
	participants       []*types.ActiveParticipant
	participationState *epochParticipationState
	groupSummaries     []GroupSummary
	consensusWeights   map[string]int64
	penaltyAccumulator *PenaltyAccumulator
	penalties          []*types.DelegationRewardPenalty
	rewardTransfers    []*types.DelegationRewardTransfer
	beforeCollateral   map[string]int64
	collateralErr      error
}

func hasPositiveWeight(participants []*types.ActiveParticipant) bool {
	for _, participant := range participants {
		if participant != nil && participant.Weight > 0 {
			return true
		}
	}
	return false
}

func (am Module) runWeightPipeline(
	ctx context.Context,
	participants []*types.ActiveParticipant,
	params types.Params,
	upcomingEpoch types.Epoch,
	measurementHeight int64,
	previous *previousConfirmedWeights,
) (weightPipelineResult, error) {
	participation, err := am.prepareEpochParticipationState(
		ctx,
		participants,
		params,
		upcomingEpoch.PocStartBlockHeight,
		upcomingEpoch.Index,
		measurementHeight,
		previous,
	)
	if err != nil {
		return weightPipelineResult{}, err
	}
	consensusWeights, groupSummaries := participation.calculator.ComputeConsensusWeights(participation.eligibleModels)
	for _, participant := range participants {
		participant.Weight = consensusWeights[participant.Index]
	}

	adjParams := am.delegationAdjustmentParams(params)
	penaltyStartEpochByModel := modelPenaltyStartEpochs(params.PocParams)
	acc := NewPenaltyAccumulator(participants)
	AccumulateDelegationPenalties(
		acc,
		participation.calculator,
		participation.eligibleModels,
		participation.participationByModel,
		adjParams,
		upcomingEpoch.Index,
		penaltyStartEpochByModel,
	)
	AccumulateBootstrapPenalties(
		acc,
		participation.bootstrapPenaltyByModel,
		participation.eligibleModels,
		adjParams,
		upcomingEpoch.Index,
		penaltyStartEpochByModel,
	)
	rewardTransfers := BuildDelegationRewardTransfers(
		participation.calculator,
		participation.eligibleModels,
		participation.participationByModel,
		adjParams,
		upcomingEpoch.Index,
		penaltyStartEpochByModel,
	)

	beforeCollateral := make(map[string]int64, len(participants))
	for _, participant := range participants {
		beforeCollateral[participant.Index] = participant.Weight
	}

	collateralErr := am.keeper.AdjustWeightsByCollateral(ctx, participants)
	participants = am.applyEpochPowerCapping(ctx, participants)

	return weightPipelineResult{
		participants:       participants,
		participationState: participation,
		groupSummaries:     groupSummaries,
		consensusWeights:   consensusWeights,
		penaltyAccumulator: acc,
		penalties:          acc.RewardPenalties(),
		rewardTransfers:    rewardTransfers.Records(),
		beforeCollateral:   beforeCollateral,
		collateralErr:      collateralErr,
	}, nil
}

// onSetNewValidatorsStage handles validator switching and epoch group activation.
// This stage is responsible for:
// - Computing unit of compute price for the upcoming epoch
// - Moving the upcoming epoch group to effective status
// - Switching the active validator set
// - Setting the effective epoch index
// This stage executes at IsSetNewValidatorsStage(blockHeight) and should run after
// all epoch formation logic has completed in onEndOfPoCValidationStage.
// The stage focuses solely on validator switching, with all epoch preparation
// handled by the previous stage for clean separation of concerns.
// The new validator set becomes active at H+2.
func (am Module) onSetNewValidatorsStage(ctx context.Context, blockHeight int64, blockTime int64) {
	am.LogInfo("onSetNewValidatorsStage start", types.Stages, "blockHeight", blockHeight)

	upcomingEpoch, found := am.keeper.GetUpcomingEpoch(ctx)
	if !found || upcomingEpoch == nil {
		am.LogError("onSetNewValidatorsStage: Unable to get upcoming epoch group", types.EpochGroup)
		return
	}

	upcomingEg, err := am.keeper.GetEpochGroupForEpoch(ctx, *upcomingEpoch)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: Unable to get epoch group for upcoming epoch", types.EpochGroup,
			"upcomingEpoch.Index", upcomingEpoch.Index, "upcomingEpoch.PocStartBlockHeight", upcomingEpoch.PocStartBlockHeight, "error", err.Error())
		return
	}

	// Cache model capacities for the new epoch to enable fast dynamic pricing calculations
	err = am.keeper.CacheAllModelCapacities(ctx)
	if err != nil {
		am.LogError("Failed to cache model capacities for new epoch", types.Pricing, "error", err, "blockHeight", blockHeight)
		// Don't return error - epoch transition should continue even if capacity caching fails
	}

	unitOfComputePrice, err := am.computePrice(ctx, *upcomingEpoch, upcomingEg)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: Unable to compute price", types.Pricing, "error", err.Error())
		return
	}

	// TODO: Move this so active participants are set 1 block before new validators
	am.moveUpcomingToEffectiveGroup(ctx, blockHeight, unitOfComputePrice)

	// The validation snapshot is only needed during PoC validation of this epoch and
	// can be dropped now. The preserved-nodes snapshot must survive until settlement
	// and claims for this epoch are done -- the Prune pass reclaims it later.
	if err := am.keeper.DeletePoCValidationSnapshot(ctx, upcomingEpoch.PocStartBlockHeight); err != nil {
		am.LogWarn("onSetNewValidatorsStage: Failed to delete validation snapshot", types.PoC,
			"pocStartBlockHeight", upcomingEpoch.PocStartBlockHeight, "error", err)
	}
}

func (am Module) captureGenerationStartTimestamp(
	ctx context.Context,
	blockTime, pocStartBlockHeight int64,
	preservedSnapshot types.PreservedNodesSnapshot,
) error {
	validationSnapshot := types.PoCValidationSnapshot{
		PocStageStartHeight:      pocStartBlockHeight,
		GenerationStartTimestamp: blockTime,
	}
	if err := am.keeper.SetPoCValidationSnapshot(ctx, validationSnapshot); err != nil {
		am.LogError("captureGenerationStartTimestamp: Failed to store validation snapshot", types.PoC,
			"pocStartBlockHeight", pocStartBlockHeight, "error", err)
		return err
	}
	if err := am.keeper.SetPreservedNodesSnapshot(ctx, preservedSnapshot); err != nil {
		am.LogError("captureGenerationStartTimestamp: Failed to store preserved snapshot", types.PoC,
			"pocStartBlockHeight", pocStartBlockHeight, "error", err)
		return err
	}
	am.LogInfo("captureGenerationStartTimestamp: Stored", types.PoC,
		"pocStartBlockHeight", pocStartBlockHeight,
		"generationStartTimestamp", blockTime)
	return nil
}

// captureValidationSnapshot stores per-model voting powers and app_hash at validation phase start
// for deterministic sampling synchronization between chain and DAPI.
//
// For regular PoC:
// - models already present in AP(N).voting_powers reuse those voting powers
// - new models derive voting powers from bootstrap delegation + AP(N).weight + store commits
// DIRECT = who submitted store commits for the new-model branch.
//
// For confirmation PoC: voting powers come from AP(N).voting_powers (already delegation-resolved
// at epoch formation). DIRECT = who was assigned models in AP(N).
func (am Module) captureValidationSnapshot(ctx context.Context, blockHeight, snapshotKey int64, logContext string) {
	baseState := am.getEffectiveValidationBaseState(ctx)
	modelWeights, totalWeight := am.computeStoreCommitVotingPowers(ctx, baseState, snapshotKey, logContext)
	am.writeValidationSnapshot(ctx, blockHeight, snapshotKey, logContext, modelWeights, totalWeight)
}

// captureConfirmationValidationSnapshot is like captureValidationSnapshot but uses
// stored voting powers instead of computing from store commits. Uses the filtered
// path to exclude members removed mid-epoch.
func (am Module) captureConfirmationValidationSnapshot(ctx context.Context, blockHeight, snapshotKey int64) {
	baseState := am.getEffectiveValidationBaseState(ctx)
	scales := am.currentConfirmationWeightScales(ctx)
	am.writeValidationSnapshot(ctx, blockHeight, snapshotKey, "confirmation PoC",
		withAccountingPlaceholderModels(baseState.existingModelVotingPowers, scales),
		baseState.totalWeight)
}

func (am Module) currentConfirmationWeightScales(ctx context.Context) []*types.ConfirmationWeightScale {
	currentGroup, err := am.keeper.GetCurrentEpochGroup(ctx)
	if err != nil || currentGroup == nil || currentGroup.GroupData == nil {
		return nil
	}
	return currentGroup.GroupData.ConfirmationWeightScales
}

// withAccountingPlaceholderModels keeps zero-voter accounting models visible on
// confirmation snapshots without treating them as active validation models.
func withAccountingPlaceholderModels(
	modelWeights []*types.ModelVotingPowers,
	scales []*types.ConfirmationWeightScale,
) []*types.ModelVotingPowers {
	present := make(map[string]bool, len(modelWeights))
	out := make([]*types.ModelVotingPowers, 0, len(modelWeights)+len(scales))
	for _, mw := range modelWeights {
		if mw == nil || mw.ModelId == "" {
			continue
		}
		present[mw.ModelId] = true
		out = append(out, mw)
	}
	for _, scale := range scales {
		if scale == nil || scale.ModelId == "" || present[scale.ModelId] {
			continue
		}
		out = append(out, &types.ModelVotingPowers{ModelId: scale.ModelId})
	}
	slices.SortFunc(out, func(a, b *types.ModelVotingPowers) int {
		return cmp.Compare(a.ModelId, b.ModelId)
	})
	return out
}
