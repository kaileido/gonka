package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

// ApproveIbcTokenForTrading approves an IBC token for trading in the liquidity pool
func (k msgServer) ApproveIbcTokenForTrading(goCtx context.Context, msg *types.MsgApproveIbcTokenForTrading) (*types.MsgApproveIbcTokenForTradingResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().ApproveIbcTokenForTrading(goCtx, msg)
}
