package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RegisterIbcTokenMetadata(goCtx context.Context, msg *types.MsgRegisterIbcTokenMetadata) (*types.MsgRegisterIbcTokenMetadataResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RegisterIbcTokenMetadata(goCtx, msg)
}
