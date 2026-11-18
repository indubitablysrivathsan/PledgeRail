package portability

import (
	"context"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct{ deps.Deps }

func New(d deps.Deps) *Service { return &Service{d} }

type CreateRequest struct {
	SourceCreditLineID  string `json:"source_credit_line_id"`
	DestinationLenderID string `json:"destination_lender_id"`
	DestSanctionedLimit int64  `json:"destination_sanctioned_limit"` // 0 = same as source
}

func canSee(a shared.Actor, r shared.PortabilityRequest) bool {
	switch a.Role {
	case shared.RoleAdmin:
		return true
	case shared.RoleBorrower:
		return r.BorrowerID == a.UserID
	case shared.RoleLender:
		return r.SourceLenderID == a.OrgID || r.DestinationLenderID == a.OrgID
	case shared.RoleCustodian:
		_, req := r.Approvals[a.OrgID]
		return req
	}
	return false
}

func (s *Service) List(ctx context.Context, a shared.Actor) ([]shared.PortabilityRequest, error) {
	return s.Store.Portability.List(ctx, func(r shared.PortabilityRequest) bool { return canSee(a, r) })
}

func (s *Service) Create(ctx context.Context, a shared.Actor, r CreateRequest) (shared.PortabilityRequest, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	line, ok, _ := s.Store.Lines.Get(ctx, r.SourceCreditLineID)
	if !ok || line.BorrowerID != a.UserID {
		return shared.PortabilityRequest{}, shared.NotFound("credit line not found")
	}
	dest, ok, _ := s.Store.Orgs.Get(ctx, r.DestinationLenderID)
	if !ok || dest.OrganisationType != shared.OrgLender || dest.ID == line.LenderID {
		return shared.PortabilityRequest{}, shared.BadRequest("destination must be a different lender organisation")
	}
	limit := r.DestSanctionedLimit
	if limit <= 0 {
		limit = line.SanctionedLimit
	}
	id := shared.NewID()
	tx, err := s.Ledger.InitiateTransfer(ctx, s.Auth.Platform(), ledger.TransferRecord{ID: id, SourceLineID: line.ID, DestLenderOrg: dest.ID, DestSanctioned: limit})
	s.Tx(ctx, tx, "portability", id)
	if err != nil {
		return shared.PortabilityRequest{}, err
	}
	rec, _ := s.Ledger.GetCreditLine(ctx, line.ID)
	req := shared.PortabilityRequest{ID: id, BorrowerID: a.UserID, SourceLenderID: line.LenderID, DestinationLenderID: dest.ID, SourceCreditLineID: line.ID,
		OutstandingAmount: rec.Drawn, DestSanctionedLimit: limit, CollateralIDs: line.PledgeIDs, Approvals: map[string]bool{line.LenderID: false, dest.ID: false}, Status: "REQUESTED", CreatedAt: s.Now().UTC()}
	for _, pid := range line.PledgeIDs {
		p, _, _ := s.Store.Pledges.Get(ctx, pid)
		req.Approvals[p.CustodianID] = false
	}
	s.Notify.Notify(ctx, "", line.LenderID, "PORTABILITY_REQUESTED", "Borrower requested a transfer of the credit line")
	s.Notify.Notify(ctx, "", dest.ID, "PORTABILITY_REQUESTED", "Borrower requested a transfer to your organisation")
	s.Notify.Audit(ctx, "PORTABILITY_REQUESTED", "portability", id, tx.TxID, nil, req)
	return req, s.Store.Portability.Put(ctx, req)
}

func (s *Service) Approve(ctx context.Context, a shared.Actor, id string) (shared.PortabilityRequest, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	req, ok, _ := s.Store.Portability.Get(ctx, id)
	if !ok || !canSee(a, req) {
		return req, shared.NotFound("portability request not found")
	}
	if a.Role != shared.RoleLender && a.Role != shared.RoleCustodian {
		return req, shared.Forbidden("only the source/destination lender or custodian may approve")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return req, err
	}
	rec, tx, err := s.Ledger.ApproveTransfer(ctx, c, id)
	s.Tx(ctx, tx, "portability", id)
	if err != nil {
		return req, err
	}
	req.Approvals, req.Status = rec.Approvals, rec.Status
	s.Notify.Audit(ctx, "PORTABILITY_APPROVED", "portability", id, tx.TxID, nil, req)
	return req, s.Store.Portability.Put(ctx, req)
}

// Complete performs the atomic ledger transfer and rewires the projection.
func (s *Service) Complete(ctx context.Context, a shared.Actor, id string) (shared.PortabilityRequest, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	req, ok, _ := s.Store.Portability.Get(ctx, id)
	if !ok || !canSee(a, req) {
		return req, shared.NotFound("portability request not found")
	}
	if a.Role == shared.RoleCustodian {
		return req, shared.Forbidden("not permitted")
	}
	newID := shared.NewID()
	rec, tx, err := s.Ledger.CompleteTransfer(ctx, s.Auth.Platform(), id, newID)
	s.Tx(ctx, tx, "portability", id)
	if err != nil {
		return req, err
	}
	now := s.Now().UTC()
	src, _, _ := s.Store.Lines.Get(ctx, req.SourceCreditLineID)
	nl := ledger.ProjectLine(shared.CreditLine{ID: newID, BorrowerID: src.BorrowerID, LenderID: req.DestinationLenderID, CollateralPositionIDs: src.CollateralPositionIDs, CreatedAt: now}, rec, tx.TxID, now)
	src.Status, src.DrawnAmount, src.DrawingPower, src.AvailableCredit, src.PledgeIDs, src.UpdatedAt, src.LedgerReference = shared.LineClosed, 0, 0, 0, nil, now, tx.TxID
	for _, pid := range nl.PledgeIDs {
		if p, ok, _ := s.Store.Pledges.Get(ctx, pid); ok {
			p.LenderID, p.CreditLineID, p.UpdatedAt = req.DestinationLenderID, newID, now
			_ = s.Store.Pledges.Put(ctx, p)
		}
	}
	_ = s.Store.Lines.Put(ctx, src)
	if err := s.Store.Lines.Put(ctx, nl); err != nil {
		return req, err
	}
	req.Status, req.DestCreditLineID = "COMPLETED", newID
	s.Notify.Notify(ctx, req.BorrowerID, "", "PORTABILITY_COMPLETED", "Your credit line has moved to the new lender")
	s.Notify.Audit(ctx, "PORTABILITY_COMPLETED", "portability", id, tx.TxID, src, nl)
	return req, s.Store.Portability.Put(ctx, req)
}
