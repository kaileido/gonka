package keeper

import "github.com/productscience/inference/x/inference/ops"

// opsUnit builds the ops unit over this keeper's collections; building it reads no store.
func (k Keeper) opsUnit() ops.Keeper {
	return ops.Keeper{
		Host:                          k,
		Staking:                       k.Staking,
		UpgradeKeeper:                 k.UpgradeKeeper,
		Participants:                  k.Participants,
		PartialUpgrades:               k.PartialUpgrades,
		ParticipantAllowListSet:       k.ParticipantAllowListSet,
		LastUpgradeHeightItem:         k.LastUpgradeHeightItem,
		MaintenanceReservations:       k.MaintenanceReservations,
		MaintenanceReservationCounter: k.MaintenanceReservationCounter,
		MaintenanceStates:             k.MaintenanceStates,
		MaintenanceTransitions:        k.MaintenanceTransitions,
		MaintenanceActiveIndex:        k.MaintenanceActiveIndex,
		MaintenanceScheduledIndex:     k.MaintenanceScheduledIndex,
	}
}
