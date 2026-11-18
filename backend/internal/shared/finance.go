// Package shared holds domain types and fixed-point financial arithmetic.
//
// Units:  total_units / pledged_units are integers in micro-units (1 unit = 1_000_000).
// Price:  integer in 1/10_000 INR per whole unit (₹100.0000 = 1_000_000).
// Money:  integer paise (minor units of INR). No floats are used anywhere.
// Rates:  haircut and LTV are integer basis points (1% = 100 bps).
package shared

import (
	"math/big"
	"time"
)

const (
	UnitScale  int64 = 1_000_000
	PriceScale int64 = 10_000
	// ValueDivisor converts units(micro) * price(1e-4 INR) to paise.
	ValueDivisor int64 = 100_000_000
	LTVCapBps    int   = 1_000_000 // reported when debt exists against zero collateral
)

// MulDiv computes floor(a*b/c) without overflow for non-negative inputs.
func MulDiv(a, b, c int64) int64 {
	if c == 0 {
		return 0
	}
	r := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	r.Quo(r, big.NewInt(c))
	return r.Int64()
}

func ceilDiv(num, den *big.Int) *big.Int {
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// MarketValue of units(micro) at price(1e-4 INR) in paise.
func MarketValue(units, price int64) int64 { return MulDiv(units, price, ValueDivisor) }

// AdjustedValue = market value * (1 - haircut).
func AdjustedValue(mv int64, haircutBps int) int64 {
	return MulDiv(mv, int64(10000-haircutBps), 10000)
}

func Min64(v ...int64) int64 {
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func Max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// DrawingPower = min(sum adjusted, sanctioned, regulatory limit).
func DrawingPower(adjSum, sanctioned, regLimit int64) int64 {
	return Min64(adjSum, sanctioned, regLimit)
}

func AvailableCredit(dp, drawn int64) int64 { return Max64(0, dp-drawn) }

// LTVBps is drawn / total MARKET value (not adjusted value) in basis points.
func LTVBps(drawn, marketValue int64) int {
	if drawn <= 0 {
		return 0
	}
	if marketValue <= 0 {
		return LTVCapBps
	}
	v := MulDiv(drawn, 10000, marketValue)
	if v > int64(LTVCapBps) {
		return LTVCapBps
	}
	return int(v)
}

// RiskParams configure margin thresholds (all on market-value LTV).
type RiskParams struct {
	WatchBps       int
	MarginCallBps  int
	LiquidationBps int
	SafeBps        int
	CureWindow     time.Duration
}

func DefaultRiskParams() RiskParams {
	return RiskParams{WatchBps: 4600, MarginCallBps: 5200, LiquidationBps: 6000, SafeBps: 4000, CureWindow: 48 * time.Hour}
}

// NextMargin applies thresholds with hysteresis: once in MARGIN_CALL/LIQUIDATION the
// line only recovers when LTV falls to SafeBps or below (a cure).
func NextMargin(prev MarginState, ltv int, p RiskParams, deadlineExpired bool) MarginState {
	raw := MarginHealthy
	switch {
	case ltv >= p.LiquidationBps:
		raw = MarginLiquidation
	case ltv >= p.MarginCallBps:
		raw = MarginCall
	case ltv >= p.WatchBps:
		raw = MarginWatch
	}
	if (prev == MarginCall || prev == MarginLiquidation) && raw.Rank() < prev.Rank() && ltv > p.SafeBps {
		raw = prev
	}
	if raw == MarginCall && prev == MarginCall && deadlineExpired {
		raw = MarginLiquidation
	}
	return raw
}

// MinLiquidationValue is the smallest sale value p (paise, sold at market and fully
// applied to the loan) such that (D-p)/(M-p) <= safe:  p >= (D*10000 - S*M)/(10000-S).
func MinLiquidationValue(drawn, mv int64, safeBps int) int64 {
	num := new(big.Int).Sub(new(big.Int).Mul(big.NewInt(drawn), big.NewInt(10000)), new(big.Int).Mul(big.NewInt(int64(safeBps)), big.NewInt(mv)))
	if num.Sign() <= 0 {
		return 0
	}
	return ceilDiv(num, big.NewInt(int64(10000-safeBps))).Int64()
}

// UnitsForValue returns ceil(value*ValueDivisor/price) micro-units.
func UnitsForValue(value, price int64) int64 {
	if price <= 0 {
		return 0
	}
	num := new(big.Int).Mul(big.NewInt(value), big.NewInt(ValueDivisor))
	return ceilDiv(num, big.NewInt(price)).Int64()
}

// RequiredRepayment is the repayment (paise) that brings drawn/marketValue down to safeBps.
func RequiredRepayment(drawn, mv int64, safeBps int) int64 {
	return Max64(0, drawn-MulDiv(mv, int64(safeBps), 10000))
}
