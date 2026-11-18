package payments

import (
	"context"
	"fmt"
	"strings"

	"github.com/pledgerail/backend/internal/creditline"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct {
	deps.Deps
	CL *creditline.Service
}

func New(d deps.Deps, cl *creditline.Service) *Service { return &Service{d, cl} }

type PayRequest struct {
	CreditLineID   string `json:"credit_line_id"`
	Recipient      string `json:"recipient"` // UPI VPA
	Amount         int64  `json:"amount"`    // paise
	Note           string `json:"note"`
	IdempotencyKey string `json:"idempotency_key"`
}

type PayResult struct {
	Payment  shared.Payment `json:"payment"`
	Replayed bool           `json:"replayed"`
}

func (r PayRequest) Validate() error {
	switch {
	case r.CreditLineID == "":
		return shared.BadRequest("credit_line_id required")
	case !strings.Contains(r.Recipient, "@") || len(r.Recipient) < 3:
		return shared.BadRequest("recipient must be a UPI address (name@bank)")
	case r.Amount <= 0:
		return shared.BadRequest("amount must be positive")
	case len(r.IdempotencyKey) < 8:
		return shared.BadRequest("idempotency_key (min 8 chars) required")
	}
	return nil
}

// Pay simulates a UPI debit. Approval is decided here against ledger drawing power,
// never by the client. A replayed idempotency key returns the original payment.
func (s *Service) Pay(ctx context.Context, a shared.Actor, r PayRequest) (PayResult, error) {
	if err := r.Validate(); err != nil {
		return PayResult{}, err
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	line, ok, err := s.Store.Lines.Get(ctx, r.CreditLineID)
	if err != nil {
		return PayResult{}, err
	}
	if !ok || line.BorrowerID != a.UserID {
		return PayResult{}, shared.NotFound("credit line not found")
	}
	scope := "payment:" + a.UserID
	payID := shared.NewID()
	existing, claimed, err := s.Store.Backend.ClaimKey(ctx, scope, r.IdempotencyKey, payID)
	if err != nil {
		return PayResult{}, err
	}
	if !claimed {
		p, ok, _ := s.Store.Payments.Get(ctx, existing)
		if !ok {
			return PayResult{}, shared.Conflict("idempotency key in use")
		}
		if p.Amount != r.Amount || p.CreditLineID != r.CreditLineID || p.Recipient != r.Recipient {
			return PayResult{}, shared.Conflict("idempotency key reused with a different request")
		}
		return PayResult{p, true}, nil
	}
	p := shared.Payment{ID: payID, CreditLineID: r.CreditLineID, BorrowerID: a.UserID, Amount: r.Amount, Recipient: r.Recipient, Note: r.Note,
		UPIReference: "UPI" + strings.ToUpper(strings.ReplaceAll(payID, "-", ""))[:16], IdempotencyKey: r.IdempotencyKey, Status: shared.PayInitiated, Timestamp: s.Now().UTC()}
	reject := func(reason string) (PayResult, error) {
		p.Status, p.RejectReason = shared.PayRejected, reason
		s.Notify.Audit(ctx, "PAYMENT_REJECTED", "payment", p.ID, p.LedgerTxID, nil, p)
		return PayResult{Payment: p}, s.Store.Payments.Put(ctx, p)
	}
	if line.Status != shared.LineActive {
		return reject(fmt.Sprintf("credit line is %s", line.Status))
	}
	issuer, ok, _ := s.Store.Orgs.Find(ctx, func(o shared.Organisation) bool { return o.OrganisationType == shared.OrgUPIIssuer })
	if !ok {
		return PayResult{}, shared.Err(503, "NO_UPI_ISSUER", "no UPI issuer organisation configured")
	}
	rec, tx, lerr := s.Ledger.RecordDrawdown(ctx, ledger.Caller{OrgID: issuer.ID, OrgType: shared.OrgUPIIssuer}, line.ID, r.IdempotencyKey, r.Amount)
	s.Tx(ctx, tx, "payment", p.ID)
	p.LedgerTxID = tx.TxID
	if lerr != nil {
		return reject(shared.AsAppError(lerr).Message)
	}
	p.Status = shared.PayApproved
	if _, _, err := s.CL.ApplyRevalueLocked(ctx, line, ledger.RevalueResult{Line: rec, Tx: tx}, s.Now()); err != nil {
		return PayResult{}, err
	}
	p.Status = shared.PaySettled // mock UPI settles immediately after approval
	s.Notify.Audit(ctx, "PAYMENT_SETTLED", "payment", p.ID, tx.TxID, nil, p)
	return PayResult{Payment: p}, s.Store.Payments.Put(ctx, p)
}

func (s *Service) List(ctx context.Context, a shared.Actor) ([]shared.Payment, error) {
	return s.Store.Payments.List(ctx, func(p shared.Payment) bool { return a.Role == shared.RoleAdmin || p.BorrowerID == a.UserID })
}

func (s *Service) Get(ctx context.Context, a shared.Actor, id string) (shared.Payment, error) {
	p, ok, err := s.Store.Payments.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if !ok || (a.Role != shared.RoleAdmin && p.BorrowerID != a.UserID) {
		return p, shared.NotFound("payment not found")
	}
	return p, nil
}
