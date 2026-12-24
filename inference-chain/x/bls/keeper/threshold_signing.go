package keeper

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"golang.org/x/crypto/sha3"

	"github.com/productscience/inference/x/bls/types"
)

// RequestThresholdSignature is the main entry point for other modules to request BLS threshold signatures
func (k Keeper) RequestThresholdSignature(ctx sdk.Context, signingData types.SigningData) error {
	// Phase and group key live on the base record. The full load also reads
	// every dealer part, verification, and complaint.
	epochBLSData, err := k.GetEpochBLSDataBase(ctx, signingData.CurrentEpochId)
	if err != nil {
		return fmt.Errorf("failed to get epoch %d BLS data: %w", signingData.CurrentEpochId, err)
	}

	params, err := k.GetParams(ctx)
	if err != nil {
		return fmt.Errorf("failed to get parameters: %w", err)
	}

	if err := k.validateThresholdSigningEpochPhase(ctx, &epochBLSData, params); err != nil {
		return err
	}

	if len(epochBLSData.GroupPublicKey) == 0 {
		return fmt.Errorf("epoch %d has no group public key", signingData.CurrentEpochId)
	}

	maxSigningAttempts := params.MaxSigningAttempts
	if maxSigningAttempts == 0 {
		maxSigningAttempts = types.DefaultParams().MaxSigningAttempts
	}
	attempt := uint32(1)

	// Validate uniqueness - ensure request_id doesn't already exist
	key := types.ThresholdSigningRequestKey(signingData.RequestId)
	kvStore := k.storeService.OpenKVStore(ctx)
	existingValue, err := kvStore.Get(key)
	if err != nil {
		return fmt.Errorf("failed to check request uniqueness: %w", err)
	}
	if existingValue != nil {
		var existing types.ThresholdSigningRequest
		if err := k.cdc.Unmarshal(existingValue, &existing); err != nil {
			return fmt.Errorf("failed to unmarshal existing threshold signing request: %w", err)
		}

		// Allow retry only after terminal no-signature outcomes
		if existing.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_FAILED &&
			existing.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED {
			return fmt.Errorf("request_id already exists: %x (status: %s)", signingData.RequestId, existing.Status.String())
		}
		if !bytes.Equal(existing.ChainId, signingData.ChainId) || !equalSigningDataFields(existing.Data, signingData.Data) {
			return fmt.Errorf("request_id payload mismatch: %x", signingData.RequestId)
		}
		if existing.Attempt >= maxSigningAttempts {
			return fmt.Errorf("max signing attempts reached for request_id: %x (attempts: %d)", signingData.RequestId, existing.Attempt)
		}
		attempt = existing.Attempt + 1

		k.Logger().Info("Retrying threshold signing request after failed attempt",
			"request_id", fmt.Sprintf("%x", signingData.RequestId),
			"previous_status", existing.Status.String(),
			"previous_deadline_block_height", existing.DeadlineBlockHeight,
			"next_attempt", attempt,
			"max_signing_attempts", maxSigningAttempts)

		// Defense-in-depth cleanup in case a stale expiration index entry remains
		k.removeFromExpirationIndex(ctx, existing.DeadlineBlockHeight, signingData.RequestId)

		// Clear any partial-sig sub-keys left over from the previous
		// attempt. A FAILED/EXPIRED attempt may have written some
		// submitter entries before terminating; without clearing them
		// here, the next retry's GetSigningStatus would rehydrate stale
		// signatures that no longer correspond to the current message.
		if err := k.DeleteThresholdPartialSignaturesForRequest(ctx, signingData.RequestId); err != nil {
			return fmt.Errorf("failed to clear previous-attempt partial signatures for request %x: %w", signingData.RequestId, err)
		}
	}

	// Encode data using Ethereum-compatible abi.encodePacked format
	encodedData := k.encodeSigningData(signingData)

	// Compute message hash using keccak256 (Ethereum-compatible)
	hash := sha3.NewLegacyKeccak256()
	hash.Write(encodedData)
	messageHash := hash.Sum(nil)

	// Calculate deadline block height
	deadlineBlockHeight := ctx.BlockHeight() + int64(params.SigningDeadlineBlocks)

	// Create threshold signing request
	request := &types.ThresholdSigningRequest{
		RequestId:           signingData.RequestId,
		CurrentEpochId:      signingData.CurrentEpochId,
		ChainId:             signingData.ChainId,
		Data:                signingData.Data,
		EncodedData:         encodedData,
		MessageHash:         messageHash,
		Status:              types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES,
		PartialSignatures:   []types.PartialSignature{},
		FinalSignature:      []byte{},
		CreatedBlockHeight:  ctx.BlockHeight(),
		DeadlineBlockHeight: deadlineBlockHeight,
		Attempt:             attempt,
	}

	// Store the request
	requestBytes, err := k.cdc.Marshal(request)
	if err != nil {
		return fmt.Errorf("failed to marshal threshold signing request: %w", err)
	}
	err = kvStore.Set(key, requestBytes)
	if err != nil {
		return fmt.Errorf("failed to store threshold signing request: %w", err)
	}

	// Store expiration index entry for efficient deadline management
	expirationKey := types.ExpirationIndexKey(deadlineBlockHeight, signingData.RequestId)
	err = kvStore.Set(expirationKey, []byte{}) // Empty value, just for ordering
	if err != nil {
		return fmt.Errorf("failed to store expiration index entry: %w", err)
	}

	// Emit event for controllers (message event, not block event)
	err = ctx.EventManager().EmitTypedEvent(&types.EventThresholdSigningRequested{
		RequestId:           signingData.RequestId,
		CurrentEpochId:      signingData.CurrentEpochId,
		EncodedData:         encodedData,
		MessageHash:         messageHash,
		DeadlineBlockHeight: deadlineBlockHeight,
	})
	if err != nil {
		return fmt.Errorf("failed to emit threshold signing requested event: %w", err)
	}

	return nil
}

func (k Keeper) validateThresholdSigningEpochPhase(ctx sdk.Context, epochBLSData *types.EpochBLSData, params types.Params) error {
	switch epochBLSData.DkgPhase {
	case types.DKGPhase_DKG_PHASE_SIGNED:
		return nil
	case types.DKGPhase_DKG_PHASE_COMPLETED:
		if epochBLSData.DisputingPhaseDeadlineBlock <= 0 {
			return fmt.Errorf("epoch %d DKG is completed but not signed; signed phase required (missing disputing deadline metadata)", epochBLSData.EpochId)
		}

		if params.CompletedFallbackBlocks == 0 {
			return fmt.Errorf("epoch %d DKG is completed but not signed; completed fallback is disabled", epochBLSData.EpochId)
		}

		fallbackActivationBlock := epochBLSData.DisputingPhaseDeadlineBlock + params.CompletedFallbackBlocks
		if ctx.BlockHeight() < fallbackActivationBlock {
			return fmt.Errorf(
				"epoch %d DKG is completed but not signed; fallback available at block %d (current: %d)",
				epochBLSData.EpochId,
				fallbackActivationBlock,
				ctx.BlockHeight(),
			)
		}

		k.Logger().Warn(
			"Allowing threshold signing for completed epoch after signed timeout fallback",
			"epoch_id", epochBLSData.EpochId,
			"current_block_height", ctx.BlockHeight(),
			"fallback_activation_block", fallbackActivationBlock,
			"fallback_timeout_blocks", params.CompletedFallbackBlocks,
		)
		return nil
	default:
		return fmt.Errorf("epoch %d DKG is not signed, current phase: %s", epochBLSData.EpochId, epochBLSData.DkgPhase.String())
	}
}

// GetSigningStatus returns the status of a threshold signing request by
// request_id. PartialSignatures are rehydrated from per-submitter sub-keys
// so callers see the same shape they always have.
//
// Backward compatibility: if the base struct still has PartialSignatures
// inline (e.g. an entry written by a pre-split handler), those serve as
// the baseline and any sub-key entries take precedence by submitter. This
// lets the split take effect immediately after upgrade without a separate
// migration path for in-flight requests.
func (k Keeper) GetSigningStatus(ctx sdk.Context, requestID []byte) (*types.ThresholdSigningRequest, error) {
	key := types.ThresholdSigningRequestKey(requestID)
	kvStore := k.storeService.OpenKVStore(ctx)

	requestBytes, err := kvStore.Get(key)
	if err != nil {
		return nil, fmt.Errorf("failed to get threshold signing request: %w", err)
	}
	if requestBytes == nil {
		return nil, fmt.Errorf("threshold signing request not found: %x", requestID)
	}

	var request types.ThresholdSigningRequest
	err = k.cdc.Unmarshal(requestBytes, &request)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal threshold signing request: %w", err)
	}

	// Build baseline from any inline legacy entries, keyed by submitter for
	// quick lookup when the sub-key iterator overlays. Empty entries
	// (ParticipantAddress == "") are dropped.
	bySubmitter := make(map[string]int, len(request.PartialSignatures))
	merged := make([]types.PartialSignature, 0, len(request.PartialSignatures))
	for _, ps := range request.PartialSignatures {
		if ps.ParticipantAddress == "" {
			continue
		}
		bySubmitter[ps.ParticipantAddress] = len(merged)
		merged = append(merged, ps)
	}

	it := k.thresholdPartialSigStore(ctx, requestID).Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		var ps types.PartialSignature
		if err := k.cdc.Unmarshal(it.Value(), &ps); err != nil {
			return nil, fmt.Errorf("unmarshal threshold partial signature: %w", err)
		}
		if existingIdx, ok := bySubmitter[ps.ParticipantAddress]; ok {
			merged[existingIdx] = ps
			continue
		}
		merged = append(merged, ps)
	}
	if len(merged) == 0 {
		request.PartialSignatures = nil
	} else {
		request.PartialSignatures = merged
	}

	return &request, nil
}

func (k Keeper) CancelThresholdSignature(ctx sdk.Context, requestID []byte) error {
	request, err := k.GetSigningStatus(ctx, requestID)
	if err != nil {
		return err
	}

	if request.Status == types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_CANCELLED {
		return nil
	}

	if request.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_FAILED &&
		request.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED {
		return fmt.Errorf("can only cancel failed or expired requests, current status: %s", request.Status.String())
	}

	request.Status = types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_CANCELLED
	request.PartialSignatures = nil // status-only change; sub-keys already persisted
	return k.storeThresholdSigningRequest(ctx, request)
}

// ListActiveSigningRequests returns all active threshold signing requests for a given epoch
func (k Keeper) ListActiveSigningRequests(ctx sdk.Context, currentEpochID uint64) ([]*types.ThresholdSigningRequest, error) {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	signingStore := prefix.NewStore(store, types.ThresholdSigningRequestPrefix)

	var activeRequests []*types.ThresholdSigningRequest

	iterator := signingStore.Iterator(nil, nil)
	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		var request types.ThresholdSigningRequest
		err := k.cdc.Unmarshal(iterator.Value(), &request)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal threshold signing request: %w", err)
		}

		// Filter by epoch and active status
		if request.CurrentEpochId == currentEpochID &&
			(request.Status == types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_PENDING_SIGNING ||
				request.Status == types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES) {
			activeRequests = append(activeRequests, &request)
		}
	}

	return activeRequests, nil
}

// encodeSigningData encodes signing data using Ethereum-compatible abi.encodePacked format
func (k Keeper) encodeSigningData(signingData types.SigningData) []byte {
	// abi.encodePacked(currentEpochID, chainID, requestID, data[0], data[1], ...)
	var encoded []byte

	// Add currentEpochID (8 bytes, big endian)
	epochBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(epochBytes, signingData.CurrentEpochId)
	encoded = append(encoded, epochBytes...)

	// Add chainID (32 bytes)
	encoded = append(encoded, signingData.ChainId...)

	// Add requestID (32 bytes)
	encoded = append(encoded, signingData.RequestId...)

	// Add each data element (32 bytes each)
	for _, dataElement := range signingData.Data {
		encoded = append(encoded, dataElement...)
	}

	return encoded
}

func equalSigningDataFields(existing, incoming [][]byte) bool {
	if len(existing) != len(incoming) {
		return false
	}
	for i := range existing {
		if !bytes.Equal(existing[i], incoming[i]) {
			return false
		}
	}
	return true
}

func (k Keeper) maybeAutoRetryThresholdSigningRequest(ctx sdk.Context, request *types.ThresholdSigningRequest, triggerReason string) (bool, error) {
	params, err := k.GetParams(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to get parameters: %w", err)
	}

	maxSigningAttempts := params.MaxSigningAttempts
	if maxSigningAttempts == 0 {
		maxSigningAttempts = types.DefaultParams().MaxSigningAttempts
	}

	signingDeadlineBlocks := params.SigningDeadlineBlocks
	if signingDeadlineBlocks <= 0 {
		signingDeadlineBlocks = types.DefaultParams().SigningDeadlineBlocks
	}

	if request.Attempt >= maxSigningAttempts {
		return false, nil
	}

	previousAttempt := request.Attempt
	previousDeadlineBlockHeight := request.DeadlineBlockHeight

	cacheCtx, writeCache := ctx.CacheContext()

	retryReq := *request
	retryReq.Attempt++
	retryReq.Status = types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES
	retryReq.PartialSignatures = nil
	retryReq.FinalSignature = []byte{}
	retryReq.DeadlineBlockHeight = cacheCtx.BlockHeight() + signingDeadlineBlocks

	// Clear any partial-sig sub-keys from the previous attempt so the new
	// attempt starts with an empty collection. Without this, prior-attempt
	// signatures would leak into the new attempt's rehydrated view.
	if err := k.DeleteThresholdPartialSignaturesForRequest(cacheCtx, retryReq.RequestId); err != nil {
		return false, fmt.Errorf("failed to clear prior-attempt partial signatures for request %x: %w", retryReq.RequestId, err)
	}

	k.removeFromExpirationIndex(cacheCtx, previousDeadlineBlockHeight, retryReq.RequestId)
	kvStore := k.storeService.OpenKVStore(cacheCtx)
	expirationKey := types.ExpirationIndexKey(retryReq.DeadlineBlockHeight, retryReq.RequestId)
	if err := kvStore.Set(expirationKey, []byte{}); err != nil {
		return false, fmt.Errorf("failed to store expiration index entry for retry: %w", err)
	}

	if err := k.storeThresholdSigningRequest(cacheCtx, &retryReq); err != nil {
		return false, err
	}

	if err := cacheCtx.EventManager().EmitTypedEvent(&types.EventThresholdSigningRequested{
		RequestId:           retryReq.RequestId,
		CurrentEpochId:      retryReq.CurrentEpochId,
		EncodedData:         retryReq.EncodedData,
		MessageHash:         retryReq.MessageHash,
		DeadlineBlockHeight: retryReq.DeadlineBlockHeight,
	}); err != nil {
		return false, fmt.Errorf("failed to emit threshold signing requested event on retry: %w", err)
	}

	writeCache()
	ctx.EventManager().EmitEvents(cacheCtx.EventManager().Events())

	k.Logger().Info("Automatically retrying threshold signing request",
		"request_id", fmt.Sprintf("%x", retryReq.RequestId),
		"trigger_reason", triggerReason,
		"attempt_from", previousAttempt,
		"attempt_to", retryReq.Attempt,
		"epoch_id", retryReq.CurrentEpochId,
		"deadline_from", previousDeadlineBlockHeight,
		"deadline_to", retryReq.DeadlineBlockHeight,
		"max_signing_attempts", maxSigningAttempts,
	)

	return true, nil
}
