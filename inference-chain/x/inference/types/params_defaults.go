package types

import (
	"fmt"
)

// DefaultMinPunishableSegmentBlocks is the voted-segment floor. A clipped
// challenge window shorter than this rotates without evaluate.
// Same-block / minimum clipped duration is max(cutoff,1)+stage+exchange-1.
// Genesis-era numbers give 144; current upgrade params (cutoff 2, stage 35,
// exchange 0) give 36. Both are below this floor, so a same-block overlap
// rotates. A challenge created long enough before the trigger can still be
// evaluated at cPoC complete. Not enforced in Validate().
// PoCChallengeParams.MinPunishableSegmentBlocks <= 0 means this value.
const DefaultMinPunishableSegmentBlocks int64 = 300

// DefaultSealGraceMultiplier is the multiplier used to compute the default seal grace nonces.
const DefaultSealGraceMultiplier uint32 = 10

// DevshardSealGraceFloor is the floor applied when computing the chain-wide
// default seal grace. Mirrors devshard/types.minInferenceSealGraceNonces so the two
// layers agree without an import dependency.
const DevshardSealGraceFloor uint32 = 20

// DefaultDevshardInferenceSealGraceSeconds is the default wall-clock grace
// before sealing stale-finished or post-terminal inferences (1 hour). Mirrors
// devshard/types.DefaultInferenceSealGraceSeconds.
const DefaultDevshardInferenceSealGraceSeconds uint32 = 3600

// DefaultDevshardAutoSealEveryNNonces is how often the gateway runs auto-seal
// during Active phase. Mirrors devshard/types.DefaultAutoSealEveryNNonces.
const DefaultDevshardAutoSealEveryNNonces uint32 = 150

// DefaultDevshardInferenceSealGraceNonces returns the canonical default seal grace
// nonces value derived from the configured group size. This mirrors
// devshard/types.DefaultInferenceSealGraceNonces (10 * groupSize, floor 20). It is
// used at genesis to seed DevshardEscrowParams.DefaultInferenceSealGraceNonces.
func DefaultDevshardInferenceSealGraceNonces(groupSize uint32) uint32 {
	grace := groupSize * DefaultSealGraceMultiplier
	if grace < DevshardSealGraceFloor {
		grace = DevshardSealGraceFloor
	}
	return grace
}

func DefaultGenesisOnlyParams() GenesisOnlyParams {
	return GenesisOnlyParams{
		TotalSupply:                             1_000 * million * billion,
		OriginatorSupply:                        160 * million * billion,
		PreProgrammedSaleAmount:                 120 * million * billion,
		SupplyDenom:                             BaseCoin,
		StandardRewardAmount:                    600 * million * billion,
		MaxIndividualPowerPercentage:            DecimalFromFloat(0.25),
		GenesisGuardianEnabled:                  true, // Enable genesis guardian system by default
		GenesisGuardianNetworkMaturityThreshold: 2_000_000,
		GenesisGuardianMultiplier:               DecimalFromFloat(0.52),
		GenesisGuardianAddresses:                []string{}, // Empty by default - must be set in genesis file
	}
}

// DefaultParams returns a default set of parameters
func DefaultParams() Params {
	return Params{
		EpochParams:           DefaultEpochParams(),
		ValidationParams:      DefaultValidationParams(),
		PocParams:             DefaultPocParams(),
		ConfirmationPocParams: DefaultConfirmationPoCParams(),
		TokenomicsParams:      DefaultTokenomicsParams(),
		CollateralParams:      DefaultCollateralParams(),
		BitcoinRewardParams:   DefaultBitcoinRewardParams(),
		DynamicPricingParams:  DefaultDynamicPricingParams(),
		BandwidthLimitsParams: &BandwidthLimitsParams{
			InvalidationsSamplePeriod:      120,
			InvalidationsLimit:             500,
			InvalidationsLimitCurve:        250,
			MinimumConcurrentInvalidations: 1,
			MaxInferencesPerBlock:          1000,
			EstimatedLimitsPerBlockKb:      10752,
			KbPerInputToken:                DecimalFromFloat(0.0023),
			KbPerOutputToken:               DecimalFromFloat(0.64),
		},
		GenesisGuardianParams: &GenesisGuardianParams{
			NetworkMaturityThreshold: 2_000_000,
			NetworkMaturityMinHeight: 0,
			// Note: proto encoding does not preserve empty-vs-nil for repeated fields; keep nil to match round-trips.
			GuardianAddresses: nil,
		},
		DeveloperAccessParams: &DeveloperAccessParams{
			UntilBlockHeight: 0, // disabled by default
			// Note: proto encoding does not preserve empty-vs-nil for repeated fields; keep nil to match round-trips.
			AllowedDeveloperAddresses: nil,
		},
		ParticipantAccessParams: &ParticipantAccessParams{
			NewParticipantRegistrationStartHeight: 0,     // disabled by default
			BlockedParticipantAddresses:           nil,   // keep nil to match proto round-trips
			UseParticipantAllowlist:               false, // disabled by default
			ParticipantAllowlistUntilBlockHeight:  0,     // no cutoff
		},
		TransferAgentAccessParams: &TransferAgentAccessParams{
			// Note: proto encoding does not preserve empty-vs-nil for repeated fields; keep nil to match round-trips.
			AllowedTransferAddresses: nil, // nil = no restriction, all TAs allowed
		},
		DevshardEscrowParams:  DefaultDevshardEscrowParams(),
		MaintenanceParams:     DefaultMaintenanceParams(),
		DelegationParams:      DefaultDelegationParams(),
		FeeParams:             GenesisFeeParams(),
		PocChallengeParams:    DefaultPoCChallengeParams(),
		EpochValidationParams: DefaultEpochValidationParams(),
		TxAdmissionParams:     DefaultTxAdmissionParams(),
	}
}

func DefaultEpochParams() *EpochParams {
	return &EpochParams{
		EpochLength:                    40,
		EpochMultiplier:                1,
		EpochShift:                     0,
		DefaultUnitOfComputePrice:      100,
		PocStageDuration:               10,
		PocExchangeDuration:            2,
		PocValidationDelay:             2,
		PocValidationDuration:          6,
		SetNewValidatorsDelay:          1,
		InferenceValidationCutoff:      0,
		InferencePruningEpochThreshold: 2, // Number of epochs after which inferences can be pruned
		ConfirmationPocSafetyWindow:    50,
		PocSlotAllocation: &Decimal{ // Default 0.5 (50%) fraction of nodes allocated to PoC slots
			Value:    5,
			Exponent: -1,
		},
	}
}

func DefaultValidationParams() *ValidationParams {
	return &ValidationParams{
		FalsePositiveRate:              DecimalFromFloat(0.05),
		MinRampUpMeasurements:          10,
		PassValue:                      DecimalFromFloat(0.99),
		MinValidationAverage:           DecimalFromFloat(0.01),
		MaxValidationAverage:           DecimalFromFloat(1.0),
		ExpirationBlocks:               20,
		EpochsToMax:                    30,
		FullValidationTrafficCutoff:    10000,
		MinValidationHalfway:           DecimalFromFloat(0.05),
		MinValidationTrafficCutoff:     100,
		MissPercentageCutoff:           DecimalFromFloat(0.01),
		MissRequestsPenalty:            DecimalFromFloat(1.0),
		TimestampExpiration:            60,
		TimestampAdvance:               30,
		BadParticipantInvalidationRate: DecimalFromFloat(0.20),
		InvalidationHThreshold:         DecimalFromFloat(4),
		InvalidReputationPreserve:      DecimalFromFloat(0.0),
		DowntimeBadPercentage:          DecimalFromFloat(0.20),
		DowntimeGoodPercentage:         DecimalFromFloat(0.1),
		DowntimeHThreshold:             DecimalFromFloat(4),
		DowntimeReputationPreserve:     DecimalFromFloat(0.0),
		QuickFailureThreshold:          DecimalFromFloat(0.000001),
		BinomTestP0:                    DecimalFromFloat(0.10),
		ClaimValidationEnabled:         false,
		LogprobsMode:                   DefaultLogprobsMode,
	}
}

func DefaultPocParams() *PocParams {
	return &PocParams{
		DefaultDifficulty:            5,
		ValidationSampleSize:         200,
		PocDataPruningEpochThreshold: 1,
		ModelParams:                  DefaultPoCModelParams(), // Deprecated, kept for backward compatibility
		ModelId:                      "",                      // Model identifier for PoC
		SeqLen:                       1024,                    // Sequence length for PoC
		StatTest:                     DefaultPoCStatTestParams(),
		Models:                       []*PoCModelConfig{DefaultPoCModelConfig()},
		ValidationVoteThresholdBps:   DefaultPocValidationVoteThresholdBps,
		DynamicCoefficientParams:     DefaultDynamicCoefficientParams(),
	}
}

func DefaultPoCStatTestParams() *PoCStatTestParams {
	return &PoCStatTestParams{
		DistThreshold:   DecimalFromFloat(0.4),
		PMismatch:       DecimalFromFloat(0.1),
		PValueThreshold: DecimalFromFloat(0.05),
	}
}

func DefaultPoCModelConfig() *PoCModelConfig {
	return &PoCModelConfig{
		ModelId:           "",
		PenaltyStartEpoch: 0,
		Schemes: []*PocSchemeParams{{
			Scheme:   PocScheme_POC_SCHEME_PREFILL,
			SeqLen:   1024,
			StatTest: DefaultPoCStatTestParams(),
			DynamicCoefficient: &DynamicCoefficientModelConfig{
				CoeffMin:           DecimalFromFloat(1.0),
				CoeffMax:           DecimalFromFloat(1.0),
				RelativeDifficulty: DecimalFromFloat(1.0),
				TargetShareBps:     10000,
			},
		}, DefaultDecodeScheme()},
	}
}

func DefaultDynamicCoefficientParams() *DynamicCoefficientParams {
	return &DynamicCoefficientParams{
		TargetZoneBps:     500,
		StepMin:           DecimalFromFloat(0.005),
		StepMax:           DecimalFromFloat(0.05),
		BootstrapStepMax:  DecimalFromFloat(0.25),
		BootstrapShareBps: 100,
	}
}

func DefaultPoCModelParams() *PoCModelParams {
	return &PoCModelParams{
		Dim:              1792,
		NLayers:          64,
		NHeads:           64,
		NKvHeads:         64,
		VocabSize:        8196,
		FfnDimMultiplier: DecimalFromFloat(10.0),
		MultipleOf:       4 * 2048,
		NormEps:          DecimalFromFloat(1e-5),
		RopeTheta:        10000,
		UseScaledRope:    false,
		SeqLen:           256,
		RTarget:          DecimalFromFloat(1.398077),
	}
}

func DefaultConfirmationPoCParams() *ConfirmationPoCParams {
	return &ConfirmationPoCParams{
		ExpectedConfirmationsPerEpoch: 0,                     // Feature disabled by default
		AlphaThreshold:                DecimalFromFloat(0.0), // 70% minimum ratio
		SlashFraction:                 DecimalFromFloat(0.0), // 10% slash
		UpgradeProtectionWindow:       500,                   // 500 blocks before/after upgrade
	}
}

func DefaultTokenomicsParams() *TokenomicsParams {
	return &TokenomicsParams{
		SubsidyReductionInterval: DecimalFromFloat(0.05),
		SubsidyReductionAmount:   DecimalFromFloat(0.20),
		CurrentSubsidyPercentage: DecimalFromFloat(0.90),
		WorkVestingPeriod:        0, // Default: no vesting (production: 180, E2E tests: 2)
		RewardVestingPeriod:      0, // Default: no vesting (production: 180, E2E tests: 2)
	}
}

func DefaultCollateralParams() *CollateralParams {
	return &CollateralParams{
		SlashFractionInvalid:              DecimalFromFloat(0.20),
		SlashFractionDowntime:             DecimalFromFloat(0.10),
		DowntimeMissedPercentageThreshold: DecimalFromFloat(0.05),
		GracePeriodEndEpoch:               180,
		BaseWeightRatio:                   DecimalFromFloat(0.2),
		CollateralPerWeightUnit:           DecimalFromFloat(1),
	}
}

func DefaultBitcoinRewardParams() *BitcoinRewardParams {
	return &BitcoinRewardParams{
		UseBitcoinRewards:          true,
		InitialEpochReward:         285000000000000,             // 285,000 gonka coins per epoch (285,000 * 1,000,000,000 ngonka)
		DecayRate:                  DecimalFromFloat(-0.000475), // Exponential decay rate per epoch
		GenesisEpoch:               1,                           // Starting epoch for Bitcoin-style calculations (since epoch 0 is skipped)
		UtilizationBonusFactor:     DecimalFromFloat(0.5),       // Multiplier for utilization bonuses (Phase 2)
		FullCoverageBonusFactor:    DecimalFromFloat(1.2),       // 20% bonus for complete model coverage (Phase 2)
		PartialCoverageBonusFactor: DecimalFromFloat(0.1),       // Scaling factor for partial coverage (Phase 2)
	}
}

func DefaultDynamicPricingParams() *DynamicPricingParams {
	return &DynamicPricingParams{
		StabilityZoneLowerBound:   DecimalFromFloat(0.40), // Lower bound of stability zone (40%)
		StabilityZoneUpperBound:   DecimalFromFloat(0.60), // Upper bound of stability zone (60%)
		PriceElasticity:           DecimalFromFloat(0.05), // Price elasticity factor (5% max change)
		UtilizationWindowDuration: 60,                     // Utilization calculation window (60 seconds)
		MinPerTokenPrice:          1,                      // Minimum per-token price floor (1 ngonka)
		BasePerTokenPrice:         100,                    // Initial per-token price after grace period (100 ngonka)
		GracePeriodEndEpoch:       90,                     // Grace period ends at epoch 90
		GracePeriodPerTokenPrice:  0,                      // Free inference during grace period (0 ngonka)
	}
}

func DefaultDevshardEscrowParams() *DevshardEscrowParams {
	return &DevshardEscrowParams{
		MinAmount:                        DefaultDevshardEscrowMinAmount,
		MaxAmount:                        DefaultDevshardEscrowMaxAmount,
		MaxEscrowsPerEpoch:               DefaultDevshardMaxEscrowsPerEpoch,
		GroupSize:                        DefaultDevshardGroupSize,
		AllowedCreatorAddresses:          nil,
		TokenPrice:                       DefaultDevshardTokenPrice,
		MaxNonce:                         DefaultDevshardMaxNonce,
		DevshardRequestsEnabled:          DefaultDevshardRequestsEnabled,
		DefaultInferenceSealGraceNonces:  DefaultDevshardInferenceSealGraceNonces(DefaultDevshardGroupSize),
		DefaultInferenceSealGraceSeconds: DefaultDevshardInferenceSealGraceSeconds,
		DefaultAutoSealEveryNNonces:      DefaultDevshardAutoSealEveryNNonces,
		CreateDevshardFee:                DefaultDevshardCreateDevshardFee,
		FeePerNonce:                      DefaultDevshardFeePerNonce,
		RefusalTimeout:                   DefaultDevshardRefusalTimeout,
		ExecutionTimeout:                 DefaultDevshardExecutionTimeout,
		ValidationRate:                   DefaultDevshardValidationRate,
		VoteThresholdFactor:              DefaultDevshardVoteThresholdFactor,
		ApplySampledPassCount:            false,
		HeightsyncTimeoutClock:           false,
		ChatFrameJoin:                    DefaultDevshardChatFrameJoin,
		ChatFrameSignEvery:               DefaultDevshardChatFrameSignEvery,
	}
}

func DefaultPoCChallengeParams() *PoCChallengeParams {
	return &PoCChallengeParams{
		PaymentRatio:               DecimalFromFloat(0.1),
		MaxActiveChallenges:        DefaultPoCChallengeMaxActiveChallenges,
		MinPunishableSegmentBlocks: DefaultMinPunishableSegmentBlocks,
	}
}

// EffectiveMinPunishableSegmentBlocks returns the voted-segment floor.
// Zero or missing params mean DefaultMinPunishableSegmentBlocks so unsaved
// genesis/upgrade state stays mainnet-safe.
func EffectiveMinPunishableSegmentBlocks(p *PoCChallengeParams) int64 {
	if p == nil || p.GetMinPunishableSegmentBlocks() <= 0 {
		return DefaultMinPunishableSegmentBlocks
	}
	return p.GetMinPunishableSegmentBlocks()
}

func (p *PoCChallengeParams) Validate() error {
	if p == nil {
		return nil
	}
	if err := validateDecimalFraction(p.PaymentRatio, "poc_challenge_params.payment_ratio"); err != nil {
		return err
	}
	if p.MaxActiveChallenges == 0 {
		return fmt.Errorf("poc_challenge_params.max_active_challenges must be greater than 0")
	}
	return nil
}

func DefaultMaintenanceParams() *MaintenanceParams {
	return &MaintenanceParams{
		MaintenanceEnabled:                            DefaultMaintenanceEnabled,
		MaintenanceMinScheduleLeadBlocks:              DefaultMaintenanceMinScheduleLeadBlocks,
		MaintenanceMaxWindowBlocks:                    DefaultMaintenanceMaxWindowBlocks,
		MaintenanceMaxConcurrentValidators:            DefaultMaintenanceMaxConcurrentValidators,
		MaintenanceMaxConcurrentPowerBps:              DefaultMaintenanceMaxConcurrentPowerBps,
		MaintenanceCreditCapBlocks:                    DefaultMaintenanceCreditCapBlocks,
		MaintenanceCreditEarnPerSuccessfulEpochBlocks: DefaultMaintenanceCreditEarnPerEpochBlocks,
	}
}

// maxMaintenanceBlocksParam bounds every governance-controlled *Blocks field.
// Set well below math.MaxInt64 so any addition of two such values, or any
// cast from uint64 to int64, cannot wrap. Concretely: at 5-second blocks,
// 1e15 blocks is ~158 million years — far beyond any realistic governance
// configuration, while still safe for arithmetic in callers like
// msg_server_schedule_maintenance.go (blockHeight + lead) and
// GrantMaintenanceCredit (CreditBlocks += earn).
const maxMaintenanceBlocksParam = uint64(1e15)

func (p *MaintenanceParams) Validate() error {
	if p == nil {
		return nil
	}
	if p.MaintenanceMaxWindowBlocks == 0 {
		return fmt.Errorf("maintenance max window blocks must be positive")
	}
	if p.MaintenanceMaxWindowBlocks > maxMaintenanceBlocksParam {
		return fmt.Errorf("maintenance max window blocks (%d) exceeds safe upper bound %d", p.MaintenanceMaxWindowBlocks, maxMaintenanceBlocksParam)
	}
	if p.MaintenanceMinScheduleLeadBlocks > maxMaintenanceBlocksParam {
		return fmt.Errorf("maintenance min schedule lead blocks (%d) exceeds safe upper bound %d", p.MaintenanceMinScheduleLeadBlocks, maxMaintenanceBlocksParam)
	}
	if p.MaintenanceCreditCapBlocks == 0 {
		return fmt.Errorf("maintenance credit cap blocks must be positive")
	}
	if p.MaintenanceCreditCapBlocks > maxMaintenanceBlocksParam {
		return fmt.Errorf("maintenance credit cap blocks (%d) exceeds safe upper bound %d", p.MaintenanceCreditCapBlocks, maxMaintenanceBlocksParam)
	}
	if p.MaintenanceMaxConcurrentValidators == 0 {
		return fmt.Errorf("maintenance max concurrent validators must be positive")
	}
	if p.MaintenanceMaxConcurrentPowerBps > 10000 {
		return fmt.Errorf("maintenance max concurrent power bps cannot exceed 10000")
	}
	// Zero credit-earn silently disables credit accrual: maintenance can be
	// scheduled exactly once (with whatever credit the participant was seeded
	// with) and never replenishes. That is a valid governance state but a
	// confusing one to land on by accident, so reject it here. To intentionally
	// disable maintenance, set MaintenanceEnabled = false instead.
	if p.MaintenanceCreditEarnPerSuccessfulEpochBlocks == 0 {
		return fmt.Errorf("maintenance credit earn per successful epoch blocks must be positive (set maintenance_enabled=false to disable maintenance windows)")
	}
	if p.MaintenanceCreditEarnPerSuccessfulEpochBlocks > p.MaintenanceCreditCapBlocks {
		return fmt.Errorf("maintenance credit earn per successful epoch blocks (%d) must not exceed credit cap (%d)", p.MaintenanceCreditEarnPerSuccessfulEpochBlocks, p.MaintenanceCreditCapBlocks)
	}
	return nil
}

func (p *DevshardEscrowParams) Validate() error {
	if p.MinAmount == 0 {
		return fmt.Errorf("devshard escrow min_amount must be positive")
	}
	if p.MaxAmount < p.MinAmount {
		return fmt.Errorf("devshard escrow max_amount (%d) must be >= min_amount (%d)", p.MaxAmount, p.MinAmount)
	}
	if p.GroupSize == 0 {
		return fmt.Errorf("devshard escrow group_size must be positive")
	}
	if p.MaxNonce == 0 {
		return fmt.Errorf("devshard escrow max_nonce must be positive")
	}
	if len(p.ApprovedVersions) > 0 {
		return fmt.Errorf("devshard_escrow_params.approved_versions is deprecated; use MsgPutDevshardApprovedVersion / MsgDeleteDevshardApprovedVersion")
	}
	if p.RefusalTimeout <= 0 {
		return fmt.Errorf("devshard escrow refusal_timeout must be positive")
	}
	if p.ExecutionTimeout <= 0 {
		return fmt.Errorf("devshard escrow execution_timeout must be positive")
	}
	if p.ValidationRate > 10000 {
		return fmt.Errorf("devshard escrow validation_rate (%d) must be <= 10000 basis points", p.ValidationRate)
	}
	if p.VoteThresholdFactor == 0 || p.VoteThresholdFactor > 100 {
		return fmt.Errorf("devshard escrow vote_threshold_factor (%d) must be in (0, 100]", p.VoteThresholdFactor)
	}
	if p.ChatFrameJoin > MaxDevshardChatFrameJoin {
		return fmt.Errorf("devshard escrow chat_frame_join (%d) must be <= %d", p.ChatFrameJoin, MaxDevshardChatFrameJoin)
	}
	if p.ChatFrameSignEvery > MaxDevshardChatFrameSignEvery {
		return fmt.Errorf("devshard escrow chat_frame_sign_every (%d) must be <= %d", p.ChatFrameSignEvery, MaxDevshardChatFrameSignEvery)
	}
	return nil
}

func DefaultDelegationParams() *DelegationParams {
	return &DelegationParams{
		DeployWindow:           1,
		RefusalPenalty:         DecimalFromFloat(0.1),
		NoParticipationPenalty: DecimalFromFloat(0.25),
		DelegationShare:        DecimalFromFloat(0.1),
		WThreshold:             DecimalFromFloat(0.3),
		VMin:                   3,
		CapFactor:              DecimalFromFloat(0.5),
		InitialModelId:         "",
		// Per-model voting-power concentration cap is OFF by default.
		// Governance must set a concrete value via MsgUpdateParams after
		// observing real network concentration. Zero disables the cap; see
		// computeAndSetVotingPowers for enforcement semantics.
		MaxModelVotingPowerPercentage: DecimalFromFloat(0),
	}
}
