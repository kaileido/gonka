package keeper

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	blst "github.com/supranational/blst/bindings/go"

	"github.com/productscience/inference/x/bls/types"
)

// DetermineValidDealersWithConsensus determines which dealers are valid under weighted slot quorum
func (k Keeper) DetermineValidDealersWithConsensus(ctx sdk.Context, epochBLSData *types.EpochBLSData) ([]bool, error) {
	quorumSlots, err := k.dkgQuorumSlots(ctx)
	if err != nil {
		return nil, err
	}
	return k.determineValidDealersWithConsensus(epochBLSData, nil, quorumSlots)
}

// determineValidDealersWithConsensus determines valid dealers with optional per-dealer verifier exclusions.
func (k Keeper) determineValidDealersWithConsensus(epochBLSData *types.EpochBLSData, excludedVerifiersByDealer map[int]map[int]struct{}, quorumSlots func(totalSlots uint64) (uint64, error)) ([]bool, error) {
	if quorumSlots == nil {
		return nil, fmt.Errorf("dkg quorum params are not set")
	}
	participantCount := len(epochBLSData.Participants)
	if participantCount == 0 {
		return nil, fmt.Errorf("no participants found for epoch %d", epochBLSData.EpochId)
	}

	validDealers := make([]bool, participantCount)
	totalSlots := uint64(epochBLSData.ITotalSlots)

	for dealerIndex := 0; dealerIndex < participantCount; dealerIndex++ {
		excludedVerifiers := map[int]struct{}(nil)
		if excludedVerifiersByDealer != nil {
			excludedVerifiers = excludedVerifiersByDealer[dealerIndex]
		}

		effectiveTotalSlots := totalSlots
		if len(excludedVerifiers) > 0 {
			var excludedSlots uint64
			for verifierIndex := range excludedVerifiers {
				if verifierIndex < 0 || verifierIndex >= participantCount {
					continue
				}
				participant := epochBLSData.Participants[verifierIndex]
				if participant.SlotEndIndex < participant.SlotStartIndex {
					return nil, fmt.Errorf("invalid slot range for participant %d in epoch %d", verifierIndex, epochBLSData.EpochId)
				}
				excludedSlots += uint64(participant.SlotEndIndex-participant.SlotStartIndex) + 1
			}
			if excludedSlots >= effectiveTotalSlots {
				effectiveTotalSlots = 0
			} else {
				effectiveTotalSlots -= excludedSlots
			}
		}
		requiredDealerSlots, err := quorumSlots(effectiveTotalSlots)
		if err != nil {
			return nil, err
		}

		dealerParticipant := epochBLSData.Participants[dealerIndex]
		if dealerParticipant.SlotEndIndex < dealerParticipant.SlotStartIndex {
			return nil, fmt.Errorf("invalid slot range for dealer %d in epoch %d", dealerIndex, epochBLSData.EpochId)
		}
		dealerOwnSlots := uint64(dealerParticipant.SlotEndIndex-dealerParticipant.SlotStartIndex) + 1

		var validVotingSlots uint64
		// Implicitly, the dealer considers its own parts valid
		validVotingSlots = dealerOwnSlots

		for verifierIndex, verification := range epochBLSData.VerificationSubmissions {
			if verification == nil || len(verification.DealerValidity) == 0 {
				continue
			}
			if verifierIndex >= participantCount {
				continue
			}
			if excludedVerifiers != nil {
				if _, excluded := excludedVerifiers[verifierIndex]; excluded {
					continue
				}
			}
			if verifierIndex == dealerIndex {
				continue
			}
			if dealerIndex >= len(verification.DealerValidity) || !verification.DealerValidity[dealerIndex] {
				continue
			}

			participant := epochBLSData.Participants[verifierIndex]
			if participant.SlotEndIndex < participant.SlotStartIndex {
				return nil, fmt.Errorf("invalid slot range for participant %d in epoch %d", verifierIndex, epochBLSData.EpochId)
			}
			verifierSlots := uint64(participant.SlotEndIndex-participant.SlotStartIndex) + 1
			validVotingSlots += verifierSlots
		}

		dealerIsValid := effectiveTotalSlots > 0 && validVotingSlots >= requiredDealerSlots
		dealerSubmittedParts := dealerIndex < len(epochBLSData.DealerParts) &&
			epochBLSData.DealerParts[dealerIndex] != nil &&
			epochBLSData.DealerParts[dealerIndex].DealerAddress != "" &&
			len(epochBLSData.DealerParts[dealerIndex].Commitments) > 0

		validDealers[dealerIndex] = dealerIsValid && dealerSubmittedParts
	}

	return validDealers, nil
}

func sumDealerSlots(participants []types.BLSParticipantInfo, validDealers []bool) uint32 {
	var totalSlots uint32
	for i, participant := range participants {
		if i < len(validDealers) && validDealers[i] {
			totalSlots += participant.SlotEndIndex - participant.SlotStartIndex + 1
		}
	}
	return totalSlots
}

func countTrueBooleans(values []bool) int {
	count := 0
	for _, v := range values {
		if v {
			count++
		}
	}
	return count
}

// ComputeGroupPublicKey aggregates the C_k0 commitments from valid dealers to form the group public key
func (k Keeper) ComputeGroupPublicKey(epochBLSData *types.EpochBLSData, validDealers []bool) ([]byte, error) {
	// Count valid dealers
	validDealerCount := 0
	for _, isValid := range validDealers {
		if isValid {
			validDealerCount++
		}
	}

	if validDealerCount == 0 {
		return nil, fmt.Errorf("no valid dealers found for epoch %d", epochBLSData.EpochId)
	}

	k.Logger().Info("Starting group public key computation",
		"epochId", epochBLSData.EpochId,
		"validDealersCount", validDealerCount)

	// Collect C_k0 commitments from valid dealers
	commitmentsToAggregate := make([][]byte, 0, validDealerCount)
	for dealerIndex, dealerIsValid := range validDealers {
		if !dealerIsValid {
			continue
		}

		if dealerIndex >= len(epochBLSData.DealerParts) {
			k.Logger().Warn("Invalid dealer index", "dealerIndex", dealerIndex, "totalDealers", len(epochBLSData.DealerParts))
			continue
		}

		dealerPart := epochBLSData.DealerParts[dealerIndex]
		if dealerPart == nil || len(dealerPart.Commitments) == 0 {
			k.Logger().Warn("No commitments found for dealer", "dealerIndex", dealerIndex)
			continue
		}

		commitmentsToAggregate = append(commitmentsToAggregate, dealerPart.Commitments[0])
	}

	if len(commitmentsToAggregate) == 0 {
		return nil, fmt.Errorf("no dealer commitments available to compute group public key for epoch %d", epochBLSData.EpochId)
	}

	// Use helper function to aggregate commitments
	groupPublicKeyBytes, err := k.aggregateG2PointsBlst(commitmentsToAggregate)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate commitments: %w", err)
	}
	groupPublicKey := new(blst.P2Affine).Uncompress(groupPublicKeyBytes)
	if groupPublicKey == nil || !groupPublicKey.KeyValidate() {
		return nil, fmt.Errorf("aggregated group public key is invalid or identity")
	}

	k.Logger().Info("Completed group public key computation",
		"epochId", epochBLSData.EpochId,
		"validDealersCount", validDealerCount,
		"groupPublicKeySize", len(groupPublicKeyBytes))

	return groupPublicKeyBytes, nil
}
