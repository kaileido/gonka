package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) ApproveBridgeTokenForTrading(goCtx context.Context, msg *types.MsgApproveBridgeTokenForTrading) (*types.MsgApproveBridgeTokenForTradingResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().ApproveBridgeTokenForTrading(goCtx, msg)
}
