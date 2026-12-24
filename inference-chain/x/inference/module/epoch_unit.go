package inference

import "github.com/productscience/inference/x/inference/epoch"

func (am AppModule) epochModule() epoch.Module {
	return epoch.NewModule(am.keeper, am.accountKeeper)
}
