package creditline

import (
	"context"
	"fmt"
	"time"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct{ deps.Deps }

func New(d deps.Deps) *Service { return &Service{d} }

type CreateRequest struct {
	BorrowerID      string   `json:"borrower_id"`
	PledgeIDs       []string `json:"pledge_ids"`
	SanctionedLimit int64    `json:"sanctioned_limit"` // paise
}

func CanSee(a shared.Actor, l shared.CreditLine) bool {
	switch a.Role {
	case shared.RoleAdmin:
		return true
	case shared.RoleBorrower:
		return l.BorrowerID == a.UserID
	case shared.RoleLender:
		return l.LenderID == a.OrgID
	}
	return false
}

func (s *Service) List(ctx context.Context, a shared.Actor) ([]shared.CreditLine, error) {
	return s.Store.Lines.List(ctx, func(l shared.CreditLine) bool { return CanSee(a, l) })
}

func (s *Service) Get(ctx context.Context, a shared.Actor, id string) (shared.CreditLine, error) {
	l, ok, err := s.Store.Lines.Get(ctx, id)
	if err != nil {
		return l, err
	}
	if !ok || !CanSee(a, l) {
		return l, shared.NotFound("credit line not found")
	}
	return l, nil
}

func (s *Service) caller(ctx context.Context, a shared.Actor) (ledger.Caller, error) {
	return s.Auth.CallerFor(ctx, a.OrgID)
}

func (s *Service) Create(ctx context.Context, a shared.Actor, r CreateRequest) (shared.CreditLine, error) {
	if r.BorrowerID == "" || len(r.PledgeIDs) == 0 || r.SanctionedLimit <= 0 {
		return shared.CreditLine{}, shared.BadRequest("borrower_id, pledge_ids and positive sanctioned_limit required")
	}
	c, err := s.caller(ctx, a)
	if err != nil {
		return shared.CreditLine{}, err
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	var posIDs []string
	for _, pid := range r.PledgeIDs {
		p, ok, _ := s.Store.Pledges.Get(ctx, pid)
		if !ok || p.BorrowerID != r.BorrowerID || p.LenderID != a.OrgID {
			return shared.CreditLine{}, shared.NotFound("pledge " + pid + " not found for this borrower and lender")
		}
		posIDs = append(posIDs, p.PositionID)
	}
	id := shared.NewID()
	rec, tx, err := s.Ledger.CreateCreditLine(ctx, c, ledger.CreditLineRecord{ID: id, BorrowerID: r.BorrowerID, LenderOrgID: a.OrgID, PledgeIDs: r.PledgeIDs, Sanctioned: r.SanctionedLimit})
	s.Tx(ctx, tx, "credit_line", id)
	if err != nil {
		return shared.CreditLine{}, err
	}
	now := s.Now().UTC()
	l := ledger.ProjectLine(shared.CreditLine{ID: id, BorrowerID: r.BorrowerID, LenderID: a.OrgID, CollateralPositionIDs: posIDs, CreatedAt: now}, rec, tx.TxID, now)
	if err := s.Store.Lines.Put(ctx, l); err != nil {
		return l, err
	}
	for _, pid := range r.PledgeIDs {
		p, _, _ := s.Store.Pledges.Get(ctx, pid)
		p.CreditLineID, p.UpdatedAt = id, now
		_ = s.Store.Pledges.Put(ctx, p)
	}
	s.Notify.Notify(ctx, r.BorrowerID, "", "CREDIT_LINE_CREATED", "A secured credit line has been offered")
	s.Notify.Audit(ctx, "CREDIT_LINE_CREATED", "credit_line", id, tx.TxID, nil, l)
	return l, nil
}

func (s *Service) Activate(ctx context.Context, a shared.Actor, id string) (shared.CreditLine, error) {
	return s.lenderOp(ctx, a, id, "ACTIVATED", func(c ledger.Caller) (ledger.CreditLineRecord, ledger.TxResult, error) {
		return s.Ledger.ActivateCreditLine(ctx, c, id)
	})
}

func (s *Service) Freeze(ctx context.Context, a shared.Actor, id string) (shared.CreditLine, error) {
	return s.lenderOp(ctx, a, id, "FROZEN", func(c ledger.Caller) (ledger.CreditLineRecord, ledger.TxResult, error) {
		return s.Ledger.FreezeCreditLine(ctx, c, id)
	})
}

func (s *Service) lenderOp(ctx context.Context, a shared.Actor, id, action string, f func(ledger.Caller) (ledger.CreditLineRecord, ledger.TxResult, error)) (shared.CreditLine, error) {
	c, err := s.caller(ctx, a)
	if err != nil {
		return shared.CreditLine{}, err
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	l, err := s.Get(ctx, a, id)
	if err != nil {
		return l, err
	}
	rec, tx, err := f(c)
	s.Tx(ctx, tx, "credit_line", id)
	if err != nil {
		return l, err
	}
	prev := l
	l = ledger.ProjectLine(l, rec, tx.TxID, s.Now())
	if err := s.Store.Lines.Put(ctx, l); err != nil {
		return l, err
	}
	s.Notify.Notify(ctx, l.BorrowerID, "", "CREDIT_LINE_"+action, "Your credit line is now "+string(l.Status))
	s.Notify.Audit(ctx, "CREDIT_LINE_"+action, "credit_line", id, tx.TxID, prev, l)
	return l, nil
}

// Repay applies a borrower repayment, then re-evaluates margin state (a cure if it restores safe LTV).
func (s *Service) Repay(ctx context.Context, a shared.Actor, id string, amount int64) (shared.CreditLine, *shared.MarginEvent, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	return s.RepayLocked(ctx, a, id, amount)
}

func (s *Service) RepayLocked(ctx context.Context, a shared.Actor, id string, amount int64) (shared.CreditLine, *shared.MarginEvent, error) {
	l, err := s.Get(ctx, a, id)
	if err != nil {
		return l, nil, err
	}
	if a.Role != shared.RoleBorrower {
		return l, nil, shared.Forbidden("only the borrower may repay")
	}
	if amount <= 0 {
		return l, nil, shared.BadRequest("amount must be positive")
	}
	rec, tx, err := s.Ledger.RecordRepayment(ctx, s.Auth.Platform(), id, amount)
	s.Tx(ctx, tx, "credit_line", id)
	if err != nil {
		return l, nil, err
	}
	s.Notify.Audit(ctx, "REPAYMENT", "credit_line", id, tx.TxID, l, rec)
	// A repayment can cure a margin call: record the transition against the prior projection.
	return s.ApplyRevalueLocked(ctx, l, ledger.RevalueResult{Line: rec, Tx: tx}, s.Now())
}

// ReevaluateLocked asks the ledger to revalue a line, projects the result and records a
// margin event on any state or drawing-power change. Caller must hold Store.Mu.
func (s *Service) ReevaluateLocked(ctx context.Context, id string, trigger time.Time) (shared.CreditLine, *shared.MarginEvent, error) {
	l, ok, err := s.Store.Lines.Get(ctx, id)
	if err != nil || !ok {
		return l, nil, shared.NotFound("credit line not found")
	}
	res, err := s.Ledger.RevalueCreditLine(ctx, s.Auth.Platform(), id, s.Cfg.RiskParams, trigger)
	s.Tx(ctx, res.Tx, "credit_line", id)
	if err != nil {
		return l, nil, err
	}
	return s.ApplyRevalueLocked(ctx, l, res, trigger)
}

// ApplyRevalueLocked projects a ledger revaluation result and records any margin event.
func (s *Service) ApplyRevalueLocked(ctx context.Context, l shared.CreditLine, res ledger.RevalueResult, trigger time.Time) (shared.CreditLine, *shared.MarginEvent, error) {
	id := l.ID
	now := s.Now().UTC()
	prev := l
	res.PreviousState, res.PreviousDP, res.PreviousLTV = l.MarginState, l.DrawingPower, l.CurrentLTV
	l = ledger.ProjectLine(l, res.Line, res.Tx.TxID, now)
	if err := s.Store.Lines.Put(ctx, l); err != nil {
		return l, nil, err
	}
	var ev *shared.MarginEvent
	if res.Line.Margin != res.PreviousState || res.Line.DrawingPower != res.PreviousDP {
		status := "INFO"
		if l.MarginState.Rank() >= shared.MarginCall.Rank() {
			status = "OPEN"
		}
		if res.PreviousState.Rank() >= shared.MarginCall.Rank() && l.MarginState.Rank() < shared.MarginCall.Rank() {
			status = "CURED"
			s.closeOpenEvents(ctx, id, "CURED")
		}
		if res.PreviousState == shared.MarginCall && l.MarginState == shared.MarginLiquidation {
			s.closeOpenEvents(ctx, id, "ESCALATED")
		}
		e := shared.MarginEvent{ID: shared.NewID(), CreditLineID: id, LenderID: l.LenderID, BorrowerID: l.BorrowerID, PreviousLTV: res.PreviousLTV, CurrentLTV: l.CurrentLTV,
			PreviousDrawingPower: res.PreviousDP, CurrentDrawingPower: l.DrawingPower, PreviousState: res.PreviousState, MarginState: l.MarginState,
			CureDeadline: l.CureDeadline, TriggerPriceTimestamp: trigger.UTC(), EventTimestamp: now, Status: status, LedgerTxID: res.Tx.TxID}
		if l.MarginState.Rank() >= shared.MarginCall.Rank() {
			e.RequiredCureAmount = shared.RequiredRepayment(l.DrawnAmount, l.TotalMarketValue, s.Cfg.RiskParams.SafeBps)
		}
		if err := s.Store.MarginEvents.Put(ctx, e); err != nil {
			return l, nil, err
		}
		ev = &e
		msg := fmt.Sprintf("Margin state %s → %s (LTV %.2f%%)", res.PreviousState, l.MarginState, float64(l.CurrentLTV)/100)
		s.Notify.Notify(ctx, l.BorrowerID, "", "MARGIN_"+string(l.MarginState), msg)
		s.Notify.Notify(ctx, "", l.LenderID, "MARGIN_"+string(l.MarginState), msg)
		s.Notify.Audit(ctx, "MARGIN_REVALUED", "credit_line", id, res.Tx.TxID, prev, l)
	}
	return l, ev, nil
}

func (s *Service) closeOpenEvents(ctx context.Context, lineID, status string) {
	evs, _ := s.Store.MarginEvents.List(ctx, func(e shared.MarginEvent) bool { return e.CreditLineID == lineID && e.Status == "OPEN" })
	for _, e := range evs {
		e.Status = status
		_ = s.Store.MarginEvents.Put(ctx, e)
	}
}

// LinkPledgeLocked adds endorsed collateral to a line (additional-collateral cure).
func (s *Service) LinkPledgeLocked(ctx context.Context, a shared.Actor, lineID, pledgeID string) (shared.CreditLine, *shared.MarginEvent, error) {
	l, err := s.Get(ctx, a, lineID)
	if err != nil {
		return l, nil, err
	}
	p, err := collateral.New(s.Deps).GetPledge(ctx, a, pledgeID)
	if err != nil {
		return l, nil, err
	}
	rec, tx, err := s.Ledger.LinkPledge(ctx, s.Auth.Platform(), lineID, pledgeID)
	s.Tx(ctx, tx, "credit_line", lineID)
	if err != nil {
		return l, nil, err
	}
	now := s.Now().UTC()
	l.CollateralPositionIDs = append(l.CollateralPositionIDs, p.PositionID)
	p.CreditLineID, p.UpdatedAt = lineID, now
	if err := s.Store.Pledges.Put(ctx, p); err != nil {
		return l, nil, err
	}
	s.Notify.Audit(ctx, "COLLATERAL_ADDED", "credit_line", lineID, tx.TxID, nil, map[string]string{"pledge_id": pledgeID})
	return s.ApplyRevalueLocked(ctx, l, ledger.RevalueResult{Line: rec, Tx: tx}, now)
}
