package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RemoveParticipantsFromAllowList(goCtx context.Context, msg *types.MsgRemoveParticipantsFromAllowList) (*types.MsgRemoveParticipantsFromAllowListResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.opsUnit().RemoveParticipantsFromAllowList(goCtx, msg)
}
