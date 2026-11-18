package liquidation

import (
	"context"
	"sort"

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

func (s *Service) CanSee(ctx context.Context, a shared.Actor, l shared.Liquidation) bool {
	switch a.Role {
	case shared.RoleAdmin:
		return true
	case shared.RoleLender:
		return l.LenderID == a.OrgID
	case shared.RoleCustodian:
		return l.CustodianID == a.OrgID
	case shared.RoleBorrower:
		line, ok, _ := s.Store.Lines.Get(ctx, l.CreditLineID)
		return ok && line.BorrowerID == a.UserID
	}
	return false
}

func (s *Service) List(ctx context.Context, a shared.Actor) ([]shared.Liquidation, error) {
	all, err := s.Store.Liquidations.List(ctx, nil)
	out := all[:0]
	for _, l := range all {
		if s.CanSee(ctx, a, l) {
			out = append(out, l)
		}
	}
	return out, err
}

func (s *Service) get(ctx context.Context, a shared.Actor, id string) (shared.Liquidation, error) {
	l, ok, err := s.Store.Liquidations.Get(ctx, id)
	if err != nil {
		return l, err
	}
	if !ok || !s.CanSee(ctx, a, l) {
		return l, shared.NotFound("liquidation not found")
	}
	return l, nil
}

// ProposeLocked computes the minimum sale to restore the safe LTV and records proposals
// (one per pledge, largest first). It is idempotent while a proposal is open.
func (s *Service) ProposeLocked(ctx context.Context, line shared.CreditLine) ([]shared.Liquidation, error) {
	if line.MarginState != shared.MarginLiquidation {
		return nil, nil
	}
	open, _ := s.Store.Liquidations.List(ctx, func(l shared.Liquidation) bool { return l.CreditLineID == line.ID && l.ExecutionStatus != "SETTLED" })
	if len(open) > 0 {
		return open, nil
	}
	need := shared.MinLiquidationValue(line.DrawnAmount, line.TotalMarketValue, s.Cfg.RiskParams.SafeBps)
	if need <= 0 {
		return nil, nil
	}
	type cand struct {
		p     shared.Pledge
		price int64
		mv    int64
	}
	var cs []cand
	for _, pid := range line.PledgeIDs {
		p, ok, _ := s.Store.Pledges.Get(ctx, pid)
		if !ok || p.Status != shared.PledgeEndorsed {
			continue
		}
		a, _, _ := s.Store.Assets.Get(ctx, p.AssetID)
		cs = append(cs, cand{p, a.LatestPrice, shared.MarketValue(p.Units, a.LatestPrice)})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].mv > cs[j].mv })
	var out []shared.Liquidation
	now := s.Now().UTC()
	for _, c := range cs {
		if need <= 0 {
			break
		}
		take := shared.Min64(need, c.mv)
		units := shared.Min64(shared.UnitsForValue(take, c.price), c.p.Units)
		est := shared.MarketValue(units, c.price)
		l := shared.Liquidation{ID: shared.NewID(), CreditLineID: line.ID, PledgeID: c.p.ID, CollateralPositionID: c.p.PositionID, LenderID: line.LenderID,
			CustodianID: c.p.CustodianID, UnitsToSell: units, EstimatedValue: est, Reason: "Uncured margin breach: minimum sale to restore safe LTV",
			ExecutionStatus: "PROPOSED", CreatedAt: now, UpdatedAt: now}
		tx, err := s.Ledger.InitiateLiquidation(ctx, s.Auth.Platform(), ledger.LiquidationRecord{ID: l.ID, LineID: line.ID, PledgeID: c.p.ID, Units: units, EstimatedValue: est, Reason: l.Reason})
		s.Tx(ctx, tx, "liquidation", l.ID)
		if err != nil {
			return out, err
		}
		if err := s.Store.Liquidations.Put(ctx, l); err != nil {
			return out, err
		}
		s.Notify.Notify(ctx, "", line.LenderID, "LIQUIDATION_PROPOSED", "Partial liquidation proposed — approval required")
		s.Notify.Notify(ctx, "", l.CustodianID, "LIQUIDATION_PROPOSED", "Partial liquidation proposed — approval required")
		s.Notify.Notify(ctx, line.BorrowerID, "", "LIQUIDATION_PROPOSED", "Your margin call was not cured; partial liquidation proposed")
		s.Notify.Audit(ctx, "LIQUIDATION_PROPOSED", "liquidation", l.ID, tx.TxID, nil, l)
		out = append(out, l)
		need -= est
	}
	return out, nil
}

func (s *Service) Approve(ctx context.Context, a shared.Actor, id string) (shared.Liquidation, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	l, err := s.get(ctx, a, id)
	if err != nil {
		return l, err
	}
	if a.Role != shared.RoleLender && a.Role != shared.RoleCustodian {
		return l, shared.Forbidden("only the lender or custodian may approve")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return l, err
	}
	rec, tx, err := s.Ledger.ApproveLiquidation(ctx, c, id)
	s.Tx(ctx, tx, "liquidation", id)
	if err != nil {
		return l, err
	}
	prev := l
	l.LenderApproval, l.CustodianApproval, l.ExecutionStatus, l.UpdatedAt = rec.LenderOK, rec.CustodianOK, rec.Status, s.Now().UTC()
	s.Notify.Audit(ctx, "LIQUIDATION_APPROVED", "liquidation", id, tx.TxID, prev, l)
	return l, s.Store.Liquidations.Put(ctx, l)
}

// Execute records the lender's invocation instruction. The ledger never sells assets;
// the custodian performs the redemption externally and confirms it.
func (s *Service) Execute(ctx context.Context, a shared.Actor, id string) (shared.Liquidation, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	l, err := s.get(ctx, a, id)
	if err != nil {
		return l, err
	}
	if a.Role != shared.RoleLender {
		return l, shared.Forbidden("only the lender records the invocation instruction")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return l, err
	}
	tx, err := s.Ledger.RecordInstruction(ctx, c, id)
	s.Tx(ctx, tx, "liquidation", id)
	if err != nil {
		return l, err
	}
	l.ExecutionStatus, l.UpdatedAt = "INSTRUCTED", s.Now().UTC()
	s.Notify.Notify(ctx, "", l.CustodianID, "LIQUIDATION_INSTRUCTED", "Invocation instruction recorded — execute redemption and confirm")
	s.Notify.Audit(ctx, "LIQUIDATION_INSTRUCTED", "liquidation", id, tx.TxID, nil, l)
	return l, s.Store.Liquidations.Put(ctx, l)
}

// CustodianConfirm records the custodian's confirmation of the external redemption and
// applies the proceeds to the loan.
func (s *Service) CustodianConfirm(ctx context.Context, a shared.Actor, id string, proceeds int64) (shared.Liquidation, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	l, err := s.get(ctx, a, id)
	if err != nil {
		return l, err
	}
	if a.Role != shared.RoleCustodian {
		return l, shared.Forbidden("only the custodian confirms execution")
	}
	if proceeds <= 0 {
		return l, shared.BadRequest("proceeds_amount must be positive")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return l, err
	}
	tx, err := s.Ledger.ConfirmCustodianExecution(ctx, c, id, proceeds)
	s.Tx(ctx, tx, "liquidation", id)
	if err != nil {
		return l, err
	}
	l.ProceedsAmount, l.ExecutionStatus = proceeds, "CONFIRMED"
	res, err := s.Ledger.ApplyLiquidationProceeds(ctx, s.Auth.Platform(), id, s.Cfg.RiskParams, s.Now())
	s.Tx(ctx, res.Tx, "liquidation", id)
	if err != nil {
		_ = s.Store.Liquidations.Put(ctx, l)
		return l, err
	}
	l.ExecutionStatus, l.UpdatedAt = "SETTLED", s.Now().UTC()
	// project reduced units onto pledge and position
	if p, ok, _ := s.Store.Pledges.Get(ctx, l.PledgeID); ok {
		p.Units -= l.UnitsToSell
		if p.Units <= 0 {
			p.Status, p.CreditLineID = shared.PledgeReleased, ""
		}
		p.UpdatedAt = l.UpdatedAt
		_ = s.Store.Pledges.Put(ctx, p)
	}
	if pos, ok, _ := s.Store.Positions.Get(ctx, l.CollateralPositionID); ok {
		pos.TotalUnits -= l.UnitsToSell
		pos.UpdatedAt = l.UpdatedAt
		_ = s.Store.Positions.Put(ctx, pos)
	}
	line, _, _ := s.Store.Lines.Get(ctx, l.CreditLineID)
	if _, _, err := s.CL.ApplyRevalueLocked(ctx, line, res, s.Now()); err != nil {
		return l, err
	}
	s.Notify.Notify(ctx, line.BorrowerID, "", "LIQUIDATION_SETTLED", "Partial liquidation settled; proceeds applied to your loan")
	s.Notify.Audit(ctx, "LIQUIDATION_SETTLED", "liquidation", id, res.Tx.TxID, nil, l)
	return l, s.Store.Liquidations.Put(ctx, l)
}
