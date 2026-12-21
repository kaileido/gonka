package types

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
	"github.com/shopspring/decimal"
)

func (d *Decimal) ToLegacyDec() (sdkmath.LegacyDec, error) {
	if err := d.Validate(); err != nil {
		return sdkmath.LegacyDec{}, err
	}
	return sdkmath.LegacyNewDecFromStr(d.ToDecimal().String())
}

const MaxDecimalExponentAbs int32 = 18

func (d *Decimal) Validate() error {
	if d == nil {
		return nil
	}
	if d.Exponent < -MaxDecimalExponentAbs || d.Exponent > MaxDecimalExponentAbs {
		return fmt.Errorf("%w: %d", ErrInvalidDecimalExponent, d.Exponent)
	}
	return nil
}

func (d *Decimal) ToDecimal() decimal.Decimal {
	return decimal.New(d.Value, d.Exponent)
}

func (d *Decimal) ToFloat() float64 {
	return d.ToDecimal().InexactFloat64()
}

func (d *Decimal) CloneOrOne() *Decimal {
	if d == nil || (d.Value == 0 && d.Exponent == 0) {
		return &Decimal{Value: 1, Exponent: 0}
	}
	return &Decimal{Value: d.Value, Exponent: d.Exponent}
}

func (d *Decimal) LegacyDecOrOne() sdkmath.LegacyDec {
	if d == nil || (d.Value == 0 && d.Exponent == 0) {
		return sdkmath.LegacyOneDec()
	}
	dec, err := d.ToLegacyDec()
	if err != nil {
		return sdkmath.LegacyOneDec()
	}
	return dec
}

func DecimalFromFloat(f float64) *Decimal {
	d := decimal.NewFromFloat(f)
	return &Decimal{Value: d.CoefficientInt64(), Exponent: d.Exponent()}
}

func DecimalFromDecimal(d decimal.Decimal) *Decimal {
	return &Decimal{Value: d.CoefficientInt64(), Exponent: d.Exponent()}
}

var DecimalZero = Decimal{Value: 0, Exponent: 0}

func DecimalFromFloat32(f float32) *Decimal {
	d := decimal.NewFromFloat32(f)
	return &Decimal{Value: d.CoefficientInt64(), Exponent: d.Exponent()}
}
