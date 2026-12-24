package keeper

import (
	"fmt"

	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	"github.com/productscience/inference/x/bls/types"
	blst "github.com/supranational/blst/bindings/go"
)

// computeParticipantPublicKeyBlst computes individual BLS public key for participant's slots using blst.
func (k Keeper) computeParticipantPublicKeyBlst(epochBLSData *types.EpochBLSData, slotIndices []uint32) ([]byte, error) {
	if len(slotIndices) == 0 {
		return new(blst.P2).ToAffine().Compress(), nil
	}

	points := make([]*blst.P2Affine, 0, len(slotIndices))
	for _, slotIndex := range slotIndices {
		if len(epochBLSData.SlotPublicKeys) <= int(slotIndex) {
			return nil, fmt.Errorf("precomputed slot public key missing for slot %d", slotIndex)
		}

		p := new(blst.P2Affine).Uncompress(epochBLSData.SlotPublicKeys[slotIndex])
		if p == nil {
			return nil, fmt.Errorf("failed to unmarshal precomputed slot public key %d with blst", slotIndex)
		}
		points = append(points, p)
	}

	// Efficiently add all points
	res := blst.P2AffinesAdd(points)
	return res.ToAffine().Compress(), nil
}

// PrecomputeSlotPublicKeysBlst precomputes public keys for all slots in the epoch using the blst library.
// This is an identical implementation to PrecomputeSlotPublicKeys but uses blst for higher performance MSM.
func (k Keeper) PrecomputeSlotPublicKeysBlst(epochBLSData *types.EpochBLSData) ([][]byte, error) {
	totalSlots := epochBLSData.ITotalSlots
	slotPublicKeys := make([][]byte, totalSlots)

	// Pre-unmarshal all valid dealer commitments once using blst
	type dealerCommitments struct {
		points []*blst.P2Affine
	}
	activeDealers := make([]dealerCommitments, 0)
	for dealerIdx, isValid := range epochBLSData.ValidDealers {
		if !isValid || dealerIdx >= len(epochBLSData.DealerParts) {
			continue
		}
		dealerPart := epochBLSData.DealerParts[dealerIdx]
		if dealerPart == nil || len(dealerPart.Commitments) == 0 {
			continue
		}

		points := make([]*blst.P2Affine, len(dealerPart.Commitments))
		for i, cb := range dealerPart.Commitments {
			p := new(blst.P2Affine).Uncompress(cb)
			if p == nil {
				return nil, fmt.Errorf("failed to unmarshal commitment %d for dealer %d with blst", i, dealerIdx)
			}
			points[i] = p
		}
		activeDealers = append(activeDealers, dealerCommitments{points: points})
	}

	if len(activeDealers) == 0 {
		return slotPublicKeys, nil
	}

	maxCoeffs := 0
	for _, dealer := range activeDealers {
		if len(dealer.points) > maxCoeffs {
			maxCoeffs = len(dealer.points)
		}
	}

	// 1. Pre-aggregate commitments across all dealers
	totalCommitmentsAffine := make([]*blst.P2Affine, maxCoeffs)
	for i := 0; i < maxCoeffs; i++ {
		pointsToAggregate := make([]*blst.P2Affine, 0)
		for _, dealer := range activeDealers {
			if i < len(dealer.points) {
				pointsToAggregate = append(pointsToAggregate, dealer.points[i])
			}
		}
		if len(pointsToAggregate) == 0 {
			// Identity point in G2
			totalCommitmentsAffine[i] = new(blst.P2).ToAffine()
		} else {
			totalCommitmentsAffine[i] = blst.P2AffinesAdd(pointsToAggregate).ToAffine()
		}
	}

	// 2. For each slot, compute aggregated public key using the total commitments
	for slotIndex := uint32(0); slotIndex < totalSlots; slotIndex++ {
		// Use gnark's fr for easy field math (powers), then convert to blst bytes
		var x fr.Element
		x.SetUint64(uint64(slotIndex + 1))

		var power fr.Element
		power.SetOne()

		scalars := make([]byte, len(totalCommitmentsAffine)*32)
		for i := 0; i < len(totalCommitmentsAffine); i++ {
			pBytes := power.Bytes()
			// gnark-crypto uses big-endian, blst expects little-endian for scalars
			for j := 0; j < 16; j++ {
				pBytes[j], pBytes[31-j] = pBytes[31-j], pBytes[j]
			}
			copy(scalars[i*32:(i+1)*32], pBytes[:])
			power.Mul(&power, &x)
		}

		// Perform MSM with blst
		// 255 bits for BLS12-381 scalar field
		aggregatedPubKeyP2 := blst.P2AffinesMult(totalCommitmentsAffine, scalars, 255)

		// An identity key is stored, not treated as an error. The owner of a
		// slot receives every dealer's share for it, so it can pick its own
		// polynomial to make the aggregate at that slot zero while its dealer
		// part passes every check. Failing here would let one slot owner fail
		// the whole DKG. verifyBLSPartialSignatureBlst rejects an identity
		// key, so the affected slot cannot produce an accepted signature.
		pkBytes := aggregatedPubKeyP2.ToAffine().Compress()
		slotPublicKeys[slotIndex] = pkBytes
	}

	return slotPublicKeys, nil
}

// verifyBLSPartialSignatureBlst verifies BLS partial signatures per-slot using the blst library.
func (k Keeper) verifyBLSPartialSignatureBlst(signature []byte, messageHash []byte, epochBLSData *types.EpochBLSData, slotIndices []uint32) bool {
	// Sanity: signature must be multiple of 48 and match slots length
	if len(signature)%48 != 0 {
		k.Logger().Error("Invalid signature payload length", "length", len(signature))
		return false
	}
	sigCount := len(signature) / 48
	if sigCount != len(slotIndices) {
		k.Logger().Error("Signature count mismatch", "sigCount", sigCount, "slots", len(slotIndices))
		return false
	}

	// Hash message to G1 using gnark-crypto implementation for consistency
	messageG1Gnark, err := k.hashToG1(messageHash)
	if err != nil {
		k.Logger().Error("Failed to hash message to G1", "error", err)
		return false
	}
	msgG1Bytes := messageG1Gnark.Bytes()
	messageG1Blst := new(blst.P1Affine).Uncompress(msgG1Bytes[:])
	if messageG1Blst == nil {
		k.Logger().Error("Failed to uncompress message G1 with blst")
		return false
	}

	// G2 generator in blst
	g2Gen := blst.P2Generator().ToAffine()

	// Verify each (slot, sig) pair independently
	for i, slotIndex := range slotIndices {
		start := i * 48
		end := start + 48
		sigBytes := signature[start:end]

		// Parse G1 signature with blst
		g1Signature := new(blst.P1Affine).Uncompress(sigBytes)
		if g1Signature == nil {
			k.Logger().Error("Failed to unmarshal per-slot G1 signature with blst", "slot", slotIndex)
			return false
		}
		// Full signature validation (subgroup check + reject infinity).
		if !g1Signature.SigValidate(true) {
			k.Logger().Error("Invalid per-slot G1 signature with blst (SigValidate failed)", "slot", slotIndex)
			return false
		}

		// Parse precomputed slot public key with blst
		if len(epochBLSData.SlotPublicKeys) <= int(slotIndex) {
			k.Logger().Error("Precomputed slot public key missing", "slot", slotIndex)
			return false
		}
		slotPubKey := new(blst.P2Affine).Uncompress(epochBLSData.SlotPublicKeys[slotIndex])
		if slotPubKey == nil {
			k.Logger().Error("Failed to unmarshal precomputed slot public key with blst", "slot", slotIndex)
			return false
		}
		// Public key validation (subgroup check + reject identity).
		if !slotPubKey.KeyValidate() {
			k.Logger().Error("Invalid precomputed slot public key with blst (KeyValidate failed)", "slot", slotIndex)
			return false
		}

		// Pairing check: e(signature, G2_generator) == e(messageG1, slotPubKey)
		// Combined Miller loop: e(signature, G2_generator) * e(messageG1, -slotPubKey) == 1
		// To negate a point, we subtract it from the identity point.
		negSlotPubKey := new(blst.P2).Sub(slotPubKey).ToAffine()

		// Perform pairing check
		ml := blst.Fp12MillerLoopN([]blst.P2Affine{*g2Gen, *negSlotPubKey}, []blst.P1Affine{*g1Signature, *messageG1Blst})
		ml.FinalExp()
		one := blst.Fp12One()
		if !ml.Equals(&one) {
			k.Logger().Error("Per-slot signature verification failed with blst", "slot", slotIndex)
			return false
		}
	}
	return true
}

// aggregateBLSPartialSignaturesBlst aggregates per-slot signatures into a single signature using Lagrange weights and blst.
func (k Keeper) aggregateBLSPartialSignaturesBlst(partialSignatures []types.PartialSignature) ([]byte, error) {
	if len(partialSignatures) == 0 {
		return nil, fmt.Errorf("no partial signatures to aggregate")
	}

	// Flatten per-slot signatures and require globally unique slot indices.
	type slotSig struct {
		slot uint32
		sig  *blst.P1Affine
	}
	var slotSigs []slotSig
	slotSeen := make(map[uint32]struct{})
	var uniqueSlots []uint32

	for i, ps := range partialSignatures {
		if len(ps.Signature)%48 != 0 {
			return nil, fmt.Errorf("invalid signature payload at index %d: length=%d", i, len(ps.Signature))
		}
		count := len(ps.Signature) / 48
		if count != len(ps.SlotIndices) {
			return nil, fmt.Errorf("signature count mismatch at index %d: sigs=%d slots=%d", i, count, len(ps.SlotIndices))
		}
		for j := 0; j < count; j++ {
			slot := ps.SlotIndices[j]
			if _, ok := slotSeen[slot]; ok {
				return nil, fmt.Errorf("duplicate slot index in aggregation input: slot=%d", slot)
			}
			slotSeen[slot] = struct{}{}
			uniqueSlots = append(uniqueSlots, slot)

			start := j * 48
			end := start + 48
			g1 := new(blst.P1Affine).Uncompress(ps.Signature[start:end])
			if g1 == nil {
				return nil, fmt.Errorf("failed to uncompress signature at batch %d item %d with blst", i, j)
			}
			// Full signature validation (subgroup check + reject infinity).
			if !g1.SigValidate(true) {
				return nil, fmt.Errorf("invalid signature at batch %d item %d (SigValidate failed)", i, j)
			}
			slotSigs = append(slotSigs, slotSig{slot: slot, sig: g1})
		}
	}

	if len(uniqueSlots) == 0 {
		return nil, fmt.Errorf("no slot indices present in partial signatures")
	}

	// Compute Lagrange coefficients λ_i(0) using gnark-crypto for field math
	xElems := make([]fr.Element, len(uniqueSlots))
	for i, idx := range uniqueSlots {
		xElems[i].SetUint64(uint64(idx + 1))
	}

	lambdaBySlot := make(map[uint32][]byte, len(uniqueSlots))
	for i := range uniqueSlots {
		var numerator fr.Element
		numerator.SetOne()
		for j := range uniqueSlots {
			if j == i {
				continue
			}
			var term fr.Element
			term.Neg(&xElems[j])
			numerator.Mul(&numerator, &term)
		}

		var denominator fr.Element
		denominator.SetOne()
		for j := range uniqueSlots {
			if j == i {
				continue
			}
			var diff fr.Element
			diff.Sub(&xElems[i], &xElems[j])
			denominator.Mul(&denominator, &diff)
		}

		var denInv fr.Element
		denInv.Inverse(&denominator)
		var lam fr.Element
		lam.Mul(&numerator, &denInv)

		// Convert to little-endian for blst
		lBytes := lam.Bytes()
		for j := 0; j < 16; j++ {
			lBytes[j], lBytes[31-j] = lBytes[31-j], lBytes[j]
		}
		lambdaBySlot[uniqueSlots[i]] = lBytes[:]
	}

	// Prepare data for blst MSM
	points := make([]*blst.P1Affine, len(slotSigs))
	scalars := make([]byte, len(slotSigs)*32)
	for i, ss := range slotSigs {
		points[i] = ss.sig
		copy(scalars[i*32:(i+1)*32], lambdaBySlot[ss.slot])
	}

	// Perform MSM with blst
	aggregatedSignature := blst.P1AffinesMult(points, scalars, 255)

	// Return compressed bytes
	return aggregatedSignature.ToAffine().Compress(), nil
}

// verifyFinalSignatureBlst verifies an aggregated signature against a group public key using blst.
func (k Keeper) verifyFinalSignatureBlst(signature []byte, messageHash []byte, groupPubKeyBytes []byte) bool {
	g1Signature := new(blst.P1Affine).Uncompress(signature)
	if g1Signature == nil {
		k.Logger().Error("Failed to unmarshal final signature with blst")
		return false
	}
	// Full signature validation (subgroup check + reject infinity).
	if !g1Signature.SigValidate(true) {
		k.Logger().Error("Invalid final signature with blst (SigValidate failed)")
		return false
	}

	groupPubKey := new(blst.P2Affine).Uncompress(groupPubKeyBytes)
	if groupPubKey == nil {
		k.Logger().Error("Failed to unmarshal group public key with blst")
		return false
	}
	// Public key validation (subgroup check + reject identity).
	if !groupPubKey.KeyValidate() {
		k.Logger().Error("Invalid group public key with blst (KeyValidate failed)")
		return false
	}

	// Hash message to G1 (using gnark-crypto hashToG1 for consistency)
	messageG1Gnark, err := k.hashToG1(messageHash)
	if err != nil {
		k.Logger().Error("Failed to hash message to G1", "error", err)
		return false
	}
	msgG1Bytes := messageG1Gnark.Bytes()
	messageG1Blst := new(blst.P1Affine).Uncompress(msgG1Bytes[:])
	if messageG1Blst == nil {
		k.Logger().Error("Failed to uncompress message G1 with blst")
		return false
	}

	g2Gen := blst.P2Generator().ToAffine()

	// e(signature, G2_generator) * e(messageG1, -groupPubKey) == 1
	negGroupPubKey := new(blst.P2).Sub(groupPubKey).ToAffine()

	ml := blst.Fp12MillerLoopN([]blst.P2Affine{*g2Gen, *negGroupPubKey}, []blst.P1Affine{*g1Signature, *messageG1Blst})
	ml.FinalExp()
	one := blst.Fp12One()
	return ml.Equals(&one)
}

// aggregateG2PointsBlst aggregates a list of G2 points using blst.
func (k Keeper) aggregateG2PointsBlst(points [][]byte) ([]byte, error) {
	if len(points) == 0 {
		return new(blst.P2).ToAffine().Compress(), nil
	}

	blstPoints := make([]*blst.P2Affine, 0, len(points))
	for i, pb := range points {
		p := new(blst.P2Affine).Uncompress(pb)
		if p == nil {
			return nil, fmt.Errorf("failed to uncompress point at index %d with blst", i)
		}
		// Points are untrusted inputs (dealer commitments), so enforce subgroup membership.
		// Note: commitments may be infinity for zero coefficients; InG2 accepts infinity.
		if !p.InG2() {
			return nil, fmt.Errorf("point at index %d is not in G2 subgroup", i)
		}
		blstPoints = append(blstPoints, p)
	}

	res := blst.P2AffinesAdd(blstPoints)
	return res.ToAffine().Compress(), nil
}

// DecompressG2To256Blst converts a 96-byte compressed G2 point into a 256-byte uncompressed format
// using blst. Format: (X.c0, X.c1, Y.c0, Y.c1) each as 64-byte big-endian limb.
func (k Keeper) DecompressG2To256Blst(groupPublicKey []byte) ([]byte, error) {
	if len(groupPublicKey) != 96 {
		return nil, fmt.Errorf("invalid group public key length: expected 96 bytes, got %d", len(groupPublicKey))
	}
	p := new(blst.P2Affine).Uncompress(groupPublicKey)
	if p == nil {
		return nil, fmt.Errorf("failed to uncompress G2 key with blst")
	}

	// blst.Serialize() returns [X.c1, X.c0, Y.c1, Y.c0] (IETF standard)
	// each as a 48-byte big-endian element.
	raw := p.Serialize()

	// We need [X.c0, X.c1, Y.c0, Y.c1] to match gnark-crypto
	// and pad each to 64 bytes.
	uncompressed := make([]byte, 256)

	// Copy X.c0 (from raw[48:96]) to limb 0
	copy(uncompressed[0*64+16:1*64], raw[48:96])
	// Copy X.c1 (from raw[0:48]) to limb 1
	copy(uncompressed[1*64+16:2*64], raw[0:48])
	// Copy Y.c0 (from raw[144:192]) to limb 2
	copy(uncompressed[2*64+16:3*64], raw[144:192])
	// Copy Y.c1 (from raw[96:144]) to limb 3
	copy(uncompressed[3*64+16:4*64], raw[96:144])

	return uncompressed, nil
}

// DecompressG1To128Blst converts a 48-byte compressed G1 point into a 128-byte uncompressed format
// using blst. Format: (X, Y) each as 64-byte big-endian limb.
func (k Keeper) DecompressG1To128Blst(signature []byte) ([]byte, error) {
	if len(signature) != 48 {
		return nil, fmt.Errorf("invalid signature length: expected 48 bytes, got %d", len(signature))
	}
	p := new(blst.P1Affine).Uncompress(signature)
	if p == nil {
		return nil, fmt.Errorf("failed to uncompress signature with blst")
	}

	// blst.Serialize() returns [X, Y] (big-endian 48-byte elements)
	raw := p.Serialize()

	uncompressed := make([]byte, 128)
	// Copy X to limb 0 (padded)
	copy(uncompressed[16:64], raw[0:48])
	// Copy Y to limb 1 (padded)
	copy(uncompressed[64+16:128], raw[48:96])

	return uncompressed, nil
}
