package epoch

import (
	"context"

	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/productscience/inference/x/inference/calculations"
	"github.com/productscience/inference/x/inference/epochgroup"
	"github.com/productscience/inference/x/inference/types"
	"github.com/shopspring/decimal"
)

func (am Module) addEpochMembers(ctx context.Context, upcomingEg *epochgroup.EpochGroup, activeParticipants []*types.ActiveParticipant) {
	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("addEpochMembers: Unable to get params", types.EpochGroup, "error", err.Error())
		return
	}
	validationParams := params.ValidationParams
	scales := upcomingEg.GroupData.ConfirmationWeightScales
	coefficients := types.ConfirmationWeightCoefficients(scales)

	for _, p := range activeParticipants {
		reputation, err := am.calculateParticipantReputation(ctx, p, validationParams)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to calculate participant reputation", types.EpochGroup, "error", err.Error())
			reputation = 0
		}
		if p.Seed == nil {
			am.LogError("onSetNewValidatorsStage: addEpochMembers. ILLEGAL STATE. Participant seed is nil. Skipping this participant", types.EpochGroup,
				"participantIndex", p.Index)
			continue
		}

		// Confirmation events can only lower ConfirmationWeight via min-take, never raise it.
		initialConfirmationWeight := types.ConfirmationWeightOfParticipantWithCoefficients(p, coefficients)
		member := epochgroup.NewEpochMemberFromActiveParticipant(p, reputation, initialConfirmationWeight)
		err = upcomingEg.AddMember(ctx, member)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to add member", types.EpochGroup, "error", err.Error())
			continue
		}
	}
}

func (am Module) computePrice(ctx context.Context, upcomingEpoch types.Epoch, upcomingEg *epochgroup.EpochGroup) (uint64, error) {
	var defaultPrice int64
	if upcomingEpoch.Index > 1 {
		currentEg, err := am.keeper.GetCurrentEpochGroup(ctx)
		if err != nil {
			am.LogError("onSetNewValidatorsStage: Unable to get current epoch group", types.EpochGroup, "error", err.Error())
			return 0, err
		}
		defaultPrice = currentEg.GroupData.UnitOfComputePrice
	} else {
		params, err := am.keeper.GetParams(ctx)
		if err != nil {
			am.LogError("computePrice: Unable to get params", types.Pricing, "error", err.Error())
			return 0, err
		}
		defaultPrice = params.EpochParams.DefaultUnitOfComputePrice
	}

	proposals, err := am.keeper.AllUnitOfComputePriceProposals(ctx)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: Unable to get all unit of compute price proposals", types.Pricing, "error", err.Error())
		return 0, err
	}

	am.LogInfo("onSetNewValidatorsStage: unitOfCompute: retrieved proposals", types.Pricing, "len(proposals)", len(proposals))

	medianProposal, err := upcomingEg.ComputeUnitOfComputePrice(ctx, proposals, uint64(defaultPrice))
	am.LogInfo("onSetNewValidatorsStage: unitOfCompute: ", types.Pricing, "medianProposal", medianProposal)
	if err != nil {
		am.LogError("onSetNewValidatorsStage: unitOfCompute: onSetNewValidatorsStage: Unable to compute unit of compute price", types.Pricing, "error", err.Error())
		return 0, err
	}

	return medianProposal, nil
}

func (am Module) calculateParticipantReputation(ctx context.Context, p *types.ActiveParticipant, params *types.ValidationParams) (int64, error) {
	summaries := am.keeper.GetEpochPerformanceSummariesByParticipant(ctx, p.Index)

	reputationContext := calculations.ReputationContext{
		EpochCount:           int64(len(summaries)),
		EpochMissPercentages: make([]decimal.Decimal, len(summaries)),
		ValidationParams:     params,
	}

	for i, summary := range summaries {
		inferenceCount := decimal.NewFromInt(int64(summary.InferenceCount))
		if inferenceCount.IsZero() {
			reputationContext.EpochMissPercentages[i] = decimal.Zero
			continue
		}

		missed := decimal.NewFromInt(int64(summary.MissedRequests))
		reputationMetric := missed.Div(inferenceCount)
		reputationContext.EpochMissPercentages[i] = reputationMetric
	}

	reputation := calculations.CalculateReputation(&reputationContext)
	am.LogInfo("ReputationCalculated", types.EpochGroup, "participantIndex", p.Index, "reputation", reputation)

	return reputation, nil
}

func (am Module) moveUpcomingToEffectiveGroup(ctx context.Context, blockHeight int64, unitOfComputePrice uint64) {
	newEpochIndex, found := am.keeper.GetUpcomingEpochIndex(ctx)
	if !found {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get upcoming epoch group id", types.EpochGroup, "blockHeight", blockHeight)
		return
	}

	previousEpochIndex, found := am.keeper.GetEffectiveEpochIndex(ctx)
	if !found {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get upcoming epoch group id", types.EpochGroup, "blockHeight", blockHeight)
		return
	}

	am.LogInfo("NewEpochGroup", types.EpochGroup, "blockHeight", blockHeight, "newEpochIndex", newEpochIndex)
	newGroupData, found := am.keeper.GetEpochGroupData(ctx, newEpochIndex, "")
	if !found {
		am.LogWarn("NewEpochGroupDataNotFound", types.EpochGroup, "blockHeight", blockHeight, "newEpochIndex", newEpochIndex)
		return
	}
	previousGroupData, found := am.keeper.GetEpochGroupData(ctx, previousEpochIndex, "")
	if !found {
		am.LogWarn("PreviousEpochGroupDataNotFound", types.EpochGroup, "blockHeight", blockHeight, "previousEpochIndex", previousEpochIndex)
		return
	}
	params, err := am.keeper.GetParams(ctx)
	if err != nil {
		am.LogError("MoveUpcomingToEffectiveGroup: Unable to get params", types.EpochGroup, "blockHeight", blockHeight, "error", err.Error())
		return
	}
	newGroupData.EffectiveBlockHeight = blockHeight
	newGroupData.UnitOfComputePrice = int64(unitOfComputePrice)
	newGroupData.PreviousEpochRequests = previousGroupData.NumberOfRequests
	newGroupData.ValidationParams = params.ValidationParams

	previousGroupData.LastBlockHeight = blockHeight - 1

	am.keeper.SetEpochGroupData(ctx, newGroupData)
	am.keeper.SetEpochGroupData(ctx, previousGroupData)

	// Set all current ActiveParticipants as ParticipantStatus_ACTIVE
	activeParticipants, found := am.keeper.GetActiveParticipants(ctx, newEpochIndex)
	if !found {
		am.LogError("Unable to get active participants", types.EpochGroup, "epochIndex", newEpochIndex)
		return
	}
	ids := make([]string, len(activeParticipants.Participants))
	for i, participant := range activeParticipants.Participants {
		ids[i] = participant.Index
	}
	participants := am.keeper.GetParticipants(ctx, ids)

	am.LogInfo("Setting participants to active", types.EpochGroup, "len(participants)", len(participants))
	for _, participant := range participants {
		participant.Status = types.ParticipantStatus_ACTIVE
		participant.ConsecutiveInvalidInferences = 0
		err := am.keeper.SetParticipant(ctx, participant)
		if err != nil {
			am.LogError("Unable to set participant to active", types.EpochGroup, "participantIndex", participant.Index, "error", err.Error())
			continue
		}
	}

	// At this point, clear all active invalidations in case of any hanging invalidations
	err = am.keeper.ActiveInvalidations.Clear(ctx, nil)
	if err != nil {
		am.LogError("Unable to clear active invalidations", types.EpochGroup, "error", err.Error())
	}
}

// applyEpochPowerCapping applies universal power capping to activeParticipants after ComputeNewWeights
// This system is applied universally regardless of network maturity
func (am Module) applyEpochPowerCapping(ctx context.Context, activeParticipants []*types.ActiveParticipant) []*types.ActiveParticipant {
	// Apply universal power capping
	result := ApplyPowerCapping(ctx, am.keeper, activeParticipants)

	// Log capping application results
	originalTotal := int64(0)
	for _, participant := range activeParticipants {
		originalTotal += participant.Weight
	}

	if result.WasCapped {
		am.LogInfo("Universal power capping applied to epoch powers", types.PoC,
			"originalTotalPower", originalTotal,
			"cappedTotalPower", result.TotalPower,
			"participantCount", len(activeParticipants))
	} else {
		am.LogInfo("Universal power capping evaluated but not applied to epoch powers", types.PoC,
			"totalPower", originalTotal,
			"participantCount", len(activeParticipants),
			"reason", "no participant exceeded 30% limit")
	}

	return result.CappedParticipants
}

// hasPositiveComputePower reports whether at least one compute result carries
// positive power. SetComputeValidators filters non-positive entries and deletes
// validators missing from the results, so applying a set without any positive
// power would remove every validator.
func hasPositiveComputePower(computeResults []stakingkeeper.ComputeResult) bool {
	for _, cr := range computeResults {
		if cr.Power > 0 {
			return true
		}
	}
	return false
}

func positiveComputeResults(computeResults []stakingkeeper.ComputeResult) []stakingkeeper.ComputeResult {
	positive := make([]stakingkeeper.ComputeResult, 0, len(computeResults))
	for _, result := range computeResults {
		if result.Power > 0 {
			positive = append(positive, result)
		}
	}
	return positive
}

// applyEarlyNetworkProtection applies genesis guardian enhancement to compute results before validator set updates
// This system only applies when network is immature (below maturity threshold)
func (am Module) applyEarlyNetworkProtection(ctx context.Context, computeResults []stakingkeeper.ComputeResult) []stakingkeeper.ComputeResult {
	// Apply genesis guardian enhancement (only when network immature)
	result := ApplyGenesisGuardianEnhancement(ctx, am.keeper, computeResults)

	// Log enhancement application results
	originalTotal := int64(0)
	for _, cr := range computeResults {
		originalTotal += cr.Power
	}

	if result.WasEnhanced {
		genesisGuardianAddresses := am.keeper.GetGenesisGuardianAddresses(ctx)

		// Count enhanced guardians and calculate their individual powers
		enhancedGuardians := []string{}
		guardianPowers := []int64{}
		guardianAddressMap := make(map[string]bool)
		for _, address := range genesisGuardianAddresses {
			guardianAddressMap[address] = true
		}

		for _, cr := range result.ComputeResults {
			if guardianAddressMap[cr.OperatorAddress] {
				enhancedGuardians = append(enhancedGuardians, cr.OperatorAddress)
				guardianPowers = append(guardianPowers, cr.Power)
			}
		}

		am.LogInfo("Genesis guardian enhancement applied to staking powers", types.EpochGroup,
			"originalTotalPower", originalTotal,
			"enhancedTotalPower", result.TotalPower,
			"participantCount", len(computeResults),
			"guardianCount", len(enhancedGuardians),
			"enhancedGuardians", enhancedGuardians,
			"guardianPowers", guardianPowers)
	} else {
		genesisGuardianAddresses := am.keeper.GetGenesisGuardianAddresses(ctx)
		am.LogInfo("Genesis guardian enhancement evaluated but not applied to staking powers", types.EpochGroup,
			"totalPower", originalTotal,
			"participantCount", len(computeResults),
			"configuredGuardianCount", len(genesisGuardianAddresses),
			"reason", "network mature, insufficient participants, or no genesis guardians found")
	}

	return result.ComputeResults
}
