package inference

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/testenv"
	coefficient "github.com/productscience/inference/x/inference/coefficients"

	"github.com/productscience/inference/x/inference/types"
)

// EndBlock contains the logic that is automatically triggered at the end of each block.
//
// Error handling philosophy:
//   - UNRECOVERABLE (return err, halts chain): Missing params (line 357), failed epoch
//     state writes -- SetEffectiveEpochIndex (line 443), SetEpoch (line 452),
//     CreateEpochGroup (line 459), CreateGroup (line 464). These mean the chain cannot
//     advance to the next epoch and would be in an inconsistent state if we continued.
//   - RECOVERABLE (log + continue): Inference expiry failures, pruning errors, upgrade
//     tracking errors, compute result errors, confirmation PoC failures, PoC challenge
//     decision and payout. These affect individual operations but the chain can safely
//     continue without them.
//   - CROSS-MODULE (log + continue): Collateral AdvanceEpoch, StreamVesting AdvanceEpoch,
//     BLS key generation. Failures here should not block the inference module's epoch
//     transition.
//
// Sub-functions (onEndOfPoCValidationStage, onSetNewValidatorsStage) handle most
// errors internally with log+return patterns. A previous-epoch trust-cap
// membership-read failure is epoch-formation-critical and is propagated to EndBlock.
func (am Module) EndBlock(ctx context.Context) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	blockHeight := sdkCtx.BlockHeight()
	blockTime := sdkCtx.BlockTime().Unix()

	// Handle confirmation PoC trigger decisions and phase transitions
	err := am.handleConfirmationPoC(ctx, blockHeight)
	if err != nil {
		am.LogError("Failed to handle confirmation PoC", types.PoC, "error", err)
		// Don't return error - allow block processing to continue
	}
	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("Unable to get parameters", types.Settle, "error", err.Error())
		// UNRECOVERABLE: Missing params means chain state is corrupt or uninitialized.
		// Cannot proceed with epoch processing without params.
		return err
	}
	epochParams := params.EpochParams
	currentEpoch, found := am.keeper.GetEffectiveEpoch(ctx)
	if !found || currentEpoch == nil {
		am.LogError("Unable to get effective epoch", types.EpochGroup, "blockHeight", blockHeight)
		return nil
	}
	epochContext, err := types.NewEpochContextFromEffectiveEpoch(*currentEpoch, *epochParams, blockHeight)
	if err != nil {
		am.LogError("Unable to create epoch context", types.EpochGroup, "error", err.Error())
		return nil
	}

	currentEpochGroup, err := am.keeper.GetEpochGroupForEpoch(ctx, *currentEpoch)
	if err != nil {
		am.LogError("Unable to get current epoch group", types.EpochGroup, "error", err.Error())
		return nil
	}

	am.processFinishedInferencesInBlock(ctx, blockHeight, currentEpoch, currentEpochGroup, &params)

	timeouts := am.keeper.GetAllInferenceTimeoutForHeight(ctx, uint64(blockHeight))
	err = am.expireInferences(ctx, timeouts, blockHeight, currentEpoch, &params)
	if err != nil {
		am.LogError("Error expiring inferences", types.Inferences)
	}
	for _, t := range timeouts {
		am.keeper.RemoveInferenceTimeout(ctx, t.ExpirationHeight, t.InferenceId)
	}

	am.keeper.RecheckPendingBridgeTransactions(sdkCtx)

	err = am.keeper.Prune(ctx, int64(currentEpoch.Index))
	if err != nil {
		am.LogError("Error during pruning", types.Pruning, "error", err.Error())
	}

	am.keeper.ProcessPartialUpgrades(ctx, blockHeight)

	// Stage execution order for epoch transitions:
	// 1. IsEndOfPoCValidationStage: Complete all epoch formation (onEndOfPoCValidationStage)
	// 2. IsSetNewValidatorsStage: Switch validators and activate epoch (onSetNewValidatorsStage)
	// This separation ensures clean boundaries between epoch preparation and validator switching
	// and allow time for api nodes to load models on ml nodes.
	//
	// NOTE: Validator activation is intentionally delayed by two blocks: the new validator
	// set becomes active at H+2, not H+1. This provides a buffer for nodes to
	// prepare before the validator set rotates.

	if epochContext.IsEndOfPoCValidationStage(blockHeight) {
		am.LogInfo("StartStage:onEndOfPoCValidationStage", types.Stages, "blockHeight", blockHeight)
		if err := am.onEndOfPoCValidationStage(ctx, blockHeight, blockTime); err != nil {
			return err
		}
	}

	if epochContext.IsSetNewValidatorsStage(blockHeight) {
		am.LogInfo("StartStage:onSetNewValidatorsStage", types.Stages, "blockHeight", blockHeight)
		am.onSetNewValidatorsStage(ctx, blockHeight, blockTime)
		// UNRECOVERABLE: Failed to set effective epoch index means the chain would
		// continue on the old epoch indefinitely, processing stale data.
		if err := am.keeper.SetEffectiveEpochIndex(ctx, getNextEpochIndex(*currentEpoch)); err != nil {
			return err
		}
		am.keeper.PayAndDeleteOldChallenges(ctx, getNextEpochIndex(*currentEpoch))
		am.LogInfo("Epoch index flipped; new validator set activates at H+2",
			types.Stages,
			"blockHeight", blockHeight,
			"expectedActivation", blockHeight+2,
		)
	}

	if epochContext.IsStartOfPocStage(blockHeight) {
		upcomingEpoch := createNewEpoch(*currentEpoch, blockHeight)
		// UNRECOVERABLE: SetEpoch failure means the upcoming epoch cannot be persisted.
		// Without a valid epoch record, all subsequent epoch processing would be invalid.
		err = am.keeper.SetEpoch(ctx, upcomingEpoch)
		if err != nil {
			am.LogError("Unable to set upcoming epoch", types.EpochGroup, "error", err.Error())
			return err
		}
		recipe, freezeErr := am.keeper.FreezePocStageRecipe(ctx, upcomingEpoch.PocStartBlockHeight)
		if freezeErr != nil {
			am.LogError("Unable to freeze PoC stage recipe", types.PoC,
				"pocStartBlockHeight", upcomingEpoch.PocStartBlockHeight, "error", freezeErr.Error())
			return freezeErr
		}
		am.LogInfo("Froze PoC stage recipe", types.PoC,
			"pocStartBlockHeight", upcomingEpoch.PocStartBlockHeight,
			"scheme", recipe.Scheme.String(),
			"tracking", recipe.Tracking)

		am.LogInfo("StartStage:PocStart", types.Stages, "blockHeight", blockHeight)
		// UNRECOVERABLE: CreateEpochGroup failure means the DKG/BLS group for the new
		// epoch cannot be formed. Validators would have no group to sign under.
		newGroup, err := am.keeper.CreateEpochGroup(ctx, uint64(blockHeight), upcomingEpoch.Index)
		if err != nil {
			am.LogError("Unable to create epoch group", types.EpochGroup, "error", err.Error())
			return err
		}
		// UNRECOVERABLE: CreateGroup failure means the DKG group record cannot be
		// persisted. The epoch group exists but has no underlying signing group.
		err = newGroup.CreateGroup(ctx)
		if err != nil {
			am.LogError("Unable to create epoch group", types.EpochGroup, "error", err.Error())
			return err
		}
		err = am.initializeUpcomingEpochModelGroups(ctx, newGroup)
		if err != nil {
			am.LogError("Unable to initialize epoch sub-groups", types.EpochGroup, "error", err.Error())
			return err
		}
		frozenCoefficients, err := coefficient.Freeze(params.PocParams, recipe)
		if err != nil {
			am.LogError("Unable to freeze dynamic coefficient config", types.PoC, "error", err.Error())
			return err
		}
		newGroup.GroupData.DynamicCoefficientParams = frozenCoefficients.Params
		newGroup.GroupData.ConfirmationWeightScales = frozenCoefficients.Scales
		am.keeper.SetEpochGroupData(ctx, *newGroup.GroupData)

		modelAssigner := NewModelAssigner(am.keeper, am.keeper)
		changed, err := am.regularSchemeChanged(ctx, upcomingEpoch.Index, upcomingEpoch.PocStartBlockHeight)
		if err != nil {
			return err
		}
		preservedSnapshot := types.PreservedNodesSnapshot{EpisodeAnchorHeight: upcomingEpoch.PocStartBlockHeight}
		if !changed {
			preservedSnapshot, err = modelAssigner.SamplePreservedForEpisode(ctx, *currentEpoch, upcomingEpoch.PocStartBlockHeight)
		}
		if err != nil {
			// Downstream readers (broker filter, claim validation) soft-fail on a missing
			// preserved snapshot, so a transient sampler failure should not halt the chain.
			am.LogError("Unable to sample preserved nodes for regular PoC", types.PoC,
				"pocStartBlockHeight", upcomingEpoch.PocStartBlockHeight, "error", err.Error())
		} else if err := am.captureGenerationStartTimestamp(ctx, blockTime, upcomingEpoch.PocStartBlockHeight, preservedSnapshot); err != nil {
			am.LogError("Unable to store generation start snapshots for regular PoC", types.PoC,
				"pocStartBlockHeight", upcomingEpoch.PocStartBlockHeight,
				"error", err.Error())
		}
	}

	// Capture the pre-eligibility snapshot at start_poc - deploy_window.
	if params.DelegationParams != nil &&
		epochContext.IsDelegationSnapshotHeight(blockHeight, params.DelegationParams.DeployWindow) {
		am.captureBootstrapDelegationSnapshot(ctx, blockHeight)
	}

	// Capture validation snapshot at poc_validation_start for deterministic sampling
	if epochContext.IsStartOfPoCValidationStage(blockHeight) {
		upcomingEpoch, found := am.keeper.GetUpcomingEpoch(ctx)
		if found && upcomingEpoch != nil {
			am.captureDelegationSnapshot(ctx, blockHeight, upcomingEpoch.PocStartBlockHeight)
			am.captureValidationSnapshot(ctx, blockHeight, upcomingEpoch.PocStartBlockHeight, "regular PoC")
		} else {
			am.LogError("captureValidationSnapshot: Unable to get upcoming epoch", types.PoC)
		}
	}

	// Intentionally operates on the previous epoch's group here; the new group
	// triggers SetComputeValidators on the next block. See activation note above.
	if currentEpochGroup.IsChanged(ctx) {
		am.LogInfo("EpochGroupChanged", types.EpochGroup, "blockHeight", blockHeight)
		computeResult, err := currentEpochGroup.GetComputeResults(ctx)
		if err != nil {
			am.LogError("Unable to get compute results", types.EpochGroup, "error", err.Error())
			return nil
		}
		am.LogInfo("EpochGroupChanged", types.EpochGroup, "blockHeight", blockHeight, "validatorCount", len(computeResult))

		// Cap governance/validator power at each participant's previous-epoch
		// confirmed weight before applying temporary guardian enhancement.
		finalComputeResult := am.capComputeResultsToPreviousConfirmedWeight(ctx, currentEpochGroup, computeResult)
		finalComputeResult = am.applyEarlyNetworkProtection(ctx, finalComputeResult)
		finalComputeResult = positiveComputeResults(finalComputeResult)

		// Safety mechanism: never hand the staking module a validator set with
		// no positive power. SetComputeValidators deletes validators absent from
		// the compute results, so an empty (or all-zero) set would wipe every
		// validator and halt consensus. Keep the existing validators instead.
		if !hasPositiveComputePower(finalComputeResult) {
			am.LogError("EndBlock: refusing to apply validator update with no positive-power validators; keeping current validator set", types.EpochGroup,
				"blockHeight", blockHeight, "len(computeResult)", len(finalComputeResult))
			sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
				"epoch_error",
				sdk.NewAttribute("stage", "set_compute_validators"),
				sdk.NewAttribute("error_category", "empty_validator_set"),
			))
		} else {
			_, err = am.keeper.Staking.SetComputeValidators(ctx, finalComputeResult, testenv.IsTestNet())
			if err != nil {
				am.LogError("Unable to update epoch group", types.EpochGroup, "error", err.Error())
			}
		}
		currentEpochGroup.MarkUnchanged(ctx)
	}

	return nil
}
