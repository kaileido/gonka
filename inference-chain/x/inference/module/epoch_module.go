package inference

import (
	"github.com/productscience/inference/x/inference/keeper"
	"github.com/productscience/inference/x/inference/types"
)

// Module runs the epoch stage machine and the PoC logic it drives.
type Module struct {
	keeper        keeper.Keeper
	accountKeeper types.AccountKeeper
}

// NewModule returns the epoch module over the keeper and the account keeper.
func NewModule(k keeper.Keeper, accountKeeper types.AccountKeeper) Module {
	return Module{keeper: k, accountKeeper: accountKeeper}
}
