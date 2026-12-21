package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) GovernanceCancelBridgeOperation(goCtx context.Context, msg *types.MsgGovernanceCancelBridgeOperation) (*types.MsgGovernanceCancelBridgeOperationResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().GovernanceCancelBridgeOperation(goCtx, msg)
}
