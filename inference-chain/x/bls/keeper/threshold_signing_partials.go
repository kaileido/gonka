package keeper

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/x/bls/types"
)

// AddPartialSignature adds a partial signature to a threshold signing request and checks for completion
func (k Keeper) AddPartialSignature(ctx sdk.Context, requestID []byte, slotIndices []uint32, partialSignature []byte, submitter string) error {
	// Get current request
	request, err := k.GetSigningStatus(ctx, requestID)
	if err != nil {
		return err
	}

	// Validate request state
	if request.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES {
		return fmt.Errorf("request is not collecting signatures, current status: %s", request.Status.String())
	}

	// Check deadline
	if ctx.BlockHeight() > request.DeadlineBlockHeight {
		retried, retryErr := k.maybeAutoRetryThresholdSigningRequest(ctx, request, "request expired")
		if retryErr != nil {
			k.Logger().Error("Failed to auto-retry expired threshold signing request, falling back to EXPIRED",
				"request_id", fmt.Sprintf("%x", requestID), "error", retryErr)
		} else if retried {
			return nil
		}

		return k.finalizeFailedThresholdSigningRequest(
			ctx,
			request,
			types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED,
			"request expired",
		)
	}

	// Get current epoch BLS data for validation. Slot ownership, the slot
	// public keys, and the threshold are on the base record, so the dealer
	// parts, submissions, and complaints are not read.
	epochBLSData, err := k.GetEpochBLSDataBase(ctx, request.CurrentEpochId)
	if err != nil {
		return fmt.Errorf("failed to get epoch %d BLS data: %w", request.CurrentEpochId, err)
	}

	// Reject duplicate slot indices
	seen := make(map[uint32]struct{})
	for _, slot := range slotIndices {
		if _, dup := seen[slot]; dup {
			return fmt.Errorf("duplicate slot index: %d", slot)
		}
		seen[slot] = struct{}{}
	}

	// Validate submitter owns the claimed slot indices
	if err := k.validateSlotOwnership(ctx, submitter, slotIndices, &epochBLSData); err != nil {
		return fmt.Errorf("slot ownership validation failed: %w", err)
	}

	// Verify partial signature cryptographically
	if err := k.verifyPartialSignature(partialSignature, request.MessageHash, slotIndices, &epochBLSData); err != nil {
		return fmt.Errorf("partial signature verification failed: %w", err)
	}

	// O(1) duplicate check via direct sub-key lookup, replacing the
	// prior O(N) scan through request.PartialSignatures.
	if k.HasThresholdPartialSignature(ctx, request.RequestId, submitter) {
		return fmt.Errorf("participant %s already submitted partial signature", submitter)
	}

	// Persist the new partial signature to its own sub-key. Write cost is
	// bounded by this submitter's own payload, independent of how many
	// other signers have already submitted — that is the whole point of
	// the split (see ThresholdPartialSigRequestPrefix doc for the
	// gas-scaling rationale).
	newPartial := types.PartialSignature{
		ParticipantAddress: submitter,
		SlotIndices:        slotIndices,
		Signature:          partialSignature,
	}
	if err := k.SetThresholdPartialSignature(ctx, request.RequestId, &newPartial); err != nil {
		return fmt.Errorf("failed to persist threshold partial signature: %w", err)
	}

	// Keep the in-memory view in sync so checkThresholdAndAggregate sees
	// the new entry without an extra ListThresholdPartialSignatures call.
	request.PartialSignatures = append(request.PartialSignatures, newPartial)

	// Persist the base request with PartialSignatures nil'd so
	// storeThresholdSigningRequest's sync loop doesn't redundantly
	// rewrite every existing signer's sub-key on each submission. The
	// entry we just added is already in its sub-key, and every other
	// entry is already in its own sub-key from earlier txs.
	inMemoryPartials := request.PartialSignatures
	request.PartialSignatures = nil
	if err := k.storeThresholdSigningRequest(ctx, request); err != nil {
		return err
	}
	request.PartialSignatures = inMemoryPartials

	// Check if threshold reached and aggregate
	if err := k.checkThresholdAndAggregate(ctx, request, &epochBLSData); err != nil {
		return fmt.Errorf("threshold check and aggregation failed: %w", err)
	}

	return nil
}

// validateSlotOwnership checks if the submitter owns the claimed slot indices
func (k Keeper) validateSlotOwnership(ctx sdk.Context, submitter string, slotIndices []uint32, epochBLSData *types.EpochBLSData) error {
	// Find submitter in epoch participants
	var participantStartSlot, participantEndSlot uint32
	found := false

	for _, participant := range epochBLSData.Participants {
		if participant.Address == submitter {
			participantStartSlot = participant.SlotStartIndex
			participantEndSlot = participant.SlotEndIndex
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("submitter %s not found in epoch %d participants", submitter, epochBLSData.EpochId)
	}

	// Verify all claimed slot indices are within submitter's range
	for _, claimedSlot := range slotIndices {
		if claimedSlot < participantStartSlot || claimedSlot > participantEndSlot {
			return fmt.Errorf("submitter %s does not own slot %d (valid range: %d-%d)",
				submitter, claimedSlot, participantStartSlot, participantEndSlot)
		}
	}

	return nil
}

// verifyPartialSignature verifies a partial signature against the message hash
func (k Keeper) verifyPartialSignature(partialSignature []byte, messageHash []byte, slotIndices []uint32, epochBLSData *types.EpochBLSData) error {
	// Basic guards; detailed signature payload validation is centralized in verifyBLSPartialSignature
	if len(messageHash) != 32 {
		return fmt.Errorf("invalid message hash length: expected 32 bytes, got %d", len(messageHash))
	}

	if len(slotIndices) == 0 {
		return fmt.Errorf("no slot indices provided")
	}

	// Verify BLS partial signature against participant's computed individual public key
	if !k.verifyBLSPartialSignatureBlst(partialSignature, messageHash, epochBLSData, slotIndices) {
		return fmt.Errorf("BLS signature verification failed")
	}

	return nil
}

// checkThresholdAndAggregate checks if enough partial signatures collected and aggregates them
func (k Keeper) checkThresholdAndAggregate(ctx sdk.Context, request *types.ThresholdSigningRequest, epochBLSData *types.EpochBLSData) error {
	// Calculate total slots covered by partial signatures
	totalSlotsCovered := uint32(0)
	for _, partialSig := range request.PartialSignatures {
		totalSlotsCovered += uint32(len(partialSig.SlotIndices))
	}

	// Use DKG threshold t+1, where t is configured via TSlotsDegreeOffset at epoch creation.
	threshold := epochBLSData.TSlotsDegree + 1

	if totalSlotsCovered < threshold {
		// Not enough signatures yet, keep collecting
		return nil
	}

	// Threshold reached - aggregate signatures
	finalSignature, err := k.aggregatePartialSignatures(request.PartialSignatures, epochBLSData)
	if err != nil {
		retried, retryErr := k.maybeAutoRetryThresholdSigningRequest(ctx, request, "signature aggregation failed")
		if retryErr != nil {
			k.Logger().Error("Failed to auto-retry failed threshold signing request, falling back to FAILED",
				"request_id", fmt.Sprintf("%x", request.RequestId), "error", retryErr)
		} else if retried {
			return nil
		}

		reason := fmt.Sprintf("signature aggregation failed: %v", err)
		return k.finalizeFailedThresholdSigningRequest(
			ctx,
			request,
			types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_FAILED,
			reason,
		)
	}

	// Success - update request with final signature
	request.Status = types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED
	request.FinalSignature = finalSignature

	// Remove from expiration index since it's no longer collecting signatures
	k.removeFromExpirationIndex(ctx, request.DeadlineBlockHeight, request.RequestId)

	request.PartialSignatures = nil // terminal-state write; sub-keys already persisted
	if err := k.storeThresholdSigningRequest(ctx, request); err != nil {
		return err
	}

	if err := k.runThresholdSigningCompletedPostProcess(ctx, request.RequestId, request.CurrentEpochId); err != nil {
		k.Logger().Error("Failed to run threshold signing completion hooks",
			"request_id", fmt.Sprintf("%x", request.RequestId), "error", err)
		k.enqueueCompletedPostProcessRetry(ctx, request.RequestId)
	}

	// Emit completion event
	if err := k.emitThresholdSigningCompleted(ctx, request.RequestId, request.CurrentEpochId,
		finalSignature, totalSlotsCovered); err != nil {
		return err
	}
	return nil
}

// aggregatePartialSignatures combines partial signatures into final signature
func (k Keeper) aggregatePartialSignatures(partialSigs []types.PartialSignature, epochBLSData *types.EpochBLSData) ([]byte, error) {
	if len(partialSigs) == 0 {
		return nil, fmt.Errorf("no partial signatures to aggregate")
	}

	// Use shared BLS aggregation function
	return k.aggregateBLSPartialSignaturesBlst(partialSigs)
}

// storeThresholdSigningRequest stores a threshold signing request.
//
// PartialSignatures are persisted out-of-band under per-submitter sub-keys
// (see SetThresholdPartialSignature and ThresholdPartialSigRequestPrefix).
// Any non-empty entries on the in-memory request are synced to sub-keys
// here; the base struct is persisted with PartialSignatures zeroed so
// writes stay constant-size as signers accumulate.
//
// The hot path (AddPartialSignature) bypasses this sync loop by nulling
// out PartialSignatures before calling storeThresholdSigningRequest — it
// wrote its own sub-key entry directly and every other signer's entry is
// already persisted from their earlier tx.
func (k Keeper) storeThresholdSigningRequest(ctx sdk.Context, request *types.ThresholdSigningRequest) error {
	// Sync any inline partial signatures to sub-keys. Callers that
	// pre-populate the slice (genesis import, retry reset with a
	// populated copy, tests) hit this path. Runtime hot-path callers
	// should null out PartialSignatures first.
	for i := range request.PartialSignatures {
		ps := request.PartialSignatures[i]
		if ps.ParticipantAddress == "" {
			continue
		}
		if err := k.SetThresholdPartialSignature(ctx, request.RequestId, &ps); err != nil {
			return fmt.Errorf("sync partial sig for submitter %s: %w", ps.ParticipantAddress, err)
		}
	}

	key := types.ThresholdSigningRequestKey(request.RequestId)
	kvStore := k.storeService.OpenKVStore(ctx)

	// Copy so we don't mutate the caller's request.
	baseCopy := *request
	baseCopy.PartialSignatures = nil

	requestBytes, err := k.cdc.Marshal(&baseCopy)
	if err != nil {
		return fmt.Errorf("failed to marshal threshold signing request: %w", err)
	}
	return kvStore.Set(key, requestBytes)
}

// thresholdPartialSigStore returns a prefix.Store scoped to all partial
// signatures collected for a single threshold signing request. Sub-keys
// within the returned store are the submitter address bytes produced by
// types.ThresholdPartialSigSubKey.
func (k Keeper) thresholdPartialSigStore(ctx sdk.Context, requestID []byte) prefix.Store {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	return prefix.NewStore(store, types.ThresholdPartialSigRequestPrefix(requestID))
}

// SetThresholdPartialSignature writes a single partial signature under its
// own sub-key. Cost is constant in the number of signers that already
// submitted for this request, so every signer pays the same gas
// regardless of submission order. This is the hot path called by
// AddPartialSignature.
func (k Keeper) SetThresholdPartialSignature(ctx sdk.Context, requestID []byte, ps *types.PartialSignature) error {
	if ps == nil {
		return fmt.Errorf("nil threshold partial signature")
	}
	if ps.ParticipantAddress == "" {
		return fmt.Errorf("threshold partial signature missing participant address")
	}
	value, err := k.cdc.Marshal(ps)
	if err != nil {
		return fmt.Errorf("marshal threshold partial signature: %w", err)
	}
	k.thresholdPartialSigStore(ctx, requestID).Set(types.ThresholdPartialSigSubKey(ps.ParticipantAddress), value)
	return nil
}

// GetThresholdPartialSignature reads the partial signature submitted by a
// specific participant for the given request. Returns (nil, nil) when no
// submission exists.
func (k Keeper) GetThresholdPartialSignature(ctx sdk.Context, requestID []byte, submitter string) (*types.PartialSignature, error) {
	value := k.thresholdPartialSigStore(ctx, requestID).Get(types.ThresholdPartialSigSubKey(submitter))
	if value == nil {
		return nil, nil
	}
	var ps types.PartialSignature
	if err := k.cdc.Unmarshal(value, &ps); err != nil {
		return nil, err
	}
	return &ps, nil
}

// HasThresholdPartialSignature reports whether a partial signature exists
// for the given (request, submitter) pair without unmarshaling the value.
// Used by AddPartialSignature for the O(1) duplicate check.
func (k Keeper) HasThresholdPartialSignature(ctx sdk.Context, requestID []byte, submitter string) bool {
	return k.thresholdPartialSigStore(ctx, requestID).Has(types.ThresholdPartialSigSubKey(submitter))
}

// ListThresholdPartialSignatures returns every partial signature collected
// for a request, in ascending submitter-bytes order. Used by GetSigningStatus
// rehydration and by the aggregation threshold check.
func (k Keeper) ListThresholdPartialSignatures(ctx sdk.Context, requestID []byte) ([]types.PartialSignature, error) {
	it := k.thresholdPartialSigStore(ctx, requestID).Iterator(nil, nil)
	defer it.Close()

	var out []types.PartialSignature
	for ; it.Valid(); it.Next() {
		var ps types.PartialSignature
		if err := k.cdc.Unmarshal(it.Value(), &ps); err != nil {
			return nil, fmt.Errorf("unmarshal threshold partial signature: %w", err)
		}
		out = append(out, ps)
	}
	return out, nil
}

// DeleteThresholdPartialSignaturesForRequest removes every partial
// signature sub-key for a request. Called on retry reset (to clear the
// prior attempt's accumulated sigs) and on terminal failure cleanup.
func (k Keeper) DeleteThresholdPartialSignaturesForRequest(ctx sdk.Context, requestID []byte) error {
	store := k.thresholdPartialSigStore(ctx, requestID)
	it := store.Iterator(nil, nil)

	var keysToDelete [][]byte
	for ; it.Valid(); it.Next() {
		keysToDelete = append(keysToDelete, append([]byte(nil), it.Key()...))
	}
	it.Close()

	for _, key := range keysToDelete {
		store.Delete(key)
	}
	return nil
}
