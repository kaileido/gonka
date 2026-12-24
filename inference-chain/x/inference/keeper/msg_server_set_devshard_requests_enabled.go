package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) SetDevshardRequestsEnabled(goCtx context.Context, msg *types.MsgSetDevshardRequestsEnabled) (*types.MsgSetDevshardRequestsEnabledResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GuardianPermission); err != nil {
		return nil, err
	}
	return k.devshardUnit().SetDevshardRequestsEnabled(goCtx, msg)
}
