package devshard

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) DeleteDevshardApprovedVersion(goCtx context.Context, msg *types.MsgDeleteDevshardApprovedVersion) (*types.MsgDeleteDevshardApprovedVersionResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if !k.HasApprovedVersion(ctx, msg.Name) {
		return nil, types.ErrApprovedVersionNotFound
	}
	if err := k.DeleteApprovedVersion(ctx, msg.Name); err != nil {
		return nil, err
	}
	return &types.MsgDeleteDevshardApprovedVersionResponse{}, nil
}
