package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RegisterBridgeKeyLink(goCtx context.Context, msg *types.MsgRegisterBridgeKeyLink) (*types.MsgRegisterBridgeKeyLinkResponse, error) {
	if err := k.CheckPermission(goCtx, msg, AccountPermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RegisterBridgeKeyLink(goCtx, msg)
}
