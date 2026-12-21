//go:build !upgraded

package app

import (
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v11/modules/apps/transfer/types"
	ibcexported "github.com/cosmos/ibc-go/v11/modules/core/exported"
	"github.com/productscience/inference/app/upgrades/v0_2_17"
	"github.com/productscience/inference/app/upgrades/v0_2_18"
	inferencetypes "github.com/productscience/inference/x/inference/types"
)

func (app *App) setupUpgradeHandlers() {
	app.Logger().Info("Setting up upgrade handlers")
	upgradeInfo, err := app.UpgradeKeeper.ReadUpgradeInfoFromDisk()
	if err != nil {
		app.Logger().Error("Failed to read upgrade info from disk", "error", err)
		return
	}
	app.Logger().Info("Applying upgrade", "upgradeInfo", upgradeInfo)
	if upgradeInfo.Name == v0_2_18.UpgradeName {
		app.SetStoreLoader(upgradetypes.UpgradeStoreLoader(upgradeInfo.Height, v0_2_18.RemovedModuleStores()))
	}

	app.setTrackedUpgradeHandler(v0_2_17.UpgradeName, v0_2_17.CreateUpgradeHandler(app.ModuleManager, app.Configurator(), app.InferenceKeeper, app.BlsKeeper, app.CircuitBreakerKeeper.DisableList, app.ICAHostKeeper))
	app.setTrackedUpgradeHandler(v0_2_18.UpgradeName, v0_2_18.CreateUpgradeHandler(
		app.ModuleManager,
		app.Configurator(),
		app.InferenceKeeper,
		app.IBCKeeper.ChannelKeeper,
		runtime.NewKVStoreService(app.GetKey(ibcexported.StoreKey)),
		runtime.NewKVStoreService(app.GetKey(ibctransfertypes.StoreKey)),
		app.BankKeeper,
		app.DistrKeeper,
		app.InferenceKeeper,
	))
}

func (app *App) registerMigrations() {
	// Consensus version 16: the warm-key log. Only read grants from the
	// selected participants, including an upcoming set already formed.
	app.Configurator().RegisterMigration(inferencetypes.ModuleName, 15, func(ctx sdk.Context) error {
		_, err := app.InferenceKeeper.SeedWarmKeyLog(ctx)
		return err
	})
}
