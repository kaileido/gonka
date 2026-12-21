package inference

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	blstypes "github.com/productscience/inference/x/bls/types"
	"github.com/productscience/inference/x/inference/types"
)

// initiateBLSKeyGeneration calls the BLS module to start DKG for the new epoch
func (am Module) InitiateBLSKeyGeneration(ctx context.Context, epochID uint64, activeParticipants []*types.ActiveParticipant) {
	if len(activeParticipants) == 0 {
		am.LogWarn("No active participants for BLS key generation", types.EpochGroup, "epochID", epochID)
		return
	}

	// Convert ActiveParticipants to ParticipantWithWeightAndKey format expected by BLS module
	finalizedParticipants := make([]blstypes.ParticipantWithWeightAndKey, 0, len(activeParticipants))

	// BLS threshold signing is a trust weight, so it uses CapWeight (capped at the
	// participant's previous-epoch confirmed weight) rather than the real Weight.
	trustWeights := resolveTrustWeights(activeParticipants, true)
	totalWeight := int64(0)
	for _, p := range activeParticipants {
		totalWeight += trustWeights[p.Index]
	}

	if totalWeight == 0 {
		am.LogError("Total weight is zero, cannot initiate BLS key generation", types.EpochGroup, "epochID", epochID)
		return
	}

	// Fetch BLS params to compute maximum allowed warm keys per participant
	blsParams, err := am.keeper.BlsKeeper.GetParams(ctx)
	var maxAdditionalKeys int
	if err != nil || blsParams.ITotalSlots == 0 {
		am.LogError("Failed to get BLS params or ITotalSlots is zero, defaulting to minimal allowed keys", types.EpochGroup, "epochID", epochID, "error", err)
		maxAdditionalKeys = 0
	} else {
		// Cap keys so that slotCount * (1 + additionalKeys) <= MaxEncryptedSharesPerParticipantCount.
		// Since slotCount can be at most ITotalSlots, dividing the max limit by ITotalSlots gives
		// the safe upper bound per slot.
		maxKeysPerSlot := blstypes.MaxEncryptedSharesPerParticipantCount / int(blsParams.ITotalSlots)
		maxAdditionalKeys = maxKeysPerSlot - 1
		if maxAdditionalKeys < 0 {
			maxAdditionalKeys = 0 // Paranoia fallback
		}
	}

	sdkCtx := sdk.UnwrapSDKContext(ctx)
	eligibleParticipants := make([]*types.ActiveParticipant, 0, len(activeParticipants))
	for _, ap := range activeParticipants {
		accAddr, err := sdk.AccAddressFromBech32(ap.Index)
		if err != nil {
			am.LogError("Failed to parse participant address for BLS key generation", types.EpochGroup, "participantAddress", ap.Index, "epochID", epochID, "error", err)
			continue
		}

		account := am.accountKeeper.GetAccount(sdkCtx, accAddr)
		if account == nil {
			am.LogError("Account not found for BLS participant", types.EpochGroup, "participantAddress", ap.Index, "epochID", epochID)
			continue
		}

		pubKey := account.GetPubKey()
		if pubKey == nil {
			am.LogError("Public key not found for BLS participant account", types.EpochGroup, "participantAddress", ap.Index, "epochID", epochID)
			continue
		}

		secpPubKey, ok := pubKey.(*secp256k1.PubKey)
		if !ok || secpPubKey == nil {
			am.LogError("Participant account public key is not secp256k1 for BLS", types.EpochGroup, "participantAddress", ap.Index, "keyType", pubKey.Type(), "epochID", epochID)
			continue
		}
		pubKeyBytes := secpPubKey.Bytes()
		if len(pubKeyBytes) == 0 {
			am.LogError("Participant secp256k1 public key bytes are empty for BLS", types.EpochGroup, "participantAddress", ap.Index, "epochID", epochID)
			continue
		}
		if err := blstypes.ValidateCompressedSecp256k1PubKey(pubKeyBytes); err != nil {
			am.LogError("Participant secp256k1 public key is invalid for BLS", types.EpochGroup, "participantAddress", ap.Index, "epochID", epochID, "error", err)
			continue
		}
		primaryPubKey := append([]byte(nil), pubKeyBytes...)
		additionalPubKeys := am.collectAdditionalBLSParticipantPubKeys(ctx, ap.Index, primaryPubKey, maxAdditionalKeys)

		blsParticipant := blstypes.ParticipantWithWeightAndKey{
			Address:                    ap.Index,
			PercentageWeight:           math.LegacyZeroDec(),
			Secp256k1PublicKey:         primaryPubKey,
			AllowedSecp256k1PublicKeys: additionalPubKeys,
		}
		finalizedParticipants = append(finalizedParticipants, blsParticipant)
		eligibleParticipants = append(eligibleParticipants, ap)
	}

	if len(finalizedParticipants) == 0 {
		am.LogError("No valid participants after conversion for BLS key generation", types.EpochGroup, "epochID", epochID)
		return
	}

	// Evaluate guardian protection against the complete trust vector, then apply
	// the target BLS reservation after invalid participants have been removed.
	adjustedPercentages := applyBLSGuardianSlotReservation(ctx, am.keeper, activeParticipants, eligibleParticipants)
	eligibleTotalWeight := int64(0)
	for _, participant := range eligibleParticipants {
		eligibleTotalWeight += trustWeights[participant.Index]
	}
	if adjustedPercentages == nil && eligibleTotalWeight <= 0 {
		am.LogError("No positive trust weight after filtering BLS participants", types.EpochGroup, "epochID", epochID)
		return
	}

	for i, participant := range eligibleParticipants {
		percentage, adjusted := adjustedPercentages[participant.Index]
		if !adjusted {
			percentage = math.LegacyNewDec(trustWeights[participant.Index]).
				Quo(math.LegacyNewDec(totalWeight)).
				Mul(math.LegacyNewDec(100))
		}
		finalizedParticipants[i].PercentageWeight = percentage

		am.LogInfo("Prepared participant for BLS key generation using AccountKeeper PubKey", types.EpochGroup,
			"participant", participant.Index,
			"weight", participant.Weight,
			"trustWeight", trustWeights[participant.Index],
			"percentage", percentage.String(),
			"epochID", epochID,
			"keyLength", len(finalizedParticipants[i].Secp256k1PublicKey),
			"additionalKeyCount", len(finalizedParticipants[i].AllowedSecp256k1PublicKeys))
	}

	// Call the BLS module to initiate key generation
	err = am.keeper.BlsKeeper.InitiateKeyGenerationForEpoch(sdkCtx, epochID, finalizedParticipants)
	if err != nil {
		am.LogError("Failed to initiate BLS key generation", types.EpochGroup, "epochID", epochID, "error", err.Error())
		return
	}

	am.LogInfo("Successfully initiated BLS key generation", types.EpochGroup,
		"epochID", epochID,
		"participantCount", len(finalizedParticipants))
}

func (am Module) collectAdditionalBLSParticipantPubKeys(ctx context.Context, participantAddress string, primaryPubKey []byte, maxAdditionalKeys int) [][]byte {
	const blsDealerPartMsgTypeURL = "/inference.bls.MsgSubmitDealerPart"

	resp, err := am.keeper.GranteesByMessageType(ctx, &types.QueryGranteesByMessageTypeRequest{
		GranterAddress: participantAddress,
		MessageTypeUrl: blsDealerPartMsgTypeURL,
	})
	if err != nil {
		am.LogWarn("Failed to query BLS grantee keys, falling back to primary key only", types.EpochGroup,
			"participant", participantAddress,
			"messageType", blsDealerPartMsgTypeURL,
			"error", err)
		return nil
	}

	seen := make(map[string]struct{}, len(resp.Grantees))
	additionalPubKeys := make([][]byte, 0, len(resp.Grantees))
	for _, grantee := range resp.Grantees {
		if grantee == nil || grantee.PubKey == "" {
			continue
		}

		pubKeyBytes, err := base64.StdEncoding.DecodeString(grantee.PubKey)
		if err != nil {
			am.LogWarn("Skipping invalid grantee public key encoding for BLS snapshot", types.EpochGroup,
				"participant", participantAddress,
				"grantee", grantee.Address,
				"error", err)
			continue
		}
		if err := blstypes.ValidateCompressedSecp256k1PubKey(pubKeyBytes); err != nil {
			am.LogWarn("Skipping invalid grantee secp256k1 public key for BLS snapshot", types.EpochGroup,
				"participant", participantAddress,
				"grantee", grantee.Address,
				"error", err)
			continue
		}
		if bytes.Equal(pubKeyBytes, primaryPubKey) {
			continue
		}

		keyID := string(pubKeyBytes)
		if _, exists := seen[keyID]; exists {
			continue
		}
		seen[keyID] = struct{}{}
		additionalPubKeys = append(additionalPubKeys, append([]byte(nil), pubKeyBytes...))
	}

	// Keep deterministic key ordering so ciphertext index mapping stays aligned across chain and DAPI
	slices.SortFunc(additionalPubKeys, func(a, b []byte) int {
		return bytes.Compare(a, b)
	})

	if len(additionalPubKeys) > maxAdditionalKeys {
		am.LogWarn("Pruning excess additional BLS participant public keys", types.EpochGroup,
			"participant", participantAddress,
			"found", len(additionalPubKeys),
			"max_allowed", maxAdditionalKeys)
		additionalPubKeys = additionalPubKeys[:maxAdditionalKeys]
	}

	return additionalPubKeys
}
