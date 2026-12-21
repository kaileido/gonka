package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) CreateDevshardEscrow(goCtx context.Context, msg *types.MsgCreateDevshardEscrow) (*types.MsgCreateDevshardEscrowResponse, error) {
	if err := k.CheckPermission(goCtx, msg, EscrowAllowListPermission); err != nil {
		return nil, err
	}
	return k.devshardUnit().CreateDevshardEscrow(goCtx, msg)
}
