package inference

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/x/inference/types"
)

func (am Module) expireInferences(
	ctx context.Context,
	timeouts []types.InferenceTimeout,
	blockHeight int64,
	currentEpoch *types.Epoch,
	params *types.Params,
) error {
	if len(timeouts) == 0 {
		return nil
	}

	// Create expiry context once for efficiency (reuse already-loaded params and epoch data)
	expiryCtx, err := am.NewInferenceExpiryContextWithEpoch(ctx, blockHeight, currentEpoch, params)
	if err != nil {
		am.LogError("Failed to create inference expiry context", types.Inferences, "error", err)
		return err
	}

	// Pre-build maintenance address set once to avoid repeated O(log N) lookups
	// per expired inference in handleExpiredInferenceWithContext.
	maintenanceAddrs := am.keeper.CollectActiveMaintenanceAddresses(ctx)

	for _, i := range timeouts {
		inference, found := am.keeper.GetInference(ctx, i.InferenceId)
		if !found {
			continue
		}
		if inference.Status == types.InferenceStatus_STARTED {
			am.handleExpiredInferenceWithContext(ctx, inference, expiryCtx, maintenanceAddrs)
		}
	}
	return nil
}

// expireInferenceAndIssueRefund marks an inference as expired and issues a refund.
// Returns the updated inference.
func (am Module) expireInferenceAndIssueRefund(ctx context.Context, inference types.Inference) types.Inference {
	inference.Status = types.InferenceStatus_EXPIRED
	inference.ActualCost = 0

	err := am.keeper.IssueRefund(ctx, inference.EscrowAmount, inference.RequestedBy, "expired_inference:"+inference.InferenceId)
	if err != nil {
		am.LogError("Error issuing refund", types.Inferences, "error", err, "inferenceId", inference.InferenceId)
	}

	err = am.keeper.SetInference(ctx, inference)
	if err != nil {
		am.LogError("Error updating inference", types.Inferences, "error", err, "inferenceId", inference.InferenceId)
	}

	return inference
}

func (am Module) handleExpiredInferenceWithContext(ctx context.Context, inference types.Inference, expiryCtx *InferenceExpiryContext, maintenanceAddrs map[string]struct{}) {
	executor, found := am.keeper.GetParticipant(ctx, inference.AssignedTo)
	if !found {
		am.LogWarn("Unable to find participant for expired inference", types.Inferences, "inferenceId", inference.InferenceId, "executedBy", inference.ExecutedBy)
		return
	}

	// Determine which epoch to check based on timing
	// This may lazy-load previous epoch data if the inference started before current epoch
	epochToCheck := expiryCtx.GetEpochForInference(ctx, am.keeper, inference)
	if epochToCheck == nil {
		am.LogWarn("No epoch available for expired inference check", types.Inferences, "inferenceId", inference.InferenceId)
		am.expireInferenceAndIssueRefund(ctx, inference)
		return
	}

	// Get the cached active participants for the appropriate epoch
	var activeParticipants *types.ActiveParticipants
	if expiryCtx.CurrentEpoch != nil && epochToCheck.Index == expiryCtx.CurrentEpoch.Index {
		activeParticipants = expiryCtx.CurrentActiveParticipants
	} else if expiryCtx.PreviousEpoch != nil && epochToCheck.Index == expiryCtx.PreviousEpoch.Index {
		activeParticipants = expiryCtx.PreviousActiveParticipants
	}

	if activeParticipants == nil {
		am.LogWarn("No active participants available for expired inference check", types.Inferences,
			"inferenceId", inference.InferenceId, "epochIndex", epochToCheck.Index)
		am.expireInferenceAndIssueRefund(ctx, inference)
		return
	}

	// Determine whether to check preserve nodes or regular mlnodes
	checkPreserveNode := expiryCtx.ShouldCheckPreserveNode(inference)

	// Check if executor has the required node for the model (using cached active participants)
	hasNode := am.HasNodeForModel(ctx, inference.AssignedTo, inference.Model, checkPreserveNode, activeParticipants)

	if !hasNode {
		nodeType := "mlnode"
		if checkPreserveNode {
			nodeType = "preserve node"
		}
		am.LogWarn("Executor doesn't have required node for expired inference, skipping penalty",
			types.Inferences,
			"inferenceId", inference.InferenceId,
			"executor", inference.AssignedTo,
			"model", inference.Model,
			"nodeType", nodeType,
			"epochIndex", epochToCheck.Index,
			"inPoCRange", expiryCtx.IsBlockInPoCRange(inference.StartBlockHeight) || expiryCtx.IsBlockInPoCRange(expiryCtx.CurrentBlockHeight))

		// Still issue refund and mark as expired, but don't penalize executor
		am.expireInferenceAndIssueRefund(ctx, inference)
		return
	}

	// Executor has the required node — check maintenance exemption before penalizing.
	// During active maintenance, expiry penalties are waived (the participant is
	// expected to be offline and should not accumulate MissedRequests).
	if _, inMaint := maintenanceAddrs[inference.AssignedTo]; inMaint {
		am.LogInfo("Inference expired during active maintenance, waiving penalty",
			types.Inferences,
			"inferenceId", inference.InferenceId,
			"executor", inference.AssignedTo,
			"model", inference.Model,
			"epochIndex", epochToCheck.Index)

		sdkCtx := sdk.UnwrapSDKContext(ctx)
		sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
			"maintenance_penalty_waived",
			sdk.NewAttribute("inference_id", inference.InferenceId),
			sdk.NewAttribute("executor", inference.AssignedTo),
			sdk.NewAttribute("reason", "expiry_during_active_maintenance"),
		))

		am.expireInferenceAndIssueRefund(ctx, inference)
		return
	}

	// Executor has the required node, proceed with normal expiry handling (with penalty)
	am.LogInfo("Inference expired, not finished. Issuing refund and penalizing executor",
		types.Inferences,
		"inferenceId", inference.InferenceId,
		"executor", inference.AssignedTo,
		"model", inference.Model,
		"epochIndex", epochToCheck.Index)

	inference = am.expireInferenceAndIssueRefund(ctx, inference)

	if am.keeper.IsUnderChallenge(ctx, inference.AssignedTo) {
		return
	}

	executor.CurrentEpochStats.MissedRequests++
	err := am.keeper.SetParticipant(ctx, executor)
	if err != nil {
		am.LogError("Error updating participant for expired inference", types.Participants, "error", err)
	}
}
