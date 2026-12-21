package bridge

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) RegisterWrappedTokenContract(goCtx context.Context, req *types.MsgRegisterWrappedTokenContract) (*types.MsgRegisterWrappedTokenContractResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := k.SetWrappedTokenCodeID(ctx, req.CodeId); err != nil {
		return nil, err
	}
	return &types.MsgRegisterWrappedTokenContractResponse{}, nil
}
