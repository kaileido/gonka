package inference

func (am AppModule) epochModule() Module {
	return NewModule(am.keeper, am.accountKeeper)
}
