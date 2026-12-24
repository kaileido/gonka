package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

// RegisterLiquidityPool handles the registration of a singleton liquidity pool.
// This operation instantiates a new contract and registers it atomically.
// Only the authorized governance account can perform this registration.
func (k msgServer) RegisterLiquidityPool(goCtx context.Context, msg *types.MsgRegisterLiquidityPool) (*types.MsgRegisterLiquidityPoolResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RegisterLiquidityPool(goCtx, msg)
}
