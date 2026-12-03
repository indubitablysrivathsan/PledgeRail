// Package ledger defines the ledger abstraction used by the application services.
// MockLedgerAdapter (mock.go) is a deterministic local implementation that enforces
// the same invariants as the chaincode. DrunixLedger (drunix.go) runs the same
// operations as chaincode transactions on a real DRUNIX network.
package ledger

import (
	"context"
	"time"

	"github.com/pledgerail/backend/internal/shared"
)

type TxStatus string

const (
	TxSubmitted TxStatus = "SUBMITTED" // sent to the network, not yet endorsed
	TxEndorsed  TxStatus = "ENDORSED"  // endorsed, not yet committed to a block
	TxCommitted TxStatus = "COMMITTED" // committed and valid
	TxFailed    TxStatus = "FAILED"
)

type TxResult struct {
	TxID      string    `json:"tx_id"`
	Status    TxStatus  `json:"status"`
	Operation string    `json:"operation"`
	Message   string    `json:"message,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	// Set by DrunixLedger: the network, the block that holds the transaction and the
	// peers' validation code (VALID for every committed transaction).
	Network        string `json:"network,omitempty"`
	BlockNumber    uint64 `json:"block_number,omitempty"`
	ValidationCode string `json:"validation_code,omitempty"`
}

// Caller is the ledger identity on whose behalf a transaction is submitted.
type Caller struct {
	OrgID   string
	OrgType shared.OrgType
}

type Holding struct {
	PositionID     string `json:"position_id"`
	BorrowerID     string `json:"borrower_id"`
	AssetID        string `json:"asset_id"`
	CustodianOrgID string `json:"custodian_org_id"`
	TotalUnits     int64  `json:"total_units"`
}

type PledgeRecord struct {
	ID             string `json:"id"`
	PositionID     string `json:"position_id"`
	BorrowerID     string `json:"borrower_id"`
	AssetID        string `json:"asset_id"`
	CustodianOrgID string `json:"custodian_org_id"`
	LenderOrgID    string `json:"lender_org_id"`
	Units          int64  `json:"units"`
	Priority       int    `json:"priority"`
	Status         string `json:"status"` // PENDING ENDORSED RELEASED
	ConsentHash    string `json:"consent_hash"`
	LineID         string `json:"line_id,omitempty"`
}

type CreditLineRecord struct {
	ID           string             `json:"id"`
	BorrowerID   string             `json:"borrower_id"`
	LenderOrgID  string             `json:"lender_org_id"`
	PledgeIDs    []string           `json:"pledge_ids"`
	Sanctioned   int64              `json:"sanctioned"`
	Drawn        int64              `json:"drawn"`
	DrawingPower int64              `json:"drawing_power"`
	Available    int64              `json:"available"`
	TotalMV      int64              `json:"total_market_value"`
	LTVBps       int                `json:"ltv_bps"`
	Margin       shared.MarginState `json:"margin_state"`
	CureDeadline *time.Time         `json:"cure_deadline,omitempty"`
	Status       shared.LineStatus  `json:"status"`
	Drawdowns    map[string]int64   `json:"drawdowns,omitempty"` // idempotency key -> amount
}

type AssetParams struct {
	AssetID    string `json:"asset_id"`
	HaircutBps int    `json:"haircut_bps"`
	RegCapBps  int    `json:"reg_cap_bps"` // regulatory max LTV on market value
}

type RevalueResult struct {
	Line          CreditLineRecord   `json:"line"`
	PreviousLTV   int                `json:"previous_ltv"`
	PreviousDP    int64              `json:"previous_drawing_power"`
	PreviousState shared.MarginState `json:"previous_state"`
	Tx            TxResult           `json:"tx"`
}

type LiquidationRecord struct {
	ID             string `json:"id"`
	LineID         string `json:"line_id"`
	PledgeID       string `json:"pledge_id"`
	Units          int64  `json:"units"`
	EstimatedValue int64  `json:"estimated_value"`
	Reason         string `json:"reason"`
	LenderOK       bool   `json:"lender_ok"`
	CustodianOK    bool   `json:"custodian_ok"`
	Status         string `json:"status"` // PROPOSED APPROVED INSTRUCTED CONFIRMED SETTLED
	Proceeds       int64  `json:"proceeds"`
}

type TransferRecord struct {
	ID             string          `json:"id"`
	SourceLineID   string          `json:"source_line_id"`
	DestLenderOrg  string          `json:"dest_lender_org"`
	DestSanctioned int64           `json:"dest_sanctioned"`
	Approvals      map[string]bool `json:"approvals"` // orgID -> approved
	Status         string          `json:"status"`    // REQUESTED APPROVED COMPLETED CANCELLED
}

type PledgeLedger interface {
	AttestHolding(ctx context.Context, c Caller, h Holding) (TxResult, error)
	CreatePledge(ctx context.Context, c Caller, p PledgeRecord) (TxResult, error)
	ApprovePledge(ctx context.Context, c Caller, pledgeID string) (TxResult, error)
	ReleasePledge(ctx context.Context, c Caller, pledgeID string) (TxResult, error)
	CheckAvailableUnits(ctx context.Context, positionID string) (int64, error)
}

type CreditLineLedger interface {
	CreateCreditLine(ctx context.Context, c Caller, l CreditLineRecord) (CreditLineRecord, TxResult, error)
	ActivateCreditLine(ctx context.Context, c Caller, id string) (CreditLineRecord, TxResult, error)
	RecordDrawdown(ctx context.Context, c Caller, id, idempotencyKey string, amount int64) (CreditLineRecord, TxResult, error)
	RecordRepayment(ctx context.Context, c Caller, id string, amount int64) (CreditLineRecord, TxResult, error)
	FreezeCreditLine(ctx context.Context, c Caller, id string) (CreditLineRecord, TxResult, error)
	LinkPledge(ctx context.Context, c Caller, lineID, pledgeID string) (CreditLineRecord, TxResult, error)
}

type PriceLedger interface {
	SubmitPrice(ctx context.Context, c Caller, p shared.PriceAttestation) (TxResult, error)
	SetAssetParams(ctx context.Context, c Caller, p AssetParams) (TxResult, error)
	GetLatestPrice(ctx context.Context, assetID string) (shared.PriceAttestation, error)
	GetPriceHistory(ctx context.Context, assetID string, limit int) ([]shared.PriceAttestation, error)
}

type MarginLedger interface {
	RevalueCreditLine(ctx context.Context, c Caller, id string, p shared.RiskParams, trigger time.Time) (RevalueResult, error)
}

type LiquidationLedger interface {
	InitiateLiquidation(ctx context.Context, c Caller, l LiquidationRecord) (TxResult, error)
	ApproveLiquidation(ctx context.Context, c Caller, id string) (LiquidationRecord, TxResult, error)
	RecordInstruction(ctx context.Context, c Caller, id string) (TxResult, error)
	ConfirmCustodianExecution(ctx context.Context, c Caller, id string, proceeds int64) (TxResult, error)
	ApplyLiquidationProceeds(ctx context.Context, c Caller, id string, p shared.RiskParams, trigger time.Time) (RevalueResult, error)
}

type PortabilityLedger interface {
	InitiateTransfer(ctx context.Context, c Caller, t TransferRecord) (TxResult, error)
	ApproveTransfer(ctx context.Context, c Caller, id string) (TransferRecord, TxResult, error)
	CompleteTransfer(ctx context.Context, c Caller, id, newLineID string) (CreditLineRecord, TxResult, error)
	CancelTransfer(ctx context.Context, c Caller, id string) (TxResult, error)
}

type QueryLedger interface {
	GetPledge(ctx context.Context, id string) (PledgeRecord, error)
	GetCreditLine(ctx context.Context, id string) (CreditLineRecord, error)
}

type Ledger interface {
	PledgeLedger
	CreditLineLedger
	PriceLedger
	MarginLedger
	LiquidationLedger
	PortabilityLedger
	QueryLedger
}
