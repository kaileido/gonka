package keeper

import (
	"context"

	"cosmossdk.io/collections"
	"github.com/productscience/inference/x/inference/types"
)

// SetEpochGroupValidation stores one validation entry by (epoch, participant, inferenceID).
func (k Keeper) SetEpochGroupValidation(ctx context.Context, epochIndex uint64, participant string, inferenceID string) error {
	return k.EpochGroupValidationEntry.Set(ctx, collections.Join3(epochIndex, participant, inferenceID))
}

// SeedEpochGroupValidationEntries is a helper for tests/migrations to set many entries.
func (k Keeper) SeedEpochGroupValidationEntries(ctx context.Context, epochGroupValidations types.EpochGroupValidations) error {
	for _, inferenceID := range epochGroupValidations.ValidatedInferences {
		if err := k.SetEpochGroupValidation(ctx, epochGroupValidations.EpochIndex, epochGroupValidations.Participant, inferenceID); err != nil {
			return err
		}
	}
	return nil
}

// GetEpochGroupValidations returns a epochGroupValidations from its index
func (k Keeper) GetEpochGroupValidations(
	ctx context.Context,
	participant string,
	epochIndex uint64,

) (val types.EpochGroupValidations, found bool) {
	validatedInferences := make([]string, 0)
	iter, err := k.EpochGroupValidationEntry.Iterate(ctx, collections.NewSuperPrefixedTripleRange[uint64, string, string](epochIndex, participant))
	if err != nil {
		return val, false
	}
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		key, keyErr := iter.Key()
		if keyErr != nil {
			return val, false
		}
		validatedInferences = append(validatedInferences, key.K3())
	}
	if len(validatedInferences) == 0 {
		return val, false
	}
	return types.EpochGroupValidations{
		Participant:         participant,
		EpochIndex:          epochIndex,
		ValidatedInferences: validatedInferences,
	}, true
}
