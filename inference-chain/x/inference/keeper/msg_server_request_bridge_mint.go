package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RequestBridgeMint(goCtx context.Context, msg *types.MsgRequestBridgeMint) (*types.MsgRequestBridgeMintResponse, error) {
	if err := k.CheckPermission(goCtx, msg, AccountPermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RequestBridgeMint(goCtx, msg)
}
