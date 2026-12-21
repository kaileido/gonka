package keeper

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/x/bls/types"
)

// SetEpochBLSData stores EpochBLSData in the state.
//
// DealerParts and VerificationSubmissions are stored out-of-band under
// per-participant sub-keys (see SetDealerPart, SetVerificationSubmission
// and their respective prefix/sub-key helpers). Any non-empty entries in
// the input struct are synced to sub-keys. The base struct is persisted
// with both fields zeroed so it stays constant-size. This means callers
// can set dealer parts or verification submissions via this function
// (e.g., during DKG initialization or in tests), and the data will be
// readable via GetEpochBLSData which rehydrates from sub-keys.
//
// The dealer HOT PATH (MsgSubmitDealerPart) bypasses this function
// entirely and calls SetDealerPart directly. The verifier HOT PATH
// (SubmitVerificationVector) similarly calls SetVerificationSubmission
// directly — a single sub-key write with constant gas cost regardless
// of how many other dealers/verifiers have already submitted.
func (k Keeper) SetEpochBLSData(ctx sdk.Context, epochBLSData types.EpochBLSData) error {
	store := k.storeService.OpenKVStore(ctx)

	// Sync any non-empty dealer parts to their sub-keys. Empty placeholders
	// (DealerAddress == "") are skipped — they only exist as in-memory
	// sentinels during DKG initialization.
	for i, dp := range epochBLSData.DealerParts {
		if dp != nil && dp.DealerAddress != "" {
			if err := k.SetDealerPart(ctx, epochBLSData.EpochId, uint32(i), dp); err != nil {
				return fmt.Errorf("sync dealer part %d to sub-key: %w", i, err)
			}
		}
	}

	// Sync any non-empty verification submissions to their sub-keys. Empty
	// placeholders (len(DealerValidity) == 0) are skipped — they are the
	// in-memory sentinels created in InitiateKeyGenerationForEpoch before
	// any verifier has submitted.
	for i, vs := range epochBLSData.VerificationSubmissions {
		if vs != nil && len(vs.DealerValidity) > 0 {
			if err := k.SetVerificationSubmission(ctx, epochBLSData.EpochId, uint32(i), vs); err != nil {
				return fmt.Errorf("sync verification submission %d to sub-key: %w", i, err)
			}
		}
	}

	// Sync any inline dealer complaints to their sub-keys. Callers that
	// pre-populate the slice (genesis import, tests) hit this path; the
	// hot-path verifier handler writes sub-keys directly via
	// SetDealerComplaint and passes DealerComplaints = nil here.
	for i := range epochBLSData.DealerComplaints {
		complaint := epochBLSData.DealerComplaints[i]
		if err := k.SetDealerComplaint(ctx, epochBLSData.EpochId, &complaint); err != nil {
			return fmt.Errorf("sync dealer complaint (%d,%d): %w", complaint.DealerIndex, complaint.ComplainerIndex, err)
		}
	}

	// Persist the base struct with the split-out fields zeroed so writes
	// stay constant-size. We copy to avoid mutating the caller's struct.
	baseCopy := epochBLSData
	baseCopy.DealerParts = nil
	baseCopy.VerificationSubmissions = nil
	baseCopy.DealerComplaints = nil

	key := types.EpochBLSDataKey(baseCopy.EpochId)
	value, err := k.cdc.Marshal(&baseCopy)
	if err != nil {
		return err
	}
	return store.Set(key, value)
}

// SetEpochBLSDataBaseOnly persists only the base-struct fields, skipping
// the per-entry sub-key re-sync that SetEpochBLSData normally performs for
// DealerParts, VerificationSubmissions, and DealerComplaints. Use when the
// caller is updating metadata (e.g. DkgPhase) on a rehydrated struct whose
// sub-key contents are unchanged.
//
// epochBLSData is taken by value; the caller's in-memory copy is untouched,
// so callers can keep using the fully-hydrated view (e.g. to emit events
// carrying the full EpochBLSData) after this returns.
func (k Keeper) SetEpochBLSDataBaseOnly(ctx sdk.Context, epochBLSData types.EpochBLSData) error {
	epochBLSData.DealerParts = nil
	epochBLSData.VerificationSubmissions = nil
	epochBLSData.DealerComplaints = nil
	return k.SetEpochBLSData(ctx, epochBLSData)
}

// GetEpochBLSDataBase reads the epoch metadata record. Dealer parts,
// verification submissions, and complaints stay unread.
func (k Keeper) GetEpochBLSDataBase(ctx sdk.Context, epochID uint64) (types.EpochBLSData, error) {
	store := k.storeService.OpenKVStore(ctx)
	value, err := store.Get(types.EpochBLSDataKey(epochID))
	if err != nil {
		return types.EpochBLSData{}, err
	}
	if value == nil {
		return types.EpochBLSData{}, types.ErrEpochBLSDataNotFound
	}

	var epochBLSData types.EpochBLSData
	if err := k.cdc.Unmarshal(value, &epochBLSData); err != nil {
		return types.EpochBLSData{}, err
	}
	return epochBLSData, nil
}

// GetEpochBLSData retrieves EpochBLSData from the state. DealerParts and
// VerificationSubmissions are rehydrated from per-participant sub-keys so
// callers see the same shape they always have (slices indexed by
// participant index, with empty-value placeholders for slots that have not
// yet submitted).
//
// Backward compatibility: if the base struct still has either field inline
// (e.g. an EpochBLSData written by a pre-split handler), those values are
// used as the baseline and any sub-key entries take precedence. This lets
// the split take effect immediately after upgrade without a migration
// step.
func (k Keeper) GetEpochBLSData(ctx sdk.Context, epochID uint64) (types.EpochBLSData, error) {
	epochBLSData, err := k.GetEpochBLSDataBase(ctx, epochID)
	if err != nil {
		return types.EpochBLSData{}, err
	}
	return k.loadEpochBLSDataSubKeys(ctx, epochID, epochBLSData)
}

// loadEpochBLSDataSubKeys adds the dealer parts, verification submissions,
// and complaints to a record read with GetEpochBLSDataBase. A handler that
// checks the sender on the base record calls this after the checks, so a
// rejected sender never pays for the sub-key scans and an accepted one reads
// the base record once.
func (k Keeper) loadEpochBLSDataSubKeys(ctx sdk.Context, epochID uint64, epochBLSData types.EpochBLSData) (types.EpochBLSData, error) {
	numParticipants := len(epochBLSData.Participants)

	// Ensure DealerParts has an entry per participant. If the base struct
	// stored inline dealer parts (legacy writes), those serve as the
	// starting point; otherwise we initialize empty placeholders so callers
	// that index by participant position still work.
	if len(epochBLSData.DealerParts) < numParticipants {
		expanded := make([]*types.DealerPartStorage, numParticipants)
		for i := range expanded {
			if i < len(epochBLSData.DealerParts) && epochBLSData.DealerParts[i] != nil {
				expanded[i] = epochBLSData.DealerParts[i]
			} else {
				expanded[i] = &types.DealerPartStorage{}
			}
		}
		epochBLSData.DealerParts = expanded
	}

	// Same expansion for VerificationSubmissions. Placeholders have an
	// empty DealerValidity slice, matching the sentinels created in
	// InitiateKeyGenerationForEpoch.
	if len(epochBLSData.VerificationSubmissions) < numParticipants {
		expanded := make([]*types.VerificationVectorSubmission, numParticipants)
		for i := range expanded {
			if i < len(epochBLSData.VerificationSubmissions) && epochBLSData.VerificationSubmissions[i] != nil {
				expanded[i] = epochBLSData.VerificationSubmissions[i]
			} else {
				expanded[i] = &types.VerificationVectorSubmission{DealerValidity: []bool{}}
			}
		}
		epochBLSData.VerificationSubmissions = expanded
	}

	// Overlay sub-key dealer parts on top of the base slice with a single
	// prefix scan. Any participant whose sub-key entry exists takes
	// precedence over whatever was inlined. Sub-keys for participant
	// indices outside the current participant set are ignored (stale data
	// should have been cleared via DeleteDealerPartsForEpoch).
	if err := rehydrateFromSubKeys(
		k.dealerPartsStore(ctx, epochID),
		numParticipants,
		types.ParseDealerPartSubKey,
		func(idx uint32, value []byte) error {
			var dp types.DealerPartStorage
			if err := k.cdc.Unmarshal(value, &dp); err != nil {
				return fmt.Errorf("unmarshal dealer part %d: %w", idx, err)
			}
			epochBLSData.DealerParts[idx] = &dp
			return nil
		},
	); err != nil {
		return types.EpochBLSData{}, err
	}

	// Same overlay for verification submissions.
	if err := rehydrateFromSubKeys(
		k.verificationSubmissionsStore(ctx, epochID),
		numParticipants,
		types.ParseVerificationSubmissionSubKey,
		func(idx uint32, value []byte) error {
			var vs types.VerificationVectorSubmission
			if err := k.cdc.Unmarshal(value, &vs); err != nil {
				return fmt.Errorf("unmarshal verification submission %d: %w", idx, err)
			}
			epochBLSData.VerificationSubmissions[idx] = &vs
			return nil
		},
	); err != nil {
		return types.EpochBLSData{}, err
	}

	// Dealer complaints rehydrate differently from the two index-positioned
	// slices above: complaints are sparse (one per real (dealer, complainer)
	// pair), so we append to an initially-empty slice in sub-key order
	// rather than placing into fixed indices. Legacy inline entries in the
	// base struct serve as the baseline; sub-key entries overlay on top
	// when they share the same (dealer, complainer) pair.
	legacyByPair := make(map[uint64]int, len(epochBLSData.DealerComplaints))
	for i, c := range epochBLSData.DealerComplaints {
		legacyByPair[dealerComplaintPairKey(c.DealerIndex, c.ComplainerIndex)] = i
	}
	cIt := k.dealerComplaintsStore(ctx, epochID).Iterator(nil, nil)
	defer cIt.Close()
	for ; cIt.Valid(); cIt.Next() {
		dealerIdx, complainerIdx, err := types.ParseDealerComplaintSubKey(cIt.Key())
		if err != nil {
			return types.EpochBLSData{}, fmt.Errorf("parse dealer complaint sub-key: %w", err)
		}
		var c types.DealerComplaint
		if err := k.cdc.Unmarshal(cIt.Value(), &c); err != nil {
			return types.EpochBLSData{}, fmt.Errorf("unmarshal dealer complaint (%d,%d): %w", dealerIdx, complainerIdx, err)
		}
		if existingIdx, ok := legacyByPair[dealerComplaintPairKey(dealerIdx, complainerIdx)]; ok {
			epochBLSData.DealerComplaints[existingIdx] = c
			continue
		}
		epochBLSData.DealerComplaints = append(epochBLSData.DealerComplaints, c)
	}

	return epochBLSData, nil
}

// dealerComplaintPairKey packs a (dealer, complainer) pair into a single
// uint64 so it can be used as a map key for fast deduplication during
// rehydration.
func dealerComplaintPairKey(dealerIdx, complainerIdx uint32) uint64 {
	return (uint64(dealerIdx) << 32) | uint64(complainerIdx)
}

// rehydrateFromSubKeys scans every entry in store and, for each sub-key whose
// parsed participant index is within the current participant count, decodes
// the value via the supplied apply callback. Sub-keys outside the participant
// range are skipped (stale data expected to have been cleared). Close on the
// underlying iterator is guaranteed even if apply returns an error.
func rehydrateFromSubKeys(
	store prefix.Store,
	numParticipants int,
	parseKey func([]byte) (uint32, error),
	apply func(idx uint32, value []byte) error,
) error {
	it := store.Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		idx, err := parseKey(it.Key())
		if err != nil {
			return fmt.Errorf("parse sub-key: %w", err)
		}
		if int(idx) >= numParticipants {
			continue
		}
		if err := apply(idx, it.Value()); err != nil {
			return err
		}
	}
	return nil
}
