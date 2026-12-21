package types

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
)

// validateDecimalFraction checks that a Decimal is in [0, 1]. Nil is allowed (treated as 0).
func validateDecimalFraction(d *Decimal, name string) error {
	if d == nil || (d.Value == 0 && d.Exponent == 0) {
		return nil
	}
	if err := d.Validate(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	dec, err := d.ToLegacyDec()
	if err != nil {
		return fmt.Errorf("%s: invalid decimal: %w", name, err)
	}
	if dec.IsNegative() || dec.GT(sdkmath.LegacyOneDec()) {
		return fmt.Errorf("%s must be between 0 and 1, got %s", name, dec.String())
	}
	return nil
}

func validateParamDecimalExponents(p Params) error {
	check := func(name string, value *Decimal) error {
		if err := value.Validate(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}

	fields := []struct {
		name  string
		value *Decimal
	}{
		{"epoch_params.poc_slot_allocation", p.EpochParams.GetPocSlotAllocation()},
		{"tokenomics_params.subsidy_reduction_interval", p.TokenomicsParams.GetSubsidyReductionInterval()},
		{"tokenomics_params.subsidy_reduction_amount", p.TokenomicsParams.GetSubsidyReductionAmount()},
		{"tokenomics_params.current_subsidy_percentage", p.TokenomicsParams.GetCurrentSubsidyPercentage()},
		{"validation_params.false_positive_rate", p.ValidationParams.GetFalsePositiveRate()},
		{"validation_params.pass_value", p.ValidationParams.GetPassValue()},
		{"validation_params.min_validation_average", p.ValidationParams.GetMinValidationAverage()},
		{"validation_params.max_validation_average", p.ValidationParams.GetMaxValidationAverage()},
		{"validation_params.min_validation_halfway", p.ValidationParams.GetMinValidationHalfway()},
		{"validation_params.miss_percentage_cutoff", p.ValidationParams.GetMissPercentageCutoff()},
		{"validation_params.miss_requests_penalty", p.ValidationParams.GetMissRequestsPenalty()},
		{"validation_params.invalid_reputation_preserve", p.ValidationParams.GetInvalidReputationPreserve()},
		{"validation_params.bad_participant_invalidation_rate", p.ValidationParams.GetBadParticipantInvalidationRate()},
		{"validation_params.invalidation_h_threshold", p.ValidationParams.GetInvalidationHThreshold()},
		{"validation_params.downtime_good_percentage", p.ValidationParams.GetDowntimeGoodPercentage()},
		{"validation_params.downtime_bad_percentage", p.ValidationParams.GetDowntimeBadPercentage()},
		{"validation_params.downtime_h_threshold", p.ValidationParams.GetDowntimeHThreshold()},
		{"validation_params.downtime_reputation_preserve", p.ValidationParams.GetDowntimeReputationPreserve()},
		{"validation_params.quick_failure_threshold", p.ValidationParams.GetQuickFailureThreshold()},
		{"validation_params.binom_test_p0", p.ValidationParams.GetBinomTestP0()},
		{"poc_params.model_params.ffn_dim_multiplier", p.PocParams.GetModelParams().GetFfnDimMultiplier()},
		{"poc_params.model_params.norm_eps", p.PocParams.GetModelParams().GetNormEps()},
		{"poc_params.model_params.r_target", p.PocParams.GetModelParams().GetRTarget()},
		{"poc_params.stat_test.dist_threshold", p.PocParams.GetStatTest().GetDistThreshold()},
		{"poc_params.stat_test.p_mismatch", p.PocParams.GetStatTest().GetPMismatch()},
		{"poc_params.stat_test.p_value_threshold", p.PocParams.GetStatTest().GetPValueThreshold()},
		{"confirmation_poc_params.alpha_threshold", p.ConfirmationPocParams.GetAlphaThreshold()},
		{"confirmation_poc_params.slash_fraction", p.ConfirmationPocParams.GetSlashFraction()},
		{"collateral_params.slash_fraction_invalid", p.CollateralParams.GetSlashFractionInvalid()},
		{"collateral_params.slash_fraction_downtime", p.CollateralParams.GetSlashFractionDowntime()},
		{"collateral_params.downtime_missed_percentage_threshold", p.CollateralParams.GetDowntimeMissedPercentageThreshold()},
		{"collateral_params.base_weight_ratio", p.CollateralParams.GetBaseWeightRatio()},
		{"collateral_params.collateral_per_weight_unit", p.CollateralParams.GetCollateralPerWeightUnit()},
		{"bitcoin_reward_params.decay_rate", p.BitcoinRewardParams.GetDecayRate()},
		{"bitcoin_reward_params.utilization_bonus_factor", p.BitcoinRewardParams.GetUtilizationBonusFactor()},
		{"bitcoin_reward_params.full_coverage_bonus_factor", p.BitcoinRewardParams.GetFullCoverageBonusFactor()},
		{"bitcoin_reward_params.partial_coverage_bonus_factor", p.BitcoinRewardParams.GetPartialCoverageBonusFactor()},
		{"dynamic_pricing_params.stability_zone_lower_bound", p.DynamicPricingParams.GetStabilityZoneLowerBound()},
		{"dynamic_pricing_params.stability_zone_upper_bound", p.DynamicPricingParams.GetStabilityZoneUpperBound()},
		{"dynamic_pricing_params.price_elasticity", p.DynamicPricingParams.GetPriceElasticity()},
		{"bandwidth_limits_params.kb_per_input_token", p.BandwidthLimitsParams.GetKbPerInputToken()},
		{"bandwidth_limits_params.kb_per_output_token", p.BandwidthLimitsParams.GetKbPerOutputToken()},
		{"delegation_params.refusal_penalty", p.DelegationParams.GetRefusalPenalty()},
		{"delegation_params.no_participation_penalty", p.DelegationParams.GetNoParticipationPenalty()},
		{"delegation_params.delegation_share", p.DelegationParams.GetDelegationShare()},
		{"delegation_params.w_threshold", p.DelegationParams.GetWThreshold()},
		{"delegation_params.cap_factor", p.DelegationParams.GetCapFactor()},
		{"delegation_params.max_model_voting_power_percentage", p.DelegationParams.GetMaxModelVotingPowerPercentage()},
	}
	for _, field := range fields {
		if err := check(field.name, field.value); err != nil {
			return err
		}
	}
	for i, model := range p.PocParams.GetModels() {
		if model == nil {
			continue
		}
		modelFields := []struct {
			name  string
			value *Decimal
		}{
			{fmt.Sprintf("poc_params.models[%d].stat_test.dist_threshold", i), model.GetStatTest().GetDistThreshold()},
			{fmt.Sprintf("poc_params.models[%d].stat_test.p_mismatch", i), model.GetStatTest().GetPMismatch()},
			{fmt.Sprintf("poc_params.models[%d].stat_test.p_value_threshold", i), model.GetStatTest().GetPValueThreshold()},
		}
		if dynamic := model.GetDynamicCoefficient(); dynamic != nil {
			modelFields = append(modelFields,
				struct {
					name  string
					value *Decimal
				}{fmt.Sprintf("poc_params.models[%d].dynamic_coefficient.coeff_min", i), dynamic.GetCoeffMin()},
				struct {
					name  string
					value *Decimal
				}{fmt.Sprintf("poc_params.models[%d].dynamic_coefficient.coeff_max", i), dynamic.GetCoeffMax()},
				struct {
					name  string
					value *Decimal
				}{fmt.Sprintf("poc_params.models[%d].dynamic_coefficient.relative_difficulty", i), dynamic.GetRelativeDifficulty()},
			)
		}
		for j, block := range model.GetSchemes() {
			if block == nil {
				continue
			}
			prefix := fmt.Sprintf("poc_params.models[%d].schemes[%d]", i, j)
			if dynamic := block.GetDynamicCoefficient(); dynamic != nil {
				modelFields = append(modelFields,
					struct {
						name  string
						value *Decimal
					}{prefix + ".dynamic_coefficient.coeff_min", dynamic.GetCoeffMin()},
					struct {
						name  string
						value *Decimal
					}{prefix + ".dynamic_coefficient.coeff_max", dynamic.GetCoeffMax()},
					struct {
						name  string
						value *Decimal
					}{prefix + ".dynamic_coefficient.relative_difficulty", dynamic.GetRelativeDifficulty()},
				)
			}
			modelFields = append(modelFields,
				struct {
					name  string
					value *Decimal
				}{prefix + ".stat_test.dist_threshold", block.GetStatTest().GetDistThreshold()},
				struct {
					name  string
					value *Decimal
				}{prefix + ".stat_test.p_mismatch", block.GetStatTest().GetPMismatch()},
				struct {
					name  string
					value *Decimal
				}{prefix + ".stat_test.p_value_threshold", block.GetStatTest().GetPValueThreshold()},
			)
		}
		for _, field := range modelFields {
			if err := check(field.name, field.value); err != nil {
				return err
			}
		}
	}
	if dynamic := p.PocParams.GetDynamicCoefficientParams(); dynamic != nil {
		dynamicFields := []struct {
			name  string
			value *Decimal
		}{
			{"poc_params.dynamic_coefficient_params.step_min", dynamic.GetStepMin()},
			{"poc_params.dynamic_coefficient_params.step_max", dynamic.GetStepMax()},
			{"poc_params.dynamic_coefficient_params.bootstrap_step_max", dynamic.GetBootstrapStepMax()},
			{"poc_params.dynamic_coefficient_params.weight_multiplier", dynamic.GetWeightMultiplier()},
		}
		for _, field := range dynamicFields {
			if err := check(field.name, field.value); err != nil {
				return err
			}
		}
	}
	return nil
}
func validateEpochParams(i interface{}) error {
	return nil
}

// Validate validates the EpochParams
func (p *EpochParams) Validate() error {
	if p.EpochLength <= 0 {
		return fmt.Errorf("epoch length must be positive")
	}
	if p.EpochMultiplier <= 0 {
		return fmt.Errorf("epoch multiplier must be positive")
	}
	if p.DefaultUnitOfComputePrice < 0 {
		return fmt.Errorf("default unit of compute price cannot be negative")
	}
	if p.PocStageDuration <= 0 {
		return fmt.Errorf("poc stage duration must be positive")
	}
	if p.PocExchangeDuration < 0 {
		return fmt.Errorf("poc exchange duration cannot be negative")
	}
	// Validation must start at least one block after the exchange ends:
	// at delay 0 InitValidate and StartValidation fire on the same block, and a
	// confirmation-PoC challenge segment (Finish = ExchangeEnd+1) is normally not
	// voted: the single vote pass reads height ExchangeEnd < Finish.
	if p.PocValidationDelay < 1 {
		return fmt.Errorf("poc validation delay must be at least 1")
	}
	if p.PocValidationDuration <= 0 {
		return fmt.Errorf("poc validation duration must be positive")
	}
	if p.SetNewValidatorsDelay < 0 {
		return fmt.Errorf("set new validators delay cannot be negative")
	}
	if p.InferenceValidationCutoff < 0 {
		return fmt.Errorf("inference validation cutoff cannot be negative")
	}
	if p.InferencePruningEpochThreshold < 1 {
		return fmt.Errorf("inference pruning epoch threshold must be at least 1")
	}
	if p.ConfirmationPocSafetyWindow < 0 {
		return fmt.Errorf("safety window cannot be negative")
	}
	return nil
}

// Validate validates the set of params
func (p Params) Validate() error {
	// Check for nil nested structs before calling their Validate() methods
	if p.ValidationParams == nil {
		return fmt.Errorf("validation params cannot be nil")
	}
	if p.TokenomicsParams == nil {
		return fmt.Errorf("tokenomics params cannot be nil")
	}
	if p.CollateralParams == nil {
		return fmt.Errorf("collateral params cannot be nil")
	}
	if p.BitcoinRewardParams == nil {
		return fmt.Errorf("bitcoin reward params cannot be nil")
	}
	if p.EpochParams == nil {
		return fmt.Errorf("epoch params cannot be nil")
	}
	if p.PocParams == nil {
		return fmt.Errorf("poc params cannot be nil")
	}
	if err := validateParamDecimalExponents(p); err != nil {
		return err
	}
	if err := p.ValidationParams.Validate(); err != nil {
		return err
	}
	if err := p.TokenomicsParams.Validate(); err != nil {
		return err
	}
	if err := p.BitcoinRewardParams.Validate(); err != nil {
		return err
	}
	if err := p.EpochParams.Validate(); err != nil {
		return err
	}
	if err := p.CollateralParams.Validate(); err != nil {
		return err
	}
	if err := p.DynamicPricingParams.Validate(); err != nil {
		return err
	}
	if p.BandwidthLimitsParams != nil {
		if err := p.BandwidthLimitsParams.Validate(); err != nil {
			return err
		}
	}

	if p.GenesisGuardianParams != nil {
		if p.GenesisGuardianParams.NetworkMaturityThreshold < 0 {
			return fmt.Errorf("genesis guardian network maturity threshold cannot be negative")
		}
		if p.GenesisGuardianParams.NetworkMaturityMinHeight < 0 {
			return fmt.Errorf("genesis guardian network maturity min height cannot be negative")
		}
	}

	if p.DeveloperAccessParams != nil {
		if p.DeveloperAccessParams.UntilBlockHeight < 0 {
			return fmt.Errorf("developer access until block height cannot be negative")
		}
	}

	if p.ParticipantAccessParams != nil {
		if p.ParticipantAccessParams.NewParticipantRegistrationStartHeight < 0 {
			return fmt.Errorf("new participant registration start height cannot be negative")
		}
		if p.ParticipantAccessParams.ParticipantAllowlistUntilBlockHeight < 0 {
			return fmt.Errorf("participant allowlist until block height cannot be negative")
		}
	}

	if p.PocParams != nil {
		if err := p.PocParams.Validate(); err != nil {
			return err
		}
	}

	if p.DevshardEscrowParams != nil {
		if err := p.DevshardEscrowParams.Validate(); err != nil {
			return err
		}
	}

	if p.DelegationParams != nil {
		if p.DelegationParams.DeployWindow < 0 {
			return fmt.Errorf("delegation deploy_window cannot be negative")
		}
		if p.DelegationParams.VMin < 0 {
			return fmt.Errorf("delegation v_min cannot be negative")
		}
		if err := validateDecimalFraction(p.DelegationParams.RefusalPenalty, "delegation refusal_penalty"); err != nil {
			return err
		}
		if err := validateDecimalFraction(p.DelegationParams.NoParticipationPenalty, "delegation no_participation_penalty"); err != nil {
			return err
		}
		if err := validateDecimalFraction(p.DelegationParams.DelegationShare, "delegation delegation_share"); err != nil {
			return err
		}
		if err := validateDecimalFraction(p.DelegationParams.WThreshold, "delegation w_threshold"); err != nil {
			return err
		}
		if err := validateDecimalFraction(p.DelegationParams.CapFactor, "delegation cap_factor"); err != nil {
			return err
		}
	}

	if p.DelegationParams != nil && p.DelegationParams.InitialModelId != "" && p.PocParams != nil {
		found := false
		for _, model := range p.PocParams.GetModelConfigs() {
			if model != nil && model.ModelId == p.DelegationParams.InitialModelId {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("delegation initial_model_id %q not found in poc_params models", p.DelegationParams.InitialModelId)
		}
	}

	if p.FeeParams != nil {
		if err := p.FeeParams.Validate(); err != nil {
			return err
		}
	}

	if p.MaintenanceParams != nil {
		if err := p.MaintenanceParams.Validate(); err != nil {
			return err
		}
	}

	if p.PocChallengeParams != nil {
		if err := p.PocChallengeParams.Validate(); err != nil {
			return err
		}
	}

	if p.EpochValidationParams != nil {
		if err := p.EpochValidationParams.Validate(); err != nil {
			return err
		}
	}

	if err := p.TxAdmissionParams.Validate(); err != nil {
		return err
	}

	return nil
}
