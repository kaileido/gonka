package keeper

import "github.com/productscience/inference/x/inference/settle"

// settleUnit builds the settle unit over this keeper's collections; building it reads no store.
func (k Keeper) settleUnit() settle.Keeper {
	return settle.Keeper{
		Host:                      &k,
		BankKeeper:                k.BankKeeper,
		AccountKeeper:             k.AccountKeeper,
		SettleAmounts:             k.SettleAmounts,
		ModelCurrentPriceMap:      k.ModelCurrentPriceMap,
		ModelCapacityMap:          k.ModelCapacityMap,
		PruningState:              k.PruningState,
		Inferences:                k.Inferences,
		InferencesToPrune:         k.InferencesToPrune,
		EpochGroupValidationEntry: k.EpochGroupValidationEntry,
		PoCBatches:                k.PoCBatches,
		PoCValidations:            k.PoCValidations,
		PoCValidationsV2:          k.PoCValidationsV2,
		PoCV2StoreCommits:         k.PoCV2StoreCommits,
		MLNodeWeightDistributions: k.MLNodeWeightDistributions,
		PoCValidationSnapshots:    k.PoCValidationSnapshots,
		ClaimRecipientsByEpoch:    k.ClaimRecipientsByEpoch,
		DevshardEscrows:           k.DevshardEscrows,
		DevshardEscrowEpochCount:  k.DevshardEscrowEpochCount,
		DevshardEscrowsByEpoch:    k.DevshardEscrowsByEpoch,
		DevshardHostEpochStatsMap: k.DevshardHostEpochStatsMap,
		WorkOpenEpoch:             k.WorkOpenEpoch,
	}.WithStore(k.storeService, k.cdc)
}
