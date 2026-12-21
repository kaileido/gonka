package inference

import (
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"slices"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/productscience/inference/x/inference/calculations"
	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/shopspring/decimal"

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

// onEndOfPoCValidationStage handles all epoch formation logic at the end of PoC validation.
// This stage is responsible for:
// - Account settling from the previous epoch
// - Computing new weights based on PoC results
// - Setting models for participants (MLNode allocation)
// - Registering top miners
// - Setting active participants for the upcoming epoch
// - Adding epoch members to the upcoming epoch group
// This stage executes at IsEndOfPoCValidationStage(blockHeight) and must complete
// before validator switching occurs in onSetNewValidatorsStage.
func (am Module) onEndOfPoCValidationStage(ctx context.Context, blockHeight int64, blockTime int64) error {
	effectiveEpoch, found := am.keeper.GetEffectiveEpoch(ctx)
	if !found {
		am.LogError("onEndOfPoCValidationStage: Unable to get effective epoch", types.EpochGroup, "blockHeight", blockHeight)
		return nil
	}

	previousEpoch, found := am.keeper.GetPreviousEpoch(ctx)
	previousEpochIndex := uint64(0)
	if found {
		previousEpochIndex = previousEpoch.Index
	}

	if err := am.decideLastChallengeSegments(ctx, *effectiveEpoch); err != nil {
		am.LogError("onEndOfPoCValidationStage: Unable to decide last PoC challenges", types.PoC, "error", err.Error())
	}

	// Settle before collateral AdvanceEpoch so slashing can reach maturing unbonding entries.
	failedMissRate, err := am.keeper.SettleAccounts(ctx, effectiveEpoch.Index, previousEpochIndex)
	if err != nil {
		failedMissRate = nil
		am.LogError("onEndOfPoCValidationStage: Unable to settle accounts", types.Settle, "error", err.Error())
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
			"epoch_error",
			sdk.NewAttribute("stage", "settle_accounts"),
			sdk.NewAttribute("epoch", fmt.Sprintf("%d", effectiveEpoch.Index)),
			sdk.NewAttribute("error_category", "settlement"),
		))
	}

	// Signal to the collateral module that the epoch has advanced.
	// This will trigger its internal unbonding queue processing.
	if am.keeper.GetCollateralKeeper() != nil {
		am.LogInfo("onEndOfPoCValidationStage: Advancing collateral epoch", types.Tokenomics, "effectiveEpoch.Index", effectiveEpoch.Index)
		if err := am.keeper.GetCollateralKeeper().AdvanceEpoch(ctx, effectiveEpoch.Index); err != nil {
			am.LogError("onEndOfPoCValidationStage: Unable to advance collateral epoch", types.Tokenomics, "error", err.Error())
			sdkCtx := sdk.UnwrapSDKContext(ctx)
			sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
				"epoch_error",
				sdk.NewAttribute("stage", "advance_collateral_epoch"),
				sdk.NewAttribute("epoch", fmt.Sprintf("%d", effectiveEpoch.Index)),
				sdk.NewAttribute("error_category", "cross_module"),
			))
		}
	} else {
		am.LogError("collateral keeper is null", types.Tokenomics)
	}

	// Signal to the streamvesting module that the epoch has advanced.
	// This will trigger vested token unlocking for the completed epoch.
	if am.keeper.GetStreamVestingKeeper() != nil {
		if err := am.keeper.GetStreamVestingKeeper().AdvanceEpoch(ctx, effectiveEpoch.Index); err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to advance streamvesting epoch", types.Tokenomics, "error", err.Error())
		}
	}

	upcomingEpoch, found := am.keeper.GetUpcomingEpoch(ctx)
	if !found || upcomingEpoch == nil {
		am.LogError("onEndOfPoCValidationStage: Unable to get upcoming epoch group", types.EpochGroup)
		return nil
	}

	// Seating + post-seating invariant: participants left without seated weight
	// are removed, and an all-empty result falls back to the current epoch's
	// validators (or, last-ditch, keeps that carry even if hardware would
	// filter it). See seatAndGuardParticipants in epoch_fallback.go.
	computed := am.computeNewWeights(ctx, *upcomingEpoch)
	activeParticipants, usedFallback := am.seatAndGuardParticipants(
		ctx,
		*upcomingEpoch,
		computed.participants,
		computed.freshNodeIDs,
	)
	if len(activeParticipants) == 0 {
		return fmt.Errorf("no eligible participants for upcoming epoch %d", upcomingEpoch.Index)
	}

	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("onEndOfPoCValidationStage: Unable to get params", types.PoC, "error", err)
		return nil
	}

	previous, err := am.getPreviousConfirmedWeights(ctx)
	if err != nil {
		return fmt.Errorf("load previous confirmed weights: %w", err)
	}

	pipelinePrevious := previous
	if !usedFallback {
		pipelinePrevious = zeroFailedMissRateWeights(previous, failedMissRate)
	}
	measurementHeight := upcomingEpoch.PocStartBlockHeight
	if usedFallback {
		measurementHeight, err = am.carryFallbackPocConfig(ctx, *upcomingEpoch)
		if err != nil {
			return err
		}
	}
	pipeline, err := am.runWeightPipeline(ctx, activeParticipants, params, *upcomingEpoch, measurementHeight, pipelinePrevious)
	if err != nil {
		return fmt.Errorf("run weight pipeline: %w", err)
	}
	fallbackReason := ""
	if usedFallback {
		fallbackReason = "no_fresh_poc_node"
	}

	if !hasPositiveWeight(pipeline.participants) {
		if usedFallback {
			return fmt.Errorf("epoch %d fallback participants have no positive final weight", upcomingEpoch.Index)
		}

		activeParticipants, _ = am.seatAndGuardParticipants(ctx, *upcomingEpoch, nil, nil)
		if len(activeParticipants) == 0 {
			return fmt.Errorf("no eligible fallback participants for upcoming epoch %d", upcomingEpoch.Index)
		}
		pipelinePrevious = previous
		measurementHeight, err = am.carryFallbackPocConfig(ctx, *upcomingEpoch)
		if err != nil {
			return err
		}
		pipeline, err = am.runWeightPipeline(ctx, activeParticipants, params, *upcomingEpoch, measurementHeight, pipelinePrevious)
		if err != nil {
			return fmt.Errorf("run fallback weight pipeline: %w", err)
		}
		if !hasPositiveWeight(pipeline.participants) {
			return fmt.Errorf("epoch %d fallback participants have no positive final weight", upcomingEpoch.Index)
		}
		fallbackReason = "zero_final_weight"
	}

	activeParticipants = pipeline.participants
	participationState := pipeline.participationState

	// Compute each participant's CapWeight from the (now fully-adjusted) real
	// Weight: the trust weight used for governance voting, BLS signing and cPoC
	// validation voting power. It is capped at the confirmed weight they held in
	// the previous epoch (0 for participants absent last epoch), forcing a
	// participant to prove a weight increase over a full epoch before it counts
	// toward consensus. Weight itself stays the real weight used for rewards and
	// cPoC confirmation. Must run before computeAndSetVotingPowers so voting
	// powers are derived from the capped weight.
	activeParticipants = am.applyPreviousConfirmedWeightCap(ctx, activeParticipants, pipelinePrevious)
	am.applyZeroTrustFallback(ctx, upcomingEpoch.Index, activeParticipants)
	am.applyTrustPowerCapping(ctx, activeParticipants)

	// Write per-model voting powers to ActiveParticipant for visibility.
	// Pass the governance-controlled per-model concentration cap, which
	// defaults to zero (disabled) until governance sets a concrete value.
	am.computeAndSetVotingPowers(
		activeParticipants,
		participationState.calculator,
		participationState.eligibleModels,
		participationState.participationByModel,
		am.delegationVotingPowerCapParams(params),
	)
	confirmationWeightScales := buildConfirmationWeightScales(
		participationState.eligibleModels,
		activeParticipants,
		participationState.coefficients,
	)

	emitWeightPipelineLogs(am, upcomingEpoch.Index, pipeline.groupSummaries,
		participationState.eligibleModels, activeParticipants,
		participationState.participationByModel,
		pipeline.consensusWeights, pipeline.beforeCollateral, pipeline.penaltyAccumulator)

	am.LogInfo("onEndOfPoCValidationStage: computed new weights", types.Stages,
		"upcomingEpoch.Index", upcomingEpoch.Index,
		"PocStartBlockHeight", upcomingEpoch.PocStartBlockHeight,
		"len(activeParticipants)", len(activeParticipants))

	err = am.keeper.SetActiveParticipants(ctx, types.ActiveParticipants{
		Participants:        activeParticipants,
		EpochGroupId:        upcomingEpoch.Index,
		EpochId:             upcomingEpoch.Index,
		PocStartBlockHeight: measurementHeight,
		// TODO [PRTODO]: not sure EffectiveBlockHeight is set by now
		EffectiveBlockHeight: blockHeight + 2, // FIXME: verify it's +2, I'm not sure
		CreatedAtBlockHeight: blockHeight,
		CapWeightApplied:     true,
	})
	if err != nil {
		am.LogError("onEndOfPoCValidationStage: Unable to set active participants", types.EpochGroup, "error", err.Error())
		return nil
	}
	// Fail closed: a seed error fails the block. The neighbouring
	// SetActiveParticipants error is logged and swallowed; this ledger is
	// consensus-relevant, so EndBlock must not continue with a split log.
	if _, err := am.keeper.SeedNewWarmKeys(ctx, effectiveEpoch.Index); err != nil {
		return fmt.Errorf("seed warm keys for epoch %d: %w", upcomingEpoch.Index, err)
	}
	if upcomingEpoch.Index > 3 {
		outOfDateActiveParticipants := collections.NewPrefixedPairRange[uint64, sdk.AccAddress](upcomingEpoch.Index - 2)
		err = am.keeper.ActiveParticipantsSet.Clear(ctx, outOfDateActiveParticipants)
		if err != nil {
			am.LogWarn("onEndOfPoCValidationStage: Unable to clear old active participants cache", types.EpochGroup, "epochIndex", upcomingEpoch.Index-2, "error", err.Error())
		}
	}

	upcomingEg, err := am.keeper.GetEpochGroupForEpoch(ctx, *upcomingEpoch)
	if err != nil {
		am.LogError("onEndOfPoCValidationStage: Unable to get epoch group for upcoming epoch", types.EpochGroup,
			"upcomingEpoch.Index", upcomingEpoch.Index, "upcomingEpoch.PocStartBlockHeight", upcomingEpoch.PocStartBlockHeight, "error", err.Error())
		return nil
	}

	upcomingEg.GroupData.ConfirmationWeightScales = confirmationWeightScales
	if err := am.keeper.SetDelegationRewardTransferSnapshot(ctx, types.DelegationRewardTransferSnapshot{
		EpochIndex: upcomingEpoch.Index,
		Transfers:  pipeline.rewardTransfers,
		Penalties:  pipeline.penalties,
	}); err != nil {
		am.LogError("onEndOfPoCValidationStage: failed to store delegation reward transfer snapshot", types.PoC, "error", err)
		return nil
	}
	am.keeper.SetEpochGroupData(ctx, *upcomingEg.GroupData)

	am.addEpochMembers(ctx, upcomingEg, activeParticipants)

	// Call BLS module to initiate key generation for the new epoch
	am.InitiateBLSKeyGeneration(ctx, upcomingEpoch.Index, activeParticipants)

	if fallbackReason != "" {
		sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
			"empty_epoch_fallback_applied",
			sdk.NewAttribute("epoch", fmt.Sprintf("%d", upcomingEpoch.Index)),
			sdk.NewAttribute("participants", fmt.Sprintf("%d", len(activeParticipants))),
			sdk.NewAttribute("reason", fallbackReason),
		))
	}
	if pipeline.collateralErr != nil {
		am.LogError("onEndOfPoCValidationStage: failed to adjust weights by collateral", types.Tokenomics, "error", pipeline.collateralErr)
		sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
			"epoch_error",
			sdk.NewAttribute("stage", "adjust_weights_by_collateral"),
			sdk.NewAttribute("error_category", "cross_module"),
		))
	}

	// Cleanup: delete consumed PoCRefusal and PoCDirectIntent entries
	if err := am.keeper.DeleteAllPoCRefusals(ctx); err != nil {
		am.LogWarn("onEndOfPoCValidationStage: failed to clear PoC refusals", types.PoC, "error", err)
	}
	if err := am.keeper.DeleteAllPoCDirectIntents(ctx); err != nil {
		am.LogWarn("onEndOfPoCValidationStage: failed to clear PoC direct intents", types.PoC, "error", err)
	}
	return nil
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

func (am Module) addEpochMembers(ctx context.Context, upcomingEg *epochgroup.EpochGroup, activeParticipants []*types.ActiveParticipant) {
	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("addEpochMembers: Unable to get params", types.EpochGroup, "error", err.Error())
		return
	}
	validationParams := params.ValidationParams
	scales := upcomingEg.GroupData.ConfirmationWeightScales
	coefficients := types.ConfirmationWeightCoefficients(scales)

	for _, p := range activeParticipants {
		reputation, err := am.calculateParticipantReputation(ctx, p, validationParams)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to calculate participant reputation", types.EpochGroup, "error", err.Error())
			reputation = 0
		}
		if p.Seed == nil {
			am.LogError("onSetNewValidatorsStage: addEpochMembers. ILLEGAL STATE. Participant seed is nil. Skipping this participant", types.EpochGroup,
				"participantIndex", p.Index)
			continue
		}

		// Confirmation events can only lower ConfirmationWeight via min-take, never raise it.
		initialConfirmationWeight := types.ConfirmationWeightOfParticipantWithCoefficients(p, coefficients)
		member := epochgroup.NewEpochMemberFromActiveParticipant(p, reputation, initialConfirmationWeight)
		err = upcomingEg.AddMember(ctx, member)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to add member", types.EpochGroup, "error", err.Error())
			continue
		}
	}
}

func (am Module) computePrice(ctx context.Context, upcomingEpoch types.Epoch, upcomingEg *epochgroup.EpochGroup) (uint64, error) {
	var defaultPrice int64
	if upcomingEpoch.Index > 1 {
		currentEg, err := am.keeper.GetCurrentEpochGroup(ctx)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to get current epoch group", types.EpochGroup, "error", err.Error())
			return 0, err
		}
		defaultPrice = currentEg.GroupData.UnitOfComputePrice
	} else {
		params, err := am.keeper.GetParams(ctx)
		if err != nil {
			am.LogError("computePrice: Unable to get params", types.Pricing, "error", err.Error())
			return 0, err
		}
		defaultPrice = params.EpochParams.DefaultUnitOfComputePrice
	}

	proposals, err := am.keeper.AllUnitOfComputePriceProposals(ctx)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: Unable to get all unit of compute price proposals", types.Pricing, "error", err.Error())
		return 0, err
	}

	am.LogInfo("onSetNewValidatorsStage: unitOfCompute: retrieved proposals", types.Pricing, "len(proposals)", len(proposals))

	medianProposal, err := upcomingEg.ComputeUnitOfComputePrice(ctx, proposals, uint64(defaultPrice))
	am.LogInfo("onSetNewValidatorsStage: unitOfCompute: ", types.Pricing, "medianProposal", medianProposal)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: unitOfCompute: onSetNewValidatorsStage: Unable to compute unit of compute price", types.Pricing, "error", err.Error())
		return 0, err
	}

	return medianProposal, nil
}

func (am Module) calculateParticipantReputation(ctx context.Context, p *types.ActiveParticipant, params *types.ValidationParams) (int64, error) {
	summaries := am.keeper.GetEpochPerformanceSummariesByParticipant(ctx, p.Index)

	reputationContext := calculations.ReputationContext{
		EpochCount:           int64(len(summaries)),
		EpochMissPercentages: make([]decimal.Decimal, len(summaries)),
		ValidationParams:     params,
	}

	for i, summary := range summaries {
		inferenceCount := decimal.NewFromInt(int64(summary.InferenceCount))
		if inferenceCount.IsZero() {
			reputationContext.EpochMissPercentages[i] = decimal.Zero
			continue
		}

		missed := decimal.NewFromInt(int64(summary.MissedRequests))
		reputationMetric := missed.Div(inferenceCount)
		reputationContext.EpochMissPercentages[i] = reputationMetric
	}

	reputation := calculations.CalculateReputation(&reputationContext)
	am.LogInfo("ReputationCalculated", types.EpochGroup, "participantIndex", p.Index, "reputation", reputation)

	return reputation, nil
}

func (am Module) moveUpcomingToEffectiveGroup(ctx context.Context, blockHeight int64, unitOfComputePrice uint64) {
	newEpochIndex, found := am.keeper.GetUpcomingEpochIndex(ctx)
	if !found {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get upcoming epoch group id", types.EpochGroup, "blockHeight", blockHeight)
		return
	}

	previousEpochIndex, found := am.keeper.GetEffectiveEpochIndex(ctx)
	if !found {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get upcoming epoch group id", types.EpochGroup, "blockHeight", blockHeight)
		return
	}

	am.LogInfo("NewEpochGroup", types.EpochGroup, "blockHeight", blockHeight, "newEpochIndex", newEpochIndex)
	newGroupData, found := am.keeper.GetEpochGroupData(ctx, newEpochIndex, "")
	if !found {
		am.LogWarn("NewEpochGroupDataNotFound", types.EpochGroup, "blockHeight", blockHeight, "newEpochIndex", newEpochIndex)
		return
	}
	previousGroupData, found := am.keeper.GetEpochGroupData(ctx, previousEpochIndex, "")
	if !found {
		am.LogWarn("PreviousEpochGroupDataNotFound", types.EpochGroup, "blockHeight", blockHeight, "previousEpochIndex", previousEpochIndex)
		return
	}
	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get params", types.EpochGroup, "blockHeight", blockHeight, "error", err.Error())
		return
	}
	newGroupData.EffectiveBlockHeight = blockHeight
	newGroupData.UnitOfComputePrice = int64(unitOfComputePrice)
	newGroupData.PreviousEpochRequests = previousGroupData.NumberOfRequests
	newGroupData.ValidationParams = params.ValidationParams

	previousGroupData.LastBlockHeight = blockHeight - 1

	am.keeper.SetEpochGroupData(ctx, newGroupData)
	am.keeper.SetEpochGroupData(ctx, previousGroupData)

	// Set all current ActiveParticipants as ParticipantStatus_ACTIVE
	activeParticipants, found := am.keeper.GetActiveParticipants(ctx, newEpochIndex)
	if !found {
		am.LogError("Unable to get active participants", types.EpochGroup, "epochIndex", newEpochIndex)
		return
	}
	ids := make([]string, len(activeParticipants.Participants))
	for i, participant := range activeParticipants.Participants {
		ids[i] = participant.Index
	}
	participants := am.keeper.GetParticipants(ctx, ids)

	am.LogInfo("Setting participants to active", types.EpochGroup, "len(participants)", len(participants))
	for _, participant := range participants {
		participant.Status = types.ParticipantStatus_ACTIVE
		participant.ConsecutiveInvalidInferences = 0
		err := am.keeper.SetParticipant(ctx, participant)
		if err != nil {
			am.LogError("Unable to set participant to active", types.EpochGroup, "participantIndex", participant.Index, "error", err.Error())
			continue
		}
	}

	// At this point, clear all active invalidations in case of any hanging invalidations
	err = am.keeper.ActiveInvalidations.Clear(ctx, nil)
	if err != nil {
		am.LogError("Unable to clear active invalidations", types.EpochGroup, "error", err.Error())
	}
}

// applyEpochPowerCapping applies universal power capping to activeParticipants after ComputeNewWeights
// This system is applied universally regardless of network maturity
func (am Module) applyEpochPowerCapping(ctx context.Context, activeParticipants []*types.ActiveParticipant) []*types.ActiveParticipant {
	// Apply universal power capping
	result := ApplyPowerCapping(ctx, am.keeper, activeParticipants)

	// Log capping application results
	originalTotal := int64(0)
	for _, participant := range activeParticipants {
		originalTotal += participant.Weight
	}

	if result.WasCapped {
		am.LogInfo("Universal power capping applied to epoch powers", types.PoC,
			"originalTotalPower", originalTotal,
			"cappedTotalPower", result.TotalPower,
			"participantCount", len(activeParticipants))
	} else {
		am.LogInfo("Universal power capping evaluated but not applied to epoch powers", types.PoC,
			"totalPower", originalTotal,
			"participantCount", len(activeParticipants),
			"reason", "no participant exceeded 30% limit")
	}

	return result.CappedParticipants
}

// hasPositiveComputePower reports whether at least one compute result carries
// positive power. SetComputeValidators filters non-positive entries and deletes
// validators missing from the results, so applying a set without any positive
// power would remove every validator.
func hasPositiveComputePower(computeResults []stakingkeeper.ComputeResult) bool {
	for _, cr := range computeResults {
		if cr.Power > 0 {
			return true
		}
	}
	return false
}

func positiveComputeResults(computeResults []stakingkeeper.ComputeResult) []stakingkeeper.ComputeResult {
	positive := make([]stakingkeeper.ComputeResult, 0, len(computeResults))
	for _, result := range computeResults {
		if result.Power > 0 {
			positive = append(positive, result)
		}
	}
	return positive
}

// applyEarlyNetworkProtection applies genesis guardian enhancement to compute results before validator set updates
// This system only applies when network is immature (below maturity threshold)
func (am Module) applyEarlyNetworkProtection(ctx context.Context, computeResults []stakingkeeper.ComputeResult) []stakingkeeper.ComputeResult {
	// Apply genesis guardian enhancement (only when network immature)
	result := ApplyGenesisGuardianEnhancement(ctx, am.keeper, computeResults)

	// Log enhancement application results
	originalTotal := int64(0)
	for _, cr := range computeResults {
		originalTotal += cr.Power
	}

	if result.WasEnhanced {
		genesisGuardianAddresses := am.keeper.GetGenesisGuardianAddresses(ctx)

		// Count enhanced guardians and calculate their individual powers
		enhancedGuardians := []string{}
		guardianPowers := []int64{}
		guardianAddressMap := make(map[string]bool)
		for _, address := range genesisGuardianAddresses {
			guardianAddressMap[address] = true
		}

		for _, cr := range result.ComputeResults {
			if guardianAddressMap[cr.OperatorAddress] {
				enhancedGuardians = append(enhancedGuardians, cr.OperatorAddress)
				guardianPowers = append(guardianPowers, cr.Power)
			}
		}

		am.LogInfo("Genesis guardian enhancement applied to staking powers", types.EpochGroup,
			"originalTotalPower", originalTotal,
			"enhancedTotalPower", result.TotalPower,
			"participantCount", len(computeResults),
			"guardianCount", len(enhancedGuardians),
			"enhancedGuardians", enhancedGuardians,
			"guardianPowers", guardianPowers)
	} else {
		genesisGuardianAddresses := am.keeper.GetGenesisGuardianAddresses(ctx)
		am.LogInfo("Genesis guardian enhancement evaluated but not applied to staking powers", types.EpochGroup,
			"totalPower", originalTotal,
			"participantCount", len(computeResults),
			"configuredGuardianCount", len(genesisGuardianAddresses),
			"reason", "network mature, insufficient participants, or no genesis guardians found")
	}

	return result.ComputeResults
}
