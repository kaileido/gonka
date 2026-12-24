package keeper

import "github.com/productscience/inference/x/inference/devshard"

// devshardUnit builds the devshard unit over this keeper's collections; building it reads no store.
func (k Keeper) devshardUnit() devshard.Keeper {
	return devshard.Keeper{
		Host:                        k,
		BankKeeper:                  k.BankKeeper,
		BankView:                    k.BankView,
		AuthzKeeper:                 k.AuthzKeeper,
		ActiveParticipantsSet:       k.ActiveParticipantsSet,
		DevshardEscrows:             k.DevshardEscrows,
		DevshardEscrowCounter:       k.DevshardEscrowCounter,
		DevshardEscrowEpochCount:    k.DevshardEscrowEpochCount,
		DevshardHostEpochStatsMap:   k.DevshardHostEpochStatsMap,
		DevshardEscrowsByEpoch:      k.DevshardEscrowsByEpoch,
		DevshardApprovedVersionsMap: k.DevshardApprovedVersionsMap,
		DevshardVersionPoliciesMap:  k.DevshardVersionPoliciesMap,
	}
}
