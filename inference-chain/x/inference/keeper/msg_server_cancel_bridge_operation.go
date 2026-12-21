package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) CancelBridgeOperation(goCtx context.Context, msg *types.MsgCancelBridgeOperation) (*types.MsgCancelBridgeOperationResponse, error) {
	if err := k.CheckPermission(goCtx, msg, AccountPermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().CancelBridgeOperation(goCtx, msg)
}
