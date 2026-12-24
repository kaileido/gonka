package types

import (
	"fmt"

	"github.com/shopspring/decimal"
)

func (p *PocParams) GetModelConfigs() []*PoCModelConfig {
	if p == nil {
		return nil
	}
	return p.Models
}

func (p *PocParams) GetPrimaryModelConfig() *PoCModelConfig {
	configs := p.GetModelConfigs()
	if len(configs) == 0 || configs[0] == nil {
		return DefaultPoCModelConfig()
	}
	return configs[0]
}

func (p *PocParams) GetModelConfig(modelID string) (*PoCModelConfig, bool) {
	configs := p.GetModelConfigs()
	if len(configs) == 0 {
		return nil, false
	}
	for _, config := range configs {
		if config != nil && config.ModelId == modelID {
			return config, true
		}
	}
	return nil, false
}

var (
	decayRate475       = decimal.New(-475, -6)
	exponent475        = decimal.New(9995251127946402, -16)
	decayRateVerySmall = decimal.New(-1, -6)
	exponentVerySmall  = decimal.New(9999990000005, -13)
	decayRatePositive  = decimal.New(1, -4)
	exponentPositive   = decimal.New(10001000050001667, -16)
	decayRateZero      = decimal.Zero
	exponentZero       = decimal.NewFromInt(1)
)

func GetExponent(decayRate decimal.Decimal) (decimal.Decimal, error) {
	if decayRate.Equal(decayRate475) {
		return exponent475, nil
	}
	// For testing only (not a problem for production)
	if decayRate.Equal(decayRateVerySmall) {
		return exponentVerySmall, nil
	}
	if decayRate.Equal(decayRatePositive) {
		return exponentPositive, nil
	}
	if decayRate.Equal(decayRateZero) {
		return exponentZero, nil
	}
	return decimal.Zero, fmt.Errorf("unsupported decay rate: %s", decayRate.String())
}
