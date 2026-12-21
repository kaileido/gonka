package keeper

import "github.com/productscience/inference/x/inference/poc"

// pocUnit builds the poc unit over this keeper's collections; building it reads no store.
func (k Keeper) pocUnit() poc.Keeper {
	return poc.Keeper{
		Host:                             &k,
		BankKeeper:                       k.BankKeeper,
		AccountKeeper:                    k.AccountKeeper,
		PoCBatches:                       k.PoCBatches,
		PoCValidations:                   k.PoCValidations,
		PoCValidationsV2:                 k.PoCValidationsV2,
		PoCV2StoreCommits:                k.PoCV2StoreCommits,
		MLNodeWeightDistributions:        k.MLNodeWeightDistributions,
		ConfirmationPoCEvents:            k.ConfirmationPoCEvents,
		ActiveConfirmationPoCEventItem:   k.ActiveConfirmationPoCEventItem,
		PocV2EnabledEpoch:                k.PocV2EnabledEpoch,
		LatestPocStageRecipe:             k.LatestPocStageRecipe,
		RetainedPocStageRecipe:           k.RetainedPocStageRecipe,
		PoCValidationSnapshots:           k.PoCValidationSnapshots,
		PoCDelegations:                   k.PoCDelegations,
		PoCRefusals:                      k.PoCRefusals,
		PoCDirectIntents:                 k.PoCDirectIntents,
		DelegationSnapshot:               k.DelegationSnapshot,
		BootstrapDelegationSnapshot:      k.BootstrapDelegationSnapshot,
		DelegationRewardTransferSnapshot: k.DelegationRewardTransferSnapshot,
		PoCChallenges:                    k.PoCChallenges,
		PoCChallengeCommits:              k.PoCChallengeCommits,
		PoCChallengeValidations:          k.PoCChallengeValidations,
	}.WithLogger(k.logger)
}
