package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

// MigrateAllWrappedTokens migrates all known wrapped-token instances to the provided code id.
func (k msgServer) MigrateAllWrappedTokens(goCtx context.Context, req *types.MsgMigrateAllWrappedTokens) (*types.MsgMigrateAllWrappedTokensResponse, error) {
	if err := k.CheckPermission(goCtx, req, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().MigrateAllWrappedTokens(goCtx, req)
}
