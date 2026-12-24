package keeper

import (
	"context"

	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) AddParticipantsToAllowList(goCtx context.Context, msg *types.MsgAddParticipantsToAllowList) (*types.MsgAddParticipantsToAllowListResponse, error) {
	if err := k.CheckPermission(goCtx, msg, GovernancePermission); err != nil {
		return nil, err
	}
	return k.opsUnit().AddParticipantsToAllowList(goCtx, msg)
}
