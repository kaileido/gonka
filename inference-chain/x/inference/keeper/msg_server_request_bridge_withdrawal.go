package keeper

import (
	"context"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	"github.com/productscience/inference/x/inference/types"
)

func (k msgServer) RequestBridgeWithdrawal(goCtx context.Context, msg *types.MsgRequestBridgeWithdrawal) (*types.MsgRequestBridgeWithdrawalResponse, error) {
	if err := k.CheckPermission(goCtx, msg, ContractPermission); err != nil {
		return nil, err
	}
	return k.bridgeUnit().RequestBridgeWithdrawal(goCtx, msg)
}

// Helper function to get wasm keeper
func (k msgServer) getWasmKeeper() wasmkeeper.Keeper {
	return k.Keeper.GetWasmKeeper()
}
