package epoch

import (
	"context"
	"fmt"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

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
