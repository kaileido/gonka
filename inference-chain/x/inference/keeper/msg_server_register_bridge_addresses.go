package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RegisterBridgeAddresses(goCtx context.Context, msg *types.MsgRegisterBridgeAddresses) (*types.MsgRegisterBridgeAddressesResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RegisterBridgeAddresses(goCtx, msg)
}
