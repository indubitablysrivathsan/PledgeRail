// Package models holds ledger state types and fixed-point arithmetic.
// The arithmetic intentionally mirrors backend/internal/shared/finance.go (units: micro-units,
// price: 1/10_000 INR, money: paise, rates: bps). Keep both in sync.
package models

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

func ceilDiv(num, den *big.Int) *big.Int {
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// MinLiquidationValue is the smallest sale value p (paise, sold at market and fully
// applied to the loan) such that (D-p)/(M-p) <= safeBps: p >= (D*10000 - S*M)/(10000-S).
func MinLiquidationValue(drawn, mv int64, safeBps int) int64 {
	num := new(big.Int).Sub(new(big.Int).Mul(big.NewInt(drawn), big.NewInt(10000)), new(big.Int).Mul(big.NewInt(int64(safeBps)), big.NewInt(mv)))
	if num.Sign() <= 0 {
		return 0
	}
	return ceilDiv(num, big.NewInt(int64(10000-safeBps))).Int64()
}

// UnitsForValue returns ceil(value*ValueDivisor/price) micro-units.
func UnitsForValue(value, price int64) int64 {
	if price <= 0 || value <= 0 {
		return 0
	}
	num := new(big.Int).Mul(big.NewInt(value), big.NewInt(ValueDivisor))
	return ceilDiv(num, big.NewInt(price)).Int64()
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

func Key(kind, id string) string        { return kind + ":" + id }
func PublicKey(kind, id string) string  { return kind + "_pub:" + id }
func PrivateKey(kind, id string) string { return kind + "_priv:" + id }

// Private data collection names (configured in Fabric collections_config.json).
const (
	CollectionHoldings = "pdc_holdings"
	CollectionLoans    = "pdc_loans"
)

// HoldingPublic is stored on the common ledger without plain borrower identity.
type HoldingPublic struct {
	PositionID    string `json:"position_id"`
	AssetID       string `json:"asset_id"`
	CustodianOrg  string `json:"custodian_org"`
	TotalUnits    int64  `json:"total_units"`
	ReservedUnits int64  `json:"reserved_units"`
	OwnerHash     string `json:"owner_hash"`
}

// HoldingPrivate is stored in CollectionHoldings.
type HoldingPrivate struct {
	PositionID string `json:"position_id"`
	BorrowerID string `json:"borrower_id"`
	Salt       string `json:"salt"`
}

// PledgePublic is stored on the common ledger without plain borrower identity.
type PledgePublic struct {
	ID           string `json:"id"`
	PositionID   string `json:"position_id"`
	AssetID      string `json:"asset_id"`
	CustodianOrg string `json:"custodian_org"`
	LenderOrg    string `json:"lender_org"`
	Units        int64  `json:"units"`
	Priority     int    `json:"priority"`
	Status       string `json:"status"`
	ConsentHash  string `json:"consent_hash"`
	LineID       string `json:"line_id"`
	DetailsHash  string `json:"details_hash"`
}

// PledgePrivate is stored in CollectionLoans.
type PledgePrivate struct {
	ID         string `json:"id"`
	BorrowerID string `json:"borrower_id"`
	Salt       string `json:"salt"`
}

// CreditLinePublic is stored on the common ledger without borrower identity,
// sanctioned limit, or drawdown idempotency keys.
type CreditLinePublic struct {
	ID           string    `json:"id"`
	LenderOrg    string    `json:"lender_org"`
	PledgeIDs    []string  `json:"pledge_ids"`
	Drawn        int64     `json:"drawn"`
	DrawingPower int64     `json:"drawing_power"`
	Available    int64     `json:"available"`
	TotalMV      int64     `json:"total_mv"`
	LTVBps       int       `json:"ltv_bps"`
	Margin       string    `json:"margin"`
	Status       string    `json:"status"`
	CureDeadline time.Time `json:"cure_deadline"`
	TermsHash    string    `json:"terms_hash"`
}

// CreditLinePrivate is stored in CollectionLoans.
type CreditLinePrivate struct {
	ID         string           `json:"id"`
	BorrowerID string           `json:"borrower_id"`
	Sanctioned int64            `json:"sanctioned"`
	Drawdowns  map[string]int64 `json:"drawdowns"`
	Salt       string           `json:"salt"`
}

// DeterministicSalt derives a deterministic salt from transaction metadata so all
// Fabric endorsers produce identical state writes.
func DeterministicSalt(id string, txTime time.Time) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d", id, txTime.UTC().UnixNano())))
	return hex.EncodeToString(sum[:16])
}

func HashOwner(borrowerID, salt string) string {
	sum := sha256.Sum256([]byte(borrowerID + "|" + salt))
	return hex.EncodeToString(sum[:])
}

func HashTerms(borrowerID string, sanctioned int64, salt string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", borrowerID, sanctioned, salt)))
	return hex.EncodeToString(sum[:])
}
