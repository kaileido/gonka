package keeper

import (
	"encoding/binary"
	"fmt"

	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"

	"github.com/productscience/inference/x/bls/types"
)

// verificationSubmissionsStore returns a prefix.Store scoped to all
// verification vector submissions for a single epoch. Keys within the
// returned store are the sub-keys produced by
// types.VerificationSubmissionSubKey (4-byte big-endian participant index).
func (k Keeper) verificationSubmissionsStore(ctx sdk.Context, epochID uint64) prefix.Store {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	return prefix.NewStore(store, types.VerificationSubmissionEpochPrefix(epochID))
}

// verificationAttemptsStore returns a prefix.Store scoped to per-participant
// MsgSubmitVerificationVector attempt counters for a single epoch.
func (k Keeper) verificationAttemptsStore(ctx sdk.Context, epochID uint64) prefix.Store {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	return prefix.NewStore(store, types.VerificationAttemptsEpochPrefix(epochID))
}

// dealerComplaintsStore returns a prefix.Store scoped to all dealer
// complaints for a single epoch. Keys within the returned store are the
// 8-byte sub-keys produced by types.DealerComplaintSubKey (dealer index
// then complainer index, both big-endian uint32).
func (k Keeper) dealerComplaintsStore(ctx sdk.Context, epochID uint64) prefix.Store {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	return prefix.NewStore(store, types.DealerComplaintEpochPrefix(epochID))
}

// HasSubmittedVerificationVector reports whether participantIndex already has a
// stored verification vector in epochID (either inline on a pre-split record or
// under its sub-key).
func (k Keeper) HasSubmittedVerificationVector(ctx sdk.Context, epochID uint64, epochBLSData *types.EpochBLSData, participantIndex int) (bool, error) {
	if epochBLSData != nil && participantIndex >= 0 && participantIndex < len(epochBLSData.VerificationSubmissions) {
		inline := epochBLSData.VerificationSubmissions[participantIndex]
		if inline != nil && len(inline.DealerValidity) > 0 {
			return true, nil
		}
	}
	stored, err := k.GetVerificationSubmission(ctx, epochID, uint32(participantIndex))
	if err != nil {
		return false, err
	}
	return stored != nil && len(stored.DealerValidity) > 0, nil
}

// GetVerificationAttempts returns the recorded MsgSubmitVerificationVector
// attempt count for participantIndex in epochID.
func (k Keeper) GetVerificationAttempts(ctx sdk.Context, epochID uint64, participantIndex uint32) (uint32, error) {
	bz := k.verificationAttemptsStore(ctx, epochID).Get(types.VerificationSubmissionSubKey(participantIndex))
	if len(bz) == 0 {
		return 0, nil
	}
	if len(bz) != 4 {
		return 0, fmt.Errorf("invalid verification attempts value length %d", len(bz))
	}
	return binary.BigEndian.Uint32(bz), nil
}

// SetVerificationAttempts writes the MsgSubmitVerificationVector attempt count
// for participantIndex in epochID.
func (k Keeper) SetVerificationAttempts(ctx sdk.Context, epochID uint64, participantIndex uint32, attempts uint32) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], attempts)
	k.verificationAttemptsStore(ctx, epochID).Set(types.VerificationSubmissionSubKey(participantIndex), buf[:])
}

// DeleteVerificationAttemptsForEpoch clears all per-participant verification
// attempt counters for epochID once verifying ends or DKG state is reset.
func (k Keeper) DeleteVerificationAttemptsForEpoch(ctx sdk.Context, epochID uint64) error {
	attemptsStore := k.verificationAttemptsStore(ctx, epochID)
	it := attemptsStore.Iterator(nil, nil)

	var keysToDelete [][]byte
	for ; it.Valid(); it.Next() {
		keysToDelete = append(keysToDelete, append([]byte(nil), it.Key()...))
	}
	it.Close()

	for _, key := range keysToDelete {
		attemptsStore.Delete(key)
	}
	return nil
}

// CheckAndRecordVerificationVectorAttempt enforces the cheap verifying
// preconditions and the per-participant attempt cap before the handler checks
// any dealer validity proof. A message that fails one of those preconditions
// (phase, deadline, participant, earlier submission) is rejected here without
// using an attempt. Every other message uses one, including a message the
// handler then rejects on its content before any proof check, such as a wrong
// dealer_validity length. The cap is max_dealer_attempts_per_epoch: one
// governed value limits both DKG submission types, each with its own counter.
// When recordAttempt is true, the participant's attempt counter for msg.EpochId
// is incremented in the current context's store branch.
func (k Keeper) CheckAndRecordVerificationVectorAttempt(ctx sdk.Context, msg *types.MsgSubmitVerificationVector, recordAttempt bool) error {
	if msg == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("verification vector message is nil")
	}

	epochBLSData, err := k.GetEpochBLSDataBase(ctx, msg.EpochId)
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to get epoch %d BLS data: %v", msg.EpochId, err)
	}
	if epochBLSData.DkgPhase != types.DKGPhase_DKG_PHASE_VERIFYING {
		return sdkerrors.ErrInvalidRequest.Wrapf("DKG for epoch %d is not in verifying phase (current phase: %s)", msg.EpochId, epochBLSData.DkgPhase.String())
	}
	if ctx.BlockHeight() > epochBLSData.VerifyingPhaseDeadlineBlock {
		return sdkerrors.ErrInvalidRequest.Wrapf("verifying phase deadline has passed for epoch %d", msg.EpochId)
	}

	participantIndex := -1
	for i, participant := range epochBLSData.Participants {
		if participant.Address == msg.Creator {
			participantIndex = i
			break
		}
	}
	if participantIndex == -1 {
		return sdkerrors.ErrUnauthorized.Wrapf("creator %s is not a participant in epoch %d", msg.Creator, msg.EpochId)
	}

	alreadySubmitted, err := k.HasSubmittedVerificationVector(ctx, msg.EpochId, &epochBLSData, participantIndex)
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to check verification vector for epoch %d participant %d: %v", msg.EpochId, participantIndex, err)
	}
	if alreadySubmitted {
		return sdkerrors.ErrInvalidRequest.Wrapf("participant %s has already submitted verification vector for epoch %d", msg.Creator, msg.EpochId)
	}

	params, err := k.GetParams(ctx)
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to get BLS params: %v", err)
	}
	if params.MaxDealerAttemptsPerEpoch == 0 {
		return sdkerrors.ErrInvalidRequest.Wrap("max_dealer_attempts_per_epoch is not set")
	}

	attempts, err := k.GetVerificationAttempts(ctx, msg.EpochId, uint32(participantIndex))
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrap(err.Error())
	}
	if attempts >= params.MaxDealerAttemptsPerEpoch {
		return sdkerrors.ErrInvalidRequest.Wrapf(
			"participant %s has reached max verification vector attempts (%d) for epoch %d",
			msg.Creator,
			params.MaxDealerAttemptsPerEpoch,
			msg.EpochId,
		)
	}

	if recordAttempt {
		k.SetVerificationAttempts(ctx, msg.EpochId, uint32(participantIndex), attempts+1)
	}
	return nil
}

// SetVerificationSubmission writes a single verification vector submission
// under its own sub-key. Cost is constant in the number of verifiers that
// have already submitted, so every verifier pays the same gas regardless of
// submission order. This is the hot path called by SubmitVerificationVector.
func (k Keeper) SetVerificationSubmission(ctx sdk.Context, epochID uint64, participantIndex uint32, submission *types.VerificationVectorSubmission) error {
	if submission == nil {
		return fmt.Errorf("nil verification submission")
	}
	value, err := k.cdc.Marshal(submission)
	if err != nil {
		return fmt.Errorf("marshal verification submission: %w", err)
	}
	k.verificationSubmissionsStore(ctx, epochID).Set(types.VerificationSubmissionSubKey(participantIndex), value)
	return nil
}

// GetVerificationSubmission reads a single verification vector submission for
// a participant. Returns (nil, nil) if no submission exists yet.
func (k Keeper) GetVerificationSubmission(ctx sdk.Context, epochID uint64, participantIndex uint32) (*types.VerificationVectorSubmission, error) {
	value := k.verificationSubmissionsStore(ctx, epochID).Get(types.VerificationSubmissionSubKey(participantIndex))
	if value == nil {
		return nil, nil
	}
	var vs types.VerificationVectorSubmission
	if err := k.cdc.Unmarshal(value, &vs); err != nil {
		return nil, err
	}
	return &vs, nil
}

// DeleteVerificationSubmissionsForEpoch removes every verification
// submission sub-key for an epoch. Mirrors DeleteDealerPartsForEpoch for
// epoch teardown.
func (k Keeper) DeleteVerificationSubmissionsForEpoch(ctx sdk.Context, epochID uint64) error {
	store := k.verificationSubmissionsStore(ctx, epochID)
	it := store.Iterator(nil, nil)

	var keysToDelete [][]byte
	for ; it.Valid(); it.Next() {
		keysToDelete = append(keysToDelete, append([]byte(nil), it.Key()...))
	}
	it.Close()

	for _, key := range keysToDelete {
		store.Delete(key)
	}
	return k.DeleteVerificationAttemptsForEpoch(ctx, epochID)
}

// SetDealerComplaint writes a single dealer complaint under its own
// sub-key. Cost is constant in the number of complaints already recorded
// for the epoch, so every verifier's complaint writes cost the same gas
// regardless of submission order.
func (k Keeper) SetDealerComplaint(ctx sdk.Context, epochID uint64, complaint *types.DealerComplaint) error {
	if complaint == nil {
		return fmt.Errorf("nil dealer complaint")
	}
	value, err := k.cdc.Marshal(complaint)
	if err != nil {
		return fmt.Errorf("marshal dealer complaint: %w", err)
	}
	k.dealerComplaintsStore(ctx, epochID).Set(
		types.DealerComplaintSubKey(complaint.DealerIndex, complaint.ComplainerIndex),
		value,
	)
	return nil
}

// GetDealerComplaint reads a single dealer complaint by its (dealer,
// complainer) compound key. Returns (nil, nil) if no such complaint
// exists.
func (k Keeper) GetDealerComplaint(ctx sdk.Context, epochID uint64, dealerIndex, complainerIndex uint32) (*types.DealerComplaint, error) {
	value := k.dealerComplaintsStore(ctx, epochID).Get(types.DealerComplaintSubKey(dealerIndex, complainerIndex))
	if value == nil {
		return nil, nil
	}
	var c types.DealerComplaint
	if err := k.cdc.Unmarshal(value, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// HasDealerComplaint reports whether a complaint exists for the given
// (dealer, complainer) pair without unmarshaling the value.
func (k Keeper) HasDealerComplaint(ctx sdk.Context, epochID uint64, dealerIndex, complainerIndex uint32) bool {
	return k.dealerComplaintsStore(ctx, epochID).Has(types.DealerComplaintSubKey(dealerIndex, complainerIndex))
}

// ListDealerComplaintsForEpoch returns every dealer complaint recorded for
// an epoch, in ascending (dealer_index, complainer_index) order. Used by
// GetEpochBLSData's rehydration path and by phase-transition / dispute
// paths that need the full set.
func (k Keeper) ListDealerComplaintsForEpoch(ctx sdk.Context, epochID uint64) ([]types.DealerComplaint, error) {
	it := k.dealerComplaintsStore(ctx, epochID).Iterator(nil, nil)
	defer it.Close()

	var out []types.DealerComplaint
	for ; it.Valid(); it.Next() {
		var c types.DealerComplaint
		if err := k.cdc.Unmarshal(it.Value(), &c); err != nil {
			return nil, fmt.Errorf("unmarshal dealer complaint: %w", err)
		}
		out = append(out, c)
	}
	return out, nil
}

// DeleteDealerComplaint removes a single (dealer, complainer) sub-key.
// Used by phase transition when filtering out complaints against dealers
// that failed candidacy.
func (k Keeper) DeleteDealerComplaint(ctx sdk.Context, epochID uint64, dealerIndex, complainerIndex uint32) {
	k.dealerComplaintsStore(ctx, epochID).Delete(types.DealerComplaintSubKey(dealerIndex, complainerIndex))
}

// DeleteDealerComplaintsForEpoch removes every dealer complaint sub-key
// for an epoch. Mirrors the other epoch-teardown helpers.
func (k Keeper) DeleteDealerComplaintsForEpoch(ctx sdk.Context, epochID uint64) error {
	store := k.dealerComplaintsStore(ctx, epochID)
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
