package bridge

import (
	"context"
	"encoding/json"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/productscience/inference/x/inference/types"
)

func (k Keeper) MigrateAllWrappedTokens(goCtx context.Context, req *types.MsgMigrateAllWrappedTokens) (*types.MsgMigrateAllWrappedTokensResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)

	migrateMsg := json.RawMessage(req.MigrateMsgJson)
	if err := k.MigrateAllWrappedTokenContracts(ctx, req.NewCodeId, migrateMsg); err != nil {
		return nil, err
	}
	return &types.MsgMigrateAllWrappedTokensResponse{Attempted: 0}, nil
}
