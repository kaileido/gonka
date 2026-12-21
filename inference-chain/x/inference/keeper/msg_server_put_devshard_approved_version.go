package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) PutDevshardApprovedVersion(goCtx context.Context, msg *types.MsgPutDevshardApprovedVersion) (*types.MsgPutDevshardApprovedVersionResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.devshardUnit().PutDevshardApprovedVersion(goCtx, msg)
}
