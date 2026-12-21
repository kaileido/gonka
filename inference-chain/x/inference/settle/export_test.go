package settle

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

// GetMustBeValidatedInferencesForTesting exposes the unexported claim helper for direct unit testing of validation-sampling overflow behaviour.
func GetMustBeValidatedInferencesForTesting(k Keeper, ctx sdk.Context, msg *types.MsgClaimRewards) ([]string, error) {
	return k.getMustBeValidatedInferences(ctx, msg)
}
