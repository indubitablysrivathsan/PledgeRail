package shared

import (
	"crypto/rand"
	"fmt"
	"time"
)

type Role string

const (
	RoleBorrower       Role = "BORROWER"
	RoleLender         Role = "LENDER"
	RoleCustodian      Role = "CUSTODIAN"
	RolePricePublisher Role = "PRICE_PUBLISHER"
	RoleUPIIssuer      Role = "UPI_ISSUER"
	RoleAdmin          Role = "ADMIN"
)

type OrgType string

const (
	OrgCustodian       OrgType = "CUSTODIAN"
	OrgLender          OrgType = "LENDER"
	OrgPricePublisher  OrgType = "PRICE_PUBLISHER"
	OrgUPIIssuer       OrgType = "UPI_ISSUER"
	OrgNetworkOperator OrgType = "NETWORK_OPERATOR"
)

type AssetClass string

const (
	ClassMutualFund   AssetClass = "MUTUAL_FUND"
	ClassEquity       AssetClass = "EQUITY"
	ClassBond         AssetClass = "BOND"
	ClassFixedDeposit AssetClass = "FIXED_DEPOSIT"
	ClassGold         AssetClass = "GOLD"
)

type MarginState string

const (
	MarginHealthy     MarginState = "HEALTHY"
	MarginWatch       MarginState = "WATCH"
	MarginCall        MarginState = "MARGIN_CALL"
	MarginLiquidation MarginState = "LIQUIDATION"
)

func (m MarginState) Rank() int {
	switch m {
	case MarginWatch:
		return 1
	case MarginCall:
		return 2
	case MarginLiquidation:
		return 3
	}
	return 0
}

type LineStatus string

const (
	LinePending LineStatus = "PENDING"
	LineActive  LineStatus = "ACTIVE"
	LineFrozen  LineStatus = "FROZEN"
	LineClosed  LineStatus = "CLOSED"
)

type PledgeStatus string

const (
	PledgePendingCustodian PledgeStatus = "PENDING_CUSTODIAN"
	PledgeEndorsed         PledgeStatus = "ENDORSED"
	PledgeReleaseRequested PledgeStatus = "RELEASE_REQUESTED"
	PledgeReleased         PledgeStatus = "RELEASED"
)

type User struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Email          string    `json:"email"`
	Role           Role      `json:"role"`
	OrganisationID string    `json:"organisation_id"`
	PasswordHash   string    `json:"password_hash,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

func (u User) View() User { u.PasswordHash = ""; return u }

type Organisation struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	OrganisationType OrgType `json:"organisation_type"`
	LedgerIdentity   string  `json:"ledger_identity"`
	Status           string  `json:"status"`
}

type Asset struct {
	ID             string     `json:"id"`
	AssetID        string     `json:"asset_id"`
	AssetName      string     `json:"asset_name"`
	AssetClass     AssetClass `json:"asset_class"`
	Currency       string     `json:"currency"`
	LatestPrice    int64      `json:"latest_price"` // 1/10_000 INR per unit
	PriceTimestamp time.Time  `json:"price_timestamp"`
	PriceSource    string     `json:"price_source"`
	HaircutBps     int        `json:"haircut_bps"`
}

type CollateralPosition struct {
	ID                string    `json:"id"`
	BorrowerID        string    `json:"borrower_id"`
	AssetID           string    `json:"asset_id"`
	CustodianID       string    `json:"custodian_id"`
	TotalUnits        int64     `json:"total_units"`
	PledgedUnits      int64     `json:"pledged_units"`
	AvailableUnits    int64     `json:"available_units"`
	MarketValue       int64     `json:"market_value"`
	Haircut           int       `json:"haircut"`
	AdjustedValue     int64     `json:"adjusted_value"`
	EncumbranceStatus string    `json:"encumbrance_status"`
	LenderPriority    int       `json:"lender_priority"`
	LedgerReference   string    `json:"ledger_reference"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type Pledge struct {
	ID              string       `json:"id"`
	BorrowerID      string       `json:"borrower_id"`
	PositionID      string       `json:"position_id"`
	AssetID         string       `json:"asset_id"`
	CustodianID     string       `json:"custodian_id"`
	LenderID        string       `json:"lender_id"`
	Units           int64        `json:"units"`
	LenderPriority  int          `json:"lender_priority"`
	Status          PledgeStatus `json:"status"`
	ConsentAt       time.Time    `json:"consent_at"`
	ConsentHash     string       `json:"consent_hash"`
	CreditLineID    string       `json:"credit_line_id,omitempty"`
	LedgerReference string       `json:"ledger_reference"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
}

type CreditLine struct {
	ID                    string      `json:"id"`
	BorrowerID            string      `json:"borrower_id"`
	LenderID              string      `json:"lender_id"`
	CollateralPositionIDs []string    `json:"collateral_position_ids"`
	PledgeIDs             []string    `json:"pledge_ids"`
	SanctionedLimit       int64       `json:"sanctioned_limit"`
	DrawnAmount           int64       `json:"drawn_amount"`
	DrawingPower          int64       `json:"drawing_power"`
	AvailableCredit       int64       `json:"available_credit"`
	TotalMarketValue      int64       `json:"total_market_value"`
	CurrentLTV            int         `json:"current_ltv"` // bps, market-value basis
	MarginState           MarginState `json:"margin_state"`
	CureDeadline          *time.Time  `json:"cure_deadline,omitempty"`
	Status                LineStatus  `json:"status"`
	LedgerReference       string      `json:"ledger_reference"`
	CreatedAt             time.Time   `json:"created_at"`
	UpdatedAt             time.Time   `json:"updated_at"`
}

type PriceAttestation struct {
	ID        string    `json:"id"`
	AssetID   string    `json:"asset_id"`
	Price     int64     `json:"price"`
	Currency  string    `json:"currency"`
	Source    string    `json:"source"` // publisher organisation id
	Timestamp time.Time `json:"timestamp"`
	Signature string    `json:"signature"`
	Sequence  int64     `json:"sequence_number"`
}

type PaymentStatus string

const (
	PayInitiated PaymentStatus = "INITIATED"
	PayApproved  PaymentStatus = "APPROVED"
	PayRejected  PaymentStatus = "REJECTED"
	PaySettled   PaymentStatus = "SETTLED"
	PayFailed    PaymentStatus = "FAILED"
)

type Payment struct {
	ID             string        `json:"id"`
	CreditLineID   string        `json:"credit_line_id"`
	BorrowerID     string        `json:"borrower_id"`
	Amount         int64         `json:"amount"`
	Recipient      string        `json:"recipient"`
	Note           string        `json:"note"`
	UPIReference   string        `json:"upi_reference"`
	IdempotencyKey string        `json:"idempotency_key"`
	Status         PaymentStatus `json:"status"`
	RejectReason   string        `json:"reject_reason,omitempty"`
	LedgerTxID     string        `json:"ledger_tx_id,omitempty"`
	Timestamp      time.Time     `json:"timestamp"`
}

type MarginEvent struct {
	ID                    string      `json:"id"`
	CreditLineID          string      `json:"credit_line_id"`
	LenderID              string      `json:"lender_id"`
	BorrowerID            string      `json:"borrower_id"`
	PreviousLTV           int         `json:"previous_ltv"`
	CurrentLTV            int         `json:"current_ltv"`
	PreviousDrawingPower  int64       `json:"previous_drawing_power"`
	CurrentDrawingPower   int64       `json:"current_drawing_power"`
	PreviousState         MarginState `json:"previous_state"`
	MarginState           MarginState `json:"margin_state"`
	RequiredCureAmount    int64       `json:"required_cure_amount"`
	CureDeadline          *time.Time  `json:"cure_deadline,omitempty"`
	TriggerPriceTimestamp time.Time   `json:"trigger_price_timestamp"`
	EventTimestamp        time.Time   `json:"event_timestamp"`
	Status                string      `json:"status"` // OPEN | CURED | ESCALATED | INFO
	LedgerTxID            string      `json:"ledger_tx_id"`
}

type Liquidation struct {
	ID                   string    `json:"id"`
	CreditLineID         string    `json:"credit_line_id"`
	PledgeID             string    `json:"pledge_id"`
	CollateralPositionID string    `json:"collateral_position_id"`
	LenderID             string    `json:"lender_id"`
	CustodianID          string    `json:"custodian_id"`
	UnitsToSell          int64     `json:"units_to_sell"`
	EstimatedValue       int64     `json:"estimated_value"`
	ProceedsAmount       int64     `json:"proceeds_amount"`
	Reason               string    `json:"reason"`
	LenderApproval       bool      `json:"lender_approval"`
	CustodianApproval    bool      `json:"custodian_approval"`
	ExecutionStatus      string    `json:"execution_status"` // PROPOSED APPROVED INSTRUCTED CONFIRMED SETTLED
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type PortabilityRequest struct {
	ID                  string          `json:"id"`
	BorrowerID          string          `json:"borrower_id"`
	SourceLenderID      string          `json:"source_lender_id"`
	DestinationLenderID string          `json:"destination_lender_id"`
	SourceCreditLineID  string          `json:"source_credit_line_id"`
	DestCreditLineID    string          `json:"destination_credit_line_id,omitempty"`
	OutstandingAmount   int64           `json:"outstanding_amount"`
	DestSanctionedLimit int64           `json:"destination_sanctioned_limit"`
	CollateralIDs       []string        `json:"collateral_ids"`
	Approvals           map[string]bool `json:"approvals"`
	Status              string          `json:"status"` // REQUESTED APPROVED COMPLETED CANCELLED
	CreatedAt           time.Time       `json:"created_at"`
}

type Notification struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id,omitempty"`
	OrgID     string    `json:"org_id,omitempty"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"created_at"`
}

type LedgerTransaction struct {
	ID         string    `json:"id"`
	TxID       string    `json:"tx_id"`
	Operation  string    `json:"operation"`
	Status     string    `json:"status"`
	EntityType string    `json:"entity_type"`
	EntityID   string    `json:"entity_id"`
	Message    string    `json:"message,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	// On a real DRUNIX network: the block holding the transaction and its validation code.
	Network        string `json:"network,omitempty"`
	BlockNumber    uint64 `json:"block_number,omitempty"`
	ValidationCode string `json:"validation_code,omitempty"`
}

type AuditLog struct {
	ID         string    `json:"id"`
	ActorID    string    `json:"actor_id"`
	OrgID      string    `json:"organisation_id"`
	Action     string    `json:"action"`
	EntityType string    `json:"entity_type"`
	EntityID   string    `json:"entity_id"`
	RequestID  string    `json:"request_id"`
	LedgerTxID string    `json:"ledger_tx_id,omitempty"`
	Previous   string    `json:"previous_state,omitempty"`
	Result     string    `json:"resulting_state,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// Actor is the authenticated principal carried in request contexts.
type Actor struct {
	UserID    string
	Role      Role
	OrgID     string
	Email     string
	RequestID string
}

func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
