package types

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
	"github.com/pkg/errors"
)

func (p *PocParams) Validate() error {
	if p == nil {
		return nil
	}
	// Non-zero thresholds below 50% would let both valid and invalid votes
	// clear the threshold at once, making the accept/reject check order
	// decide the outcome. Majority (>=5000) guarantees at most one side passes.
	if p.ValidationVoteThresholdBps != 0 &&
		(p.ValidationVoteThresholdBps < 5000 || p.ValidationVoteThresholdBps > 10000) {
		return fmt.Errorf("poc_params.validation_vote_threshold_bps must be 0 (default) or in [5000, 10000]")
	}
	requiredSchemes, err := activePocSchemes(p)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for _, model := range p.GetModelConfigs() {
		if model == nil {
			return fmt.Errorf("poc_params.models cannot contain nil entries")
		}
		if model.ModelId != "" {
			if seen[model.ModelId] {
				return fmt.Errorf("poc_params.models contains duplicate model_id %q", model.ModelId)
			}
			seen[model.ModelId] = true
		}
		if err := model.validateSchemeBlocks(requiredSchemes); err != nil {
			return err
		}
	}
	if _, needDecode := requiredSchemes[PocScheme_POC_SCHEME_DECODE]; needDecode && p.PocScheme == PocScheme_POC_SCHEME_DECODE && len(p.GetModelConfigs()) == 0 {
		return fmt.Errorf("DECODE requires at least one model with a DECODE scheme block")
	}
	if p.DynamicCoefficientParams != nil {
		if err := p.validateDynamicCoefficientParams(); err != nil {
			return err
		}
	} else {
		for i, model := range p.Models {
			if model.WeightScaleFactor == nil {
				return fmt.Errorf(
					"poc_params.dynamic_coefficient_params cannot be nil after deprecated weight_scale_factor was removed from model %d",
					i,
				)
			}
		}
	}
	return nil
}

func (p *PocParams) validateDynamicCoefficientParams() error {
	params := p.DynamicCoefficientParams
	if params.TargetZoneBps == 0 || params.TargetZoneBps > 10000 {
		return fmt.Errorf("poc_params.dynamic_coefficient_params.target_zone_bps must be in [1, 10000]")
	}
	if params.BootstrapShareBps > 10000 {
		return fmt.Errorf("poc_params.dynamic_coefficient_params.bootstrap_share_bps must be <= 10000")
	}

	stepMin, err := validatePositiveDecimal(
		"poc_params.dynamic_coefficient_params.step_min",
		params.StepMin,
	)
	if err != nil {
		return err
	}
	stepMax, err := validatePositiveDecimal(
		"poc_params.dynamic_coefficient_params.step_max",
		params.StepMax,
	)
	if err != nil {
		return err
	}
	bootstrapStepMax, err := validatePositiveDecimal(
		"poc_params.dynamic_coefficient_params.bootstrap_step_max",
		params.BootstrapStepMax,
	)
	if err != nil {
		return err
	}
	if stepMin.GT(stepMax) {
		return fmt.Errorf("poc_params.dynamic_coefficient_params.step_min must be <= step_max")
	}
	if stepMax.GT(bootstrapStepMax) {
		return fmt.Errorf("poc_params.dynamic_coefficient_params.step_max must be <= bootstrap_step_max")
	}
	if params.WeightMultiplier != nil {
		multiplier, err := validatePositiveDecimal(
			"poc_params.dynamic_coefficient_params.weight_multiplier",
			params.WeightMultiplier,
		)
		if err != nil {
			return err
		}
		// Below the floor every effective coefficient rounds to zero; above the
		// ceiling a participant's weight can overflow int64 in EndBlock.
		if multiplier.LT(sdkmath.LegacyNewDecWithPrec(1, 2)) || multiplier.GT(sdkmath.LegacyNewDec(100)) {
			return fmt.Errorf("poc_params.dynamic_coefficient_params.weight_multiplier must be within [0.01, 100]")
		}
	}

	// Shares sum for the regular scheme. A scheme block that has a coefficient
	// is that scheme's config. Until v0.2.17, PREFILL still reads the model
	// field v0.2.16 wrote.
	var targetTotal uint64
	for i, model := range p.Models {
		if model == nil {
			continue
		}
		for j, block := range model.GetSchemes() {
			if block == nil || block.DynamicCoefficient == nil {
				continue
			}
			prefix := fmt.Sprintf("poc_params.models[%d].schemes[%d].dynamic_coefficient", i, j)
			if err := validateDynamicCoefficientConfig(prefix, block.DynamicCoefficient, params.TargetZoneBps); err != nil {
				return err
			}
		}
		if model.DynamicCoefficient != nil {
			prefix := fmt.Sprintf("poc_params.models[%d].dynamic_coefficient", i)
			if err := validateDynamicCoefficientConfig(prefix, model.DynamicCoefficient, params.TargetZoneBps); err != nil {
				return err
			}
		}
		if config := model.DynamicCoefficientFor(p.PocScheme); config != nil {
			targetTotal += uint64(config.TargetShareBps)
		}
	}
	if targetTotal != 10000 {
		return fmt.Errorf("poc_params dynamic target shares must sum to 10000 bps, got %d", targetTotal)
	}
	return nil
}

func validateDynamicCoefficientConfig(prefix string, config *DynamicCoefficientModelConfig, targetZoneBps uint32) error {
	if config == nil {
		return fmt.Errorf("%s cannot be nil", prefix)
	}
	coeffMin, err := validatePositiveDecimal(prefix+".coeff_min", config.CoeffMin)
	if err != nil {
		return err
	}
	coeffMax, err := validatePositiveDecimal(prefix+".coeff_max", config.CoeffMax)
	if err != nil {
		return err
	}
	if coeffMin.GT(coeffMax) {
		return fmt.Errorf("%s.coeff_min must be <= coeff_max", prefix)
	}
	if _, err := validatePositiveDecimal(prefix+".relative_difficulty", config.RelativeDifficulty); err != nil {
		return err
	}
	if config.TargetShareBps > 10000 {
		return fmt.Errorf("%s.target_share_bps must be <= 10000", prefix)
	}
	if config.TargetShareBps > 0 && config.TargetShareBps <= targetZoneBps {
		return fmt.Errorf("%s.target_share_bps must be greater than target_zone_bps", prefix)
	}
	return nil
}

func validatePositiveDecimal(name string, value *Decimal) (sdkmath.LegacyDec, error) {
	if value == nil {
		return sdkmath.LegacyDec{}, fmt.Errorf("%s cannot be nil", name)
	}
	if err := value.Validate(); err != nil {
		return sdkmath.LegacyDec{}, fmt.Errorf("%s: %w", name, err)
	}
	dec, err := value.ToLegacyDec()
	if err != nil {
		return sdkmath.LegacyDec{}, fmt.Errorf("%s: %w", name, err)
	}
	if !dec.IsPositive() {
		return sdkmath.LegacyDec{}, fmt.Errorf("%s must be positive", name)
	}
	return dec, nil
}

func (p *ValidationParams) Validate() error {
	// Check for nil Decimal fields first
	if p.FalsePositiveRate == nil {
		return fmt.Errorf("false positive rate cannot be nil")
	}
	if p.PassValue == nil {
		return fmt.Errorf("pass value cannot be nil")
	}
	if p.MinValidationAverage == nil {
		return fmt.Errorf("min validation average cannot be nil")
	}
	if p.MaxValidationAverage == nil {
		return fmt.Errorf("max validation average cannot be nil")
	}
	if p.MinValidationHalfway == nil {
		return fmt.Errorf("min validation halfway cannot be nil")
	}
	if p.MissPercentageCutoff == nil {
		return fmt.Errorf("miss percentage cutoff cannot be nil")
	}
	if p.MissRequestsPenalty == nil {
		return fmt.Errorf("miss requests penalty cannot be nil")
	}
	// v0.2.5 parameters
	if p.BadParticipantInvalidationRate == nil {
		return fmt.Errorf("bad participant invalidation rate cannot be nil")
	}
	if p.InvalidationHThreshold == nil {
		return fmt.Errorf("invalidation h threshold cannot be nil")
	}
	if p.DowntimeGoodPercentage == nil {
		return fmt.Errorf("downtime good percentage cannot be nil")
	}
	if p.DowntimeBadPercentage == nil {
		return fmt.Errorf("downtime bad percentage cannot be nil")
	}
	if p.DowntimeHThreshold == nil {
		return fmt.Errorf("downtime h threshold cannot be nil")
	}
	if p.QuickFailureThreshold == nil {
		return fmt.Errorf("quick failure threshold cannot be nil")
	}
	if p.InvalidReputationPreserve == nil {
		return fmt.Errorf("invalid reputation preserve cannot be nil")
	}
	if p.DowntimeReputationPreserve == nil {
		return fmt.Errorf("downtime reputation preserve cannot be nil")
	}
	if p.BinomTestP0 == nil {
		return fmt.Errorf("binom test p0 cannot be nil")
	}
	// Validate timestamp parameters
	if p.TimestampExpiration <= 0 {
		return fmt.Errorf("timestamp expiration must be positive")
	}
	if p.TimestampAdvance <= 0 {
		return fmt.Errorf("timestamp advance must be positive")
	}
	switch p.LogprobsMode {
	case LogprobsModeProcessed, LogprobsModeRaw:
		// ok
	default:
		return fmt.Errorf("invalid logprobs_mode: %q, must be %q or %q", p.LogprobsMode, LogprobsModeProcessed, LogprobsModeRaw)
	}
	return nil
}

const WorkCoinsBpsScale = 10_000

func (p *TokenomicsParams) Validate() error {
	if p.WorkCoinsBurnRateBps > WorkCoinsBpsScale {
		return fmt.Errorf("work_coins_burn_rate_bps cannot exceed %d", WorkCoinsBpsScale)
	}

	// Check for nil Decimal fields first
	if p.SubsidyReductionInterval == nil {
		return fmt.Errorf("subsidy reduction interval cannot be nil")
	}
	if p.SubsidyReductionAmount == nil {
		return fmt.Errorf("subsidy reduction amount cannot be nil")
	}
	if p.CurrentSubsidyPercentage == nil {
		return fmt.Errorf("current subsidy percentage cannot be nil")
	}

	// Validate vesting parameters
	if err := validateVestingPeriod(p.WorkVestingPeriod); err != nil {
		return errors.Wrap(err, "invalid work_vesting_period")
	}
	if err := validateVestingPeriod(p.RewardVestingPeriod); err != nil {
		return errors.Wrap(err, "invalid reward_vesting_period")
	}

	return nil
}

func (p *CollateralParams) Validate() error {
	if err := validateSlashFraction(p.SlashFractionInvalid); err != nil {
		return errors.Wrap(err, "invalid slash_fraction_invalid")
	}
	if err := validateSlashFraction(p.SlashFractionDowntime); err != nil {
		return errors.Wrap(err, "invalid slash_fraction_downtime")
	}
	if err := validatePercentage(p.DowntimeMissedPercentageThreshold); err != nil {
		return errors.Wrap(err, "invalid downtime_missed_percentage_threshold")
	}
	if err := validateEpoch(p.GracePeriodEndEpoch); err != nil {
		return errors.Wrap(err, "invalid grace_period_end_epoch")
	}
	if err := validateBaseWeightRatio(p.BaseWeightRatio); err != nil {
		return errors.Wrap(err, "invalid base_weight_ratio")
	}
	if err := validateCollateralPerWeightUnit(p.CollateralPerWeightUnit); err != nil {
		return errors.Wrap(err, "invalid collateral_per_weight_unit")
	}
	return nil
}

func (p *BitcoinRewardParams) Validate() error {
	// Check for nil Decimal fields first
	if p.DecayRate == nil {
		return fmt.Errorf("decay rate cannot be nil")
	}
	if p.UtilizationBonusFactor == nil {
		return fmt.Errorf("utilization bonus factor cannot be nil")
	}
	if p.FullCoverageBonusFactor == nil {
		return fmt.Errorf("full coverage bonus factor cannot be nil")
	}
	if p.PartialCoverageBonusFactor == nil {
		return fmt.Errorf("partial coverage bonus factor cannot be nil")
	}

	// Validate parameters
	if err := validateInitialEpochReward(p.InitialEpochReward); err != nil {
		return errors.Wrap(err, "invalid initial_epoch_reward")
	}
	if err := validateDecayRate(p.DecayRate); err != nil {
		return errors.Wrap(err, "invalid decay_rate")
	}
	if err := validateEpoch(p.GenesisEpoch); err != nil {
		return errors.Wrap(err, "invalid genesis_epoch")
	}
	if err := validateBonusFactor(p.UtilizationBonusFactor); err != nil {
		return errors.Wrap(err, "invalid utilization_bonus_factor")
	}
	if err := validateBonusFactor(p.FullCoverageBonusFactor); err != nil {
		return errors.Wrap(err, "invalid full_coverage_bonus_factor")
	}
	if err := validateBonusFactor(p.PartialCoverageBonusFactor); err != nil {
		return errors.Wrap(err, "invalid partial_coverage_bonus_factor")
	}

	return nil
}

func (p *DynamicPricingParams) Validate() error {
	// Check for nil Decimal fields first
	if p.StabilityZoneLowerBound == nil {
		return fmt.Errorf("stability zone lower bound cannot be nil")
	}
	if p.StabilityZoneUpperBound == nil {
		return fmt.Errorf("stability zone upper bound cannot be nil")
	}
	if p.PriceElasticity == nil {
		return fmt.Errorf("price elasticity cannot be nil")
	}

	// Validate parameters
	if err := validateStabilityZoneBound(p.StabilityZoneLowerBound); err != nil {
		return errors.Wrap(err, "invalid stability_zone_lower_bound")
	}
	if err := validateStabilityZoneBound(p.StabilityZoneUpperBound); err != nil {
		return errors.Wrap(err, "invalid stability_zone_upper_bound")
	}
	if err := validatePriceElasticity(p.PriceElasticity); err != nil {
		return errors.Wrap(err, "invalid price_elasticity")
	}
	if err := validateUtilizationWindowDuration(p.UtilizationWindowDuration); err != nil {
		return errors.Wrap(err, "invalid utilization_window_duration")
	}
	if err := validatePerTokenPrice(p.MinPerTokenPrice); err != nil {
		return errors.Wrap(err, "invalid min_per_token_price")
	}
	if err := validatePerTokenPrice(p.BasePerTokenPrice); err != nil {
		return errors.Wrap(err, "invalid base_per_token_price")
	}
	if err := validateGracePeriodPerTokenPrice(p.GracePeriodPerTokenPrice); err != nil {
		return errors.Wrap(err, "invalid grace_period_per_token_price")
	}
	if err := validateEpoch(p.GracePeriodEndEpoch); err != nil {
		return errors.Wrap(err, "invalid grace_period_end_epoch")
	}

	// Validate stability zone bounds are logically consistent
	if err := p.StabilityZoneLowerBound.Validate(); err != nil {
		return errors.Wrap(err, "invalid stability_zone_lower_bound")
	}
	if err := p.StabilityZoneUpperBound.Validate(); err != nil {
		return errors.Wrap(err, "invalid stability_zone_upper_bound")
	}
	lowerBound := p.StabilityZoneLowerBound.ToDecimal()
	upperBound := p.StabilityZoneUpperBound.ToDecimal()
	if lowerBound.GreaterThanOrEqual(upperBound) {
		return fmt.Errorf("stability zone lower bound (%s) must be less than upper bound (%s)", lowerBound.String(), upperBound.String())
	}

	return nil
}

func (p *BandwidthLimitsParams) Validate() error {
	if p == nil {
		return nil
	}
	if p.KbPerInputToken == nil {
		return fmt.Errorf("kb_per_input_token cannot be nil")
	}
	if p.KbPerOutputToken == nil {
		return fmt.Errorf("kb_per_output_token cannot be nil")
	}

	if err := validateInvalidationsSamplePeriod(p.InvalidationsSamplePeriod); err != nil {
		return errors.Wrap(err, "invalid invalidations_sample_period")
	}

	return nil
}
