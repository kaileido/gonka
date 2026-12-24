package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) DeleteDevshardApprovedVersion(goCtx context.Context, msg *types.MsgDeleteDevshardApprovedVersion) (*types.MsgDeleteDevshardApprovedVersionResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.devshardUnit().DeleteDevshardApprovedVersion(goCtx, msg)
}
