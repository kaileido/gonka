package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) SettleDevshardEscrow(goCtx context.Context, msg *types.MsgSettleDevshardEscrow) (*types.MsgSettleDevshardEscrowResponse, error) {
	if err := k.CheckPermission(goCtx, msg, EscrowAllowListPermission); err != nil {
		return nil, err
	}
	return k.devshardUnit().SettleDevshardEscrow(goCtx, msg)
}
