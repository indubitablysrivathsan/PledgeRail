// Package models holds ledger state types and fixed-point arithmetic.
// The arithmetic intentionally mirrors backend/internal/shared/finance.go (units: micro-units,
// price: 1/10_000 INR, money: paise, rates: bps). Keep both in sync.
package models

import (
	"math/big"
	"time"
)

const (
	UnitScale    int64 = 1_000_000
	ValueDivisor int64 = 100_000_000
	LTVCapBps          = 1_000_000
)

func MulDiv(a, b, c int64) int64 {
	if c == 0 {
		return 0
	}
	r := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return r.Quo(r, big.NewInt(c)).Int64()
}
func MarketValue(units, price int64) int64    { return MulDiv(units, price, ValueDivisor) }
func Adjusted(mv int64, haircutBps int) int64 { return MulDiv(mv, int64(10000-haircutBps), 10000) }
func Min(v ...int64) int64 {
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}
func LTVBps(drawn, mv int64) int {
	if drawn <= 0 {
		return 0
	}
	if mv <= 0 {
		return LTVCapBps
	}
	if v := MulDiv(drawn, 10000, mv); v < int64(LTVCapBps) {
		return int(v)
	}
	return LTVCapBps
}

type RiskParams struct {
	WatchBps, MarginCallBps, LiquidationBps, SafeBps int
	CureWindowSeconds                                int64
}

func DefaultRiskParams() RiskParams { return RiskParams{4600, 5200, 6000, 4000, 48 * 3600} }

// Margin states.
const (
	Healthy = "HEALTHY"
	Watch   = "WATCH"
	Call    = "MARGIN_CALL"
	Liq     = "LIQUIDATION"
)

func Rank(s string) int {
	switch s {
	case Watch:
		return 1
	case Call:
		return 2
	case Liq:
		return 3
	}
	return 0
}

func NextMargin(prev string, ltv int, p RiskParams, expired bool) string {
	raw := Healthy
	switch {
	case ltv >= p.LiquidationBps:
		raw = Liq
	case ltv >= p.MarginCallBps:
		raw = Call
	case ltv >= p.WatchBps:
		raw = Watch
	}
	if Rank(prev) >= Rank(Call) && Rank(raw) < Rank(prev) && ltv > p.SafeBps {
		raw = prev
	}
	if raw == Call && prev == Call && expired {
		raw = Liq
	}
	return raw
}

type Org struct {
	ID   string `json:"id"`
	Type string `json:"type"` // CUSTODIAN LENDER PRICE_PUBLISHER UPI_ISSUER NETWORK_OPERATOR
}

type Holding struct {
	PositionID, BorrowerID, AssetID, CustodianOrg string
	TotalUnits, ReservedUnits                     int64
}

type Pledge struct {
	ID, PositionID, BorrowerID, AssetID, CustodianOrg, LenderOrg string
	Units                                                        int64
	Priority                                                     int
	Status                                                       string // PENDING ENDORSED RELEASED
	ConsentHash, LineID                                          string
}

type CreditLine struct {
	ID, BorrowerID, LenderOrg string
	PledgeIDs                 []string
	Sanctioned, Drawn         int64
	DrawingPower, Available   int64
	TotalMV                   int64
	LTVBps                    int
	Margin, Status            string // Status: PENDING ACTIVE FROZEN CLOSED
	CureDeadline              time.Time
	Drawdowns                 map[string]int64
}

type PriceAttestation struct {
	AssetID   string
	Price     int64
	Source    string
	Timestamp time.Time
	Sequence  int64
	Signature []byte // ed25519 over CanonicalPrice
}

type AssetParams struct {
	AssetID               string
	HaircutBps, RegCapBps int
}

type Liquidation struct {
	ID, LineID, PledgeID  string
	Units, Estimated      int64
	LenderOK, CustodianOK bool
	Status                string // PROPOSED APPROVED INSTRUCTED CONFIRMED SETTLED
	Proceeds              int64
}

type Transfer struct {
	ID, SourceLineID, DestLenderOrg string
	DestSanctioned                  int64
	Approvals                       map[string]bool
	Status                          string // REQUESTED APPROVED COMPLETED CANCELLED
}

func Key(kind, id string) string { return kind + ":" + id }
