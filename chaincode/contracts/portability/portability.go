package portability

import (
	"fmt"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/models"
)

type Contract struct{ RP models.RiskParams }

func (c Contract) rp() models.RiskParams {
	if c.RP.MarginCallBps == 0 {
		return models.DefaultRiskParams()
	}
	return c.RP
}

func (c Contract) InitiateTransfer(s access.Stub, t models.Transfer) error {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return err
	}
	if b, _ := s.GetState(models.Key("transfer", t.ID)); b != nil {
		return access.ErrConflict
	}
	l, err := access.GetCreditLine(s, t.SourceLineID)
	if err != nil {
		return err
	}
	if l.Status != "ACTIVE" || t.DestLenderOrg == l.LenderOrg || t.DestSanctioned <= 0 {
		return fmt.Errorf("%w: line must be ACTIVE and destination lender different", access.ErrConflict)
	}
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	if models.Rank(l.Margin) >= models.Rank(models.Call) {
		return fmt.Errorf("%w: cannot transfer line in %s", access.ErrConflict, l.Margin)
	}
	t.Approvals = map[string]bool{l.LenderOrg: false, t.DestLenderOrg: false}
	for _, pid := range l.PledgeIDs {
		p, err := access.GetPledge(s, pid)
		if err != nil {
			return err
		}
		t.Approvals[p.CustodianOrg] = false
	}
	t.Status = "REQUESTED"
	if err := access.Put(s, models.Key("transfer", t.ID), t); err != nil {
		return err
	}
	orgs := make([]string, 0, len(t.Approvals))
	for org := range t.Approvals {
		orgs = append(orgs, org)
	}
	return access.SetKeyEndorsement(s, models.Key("transfer", t.ID), orgs...)
}

// ApproveTransfer: each required party (source lender, destination lender, custodians) approves once.
func (Contract) ApproveTransfer(s access.Stub, id string) (*models.Transfer, error) {
	t, err := access.Get[models.Transfer](s, models.Key("transfer", id))
	if err != nil {
		return nil, err
	}
	org := s.CallerOrg()
	if _, req := t.Approvals[org]; !req || t.Status != "REQUESTED" {
		return nil, fmt.Errorf("%w: not a required approver or transfer not pending", access.ErrUnauthorized)
	}
	t.Approvals[org] = true
	all := true
	for _, v := range t.Approvals {
		all = all && v
	}
	if all {
		t.Status = "APPROVED"
	}
	return t, access.Put(s, models.Key("transfer", id), t)
}

// CompleteTransfer moves collateral and debt to the destination lender in ONE transaction,
// so collateral is never unprotected between lenders.
func (c Contract) CompleteTransfer(s access.Stub, id, newLineID string) (*models.CreditLine, error) {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return nil, err
	}
	if b, _ := s.GetState(models.PublicKey("line", newLineID)); b != nil {
		return nil, access.ErrConflict
	}
	t, err := access.Get[models.Transfer](s, models.Key("transfer", id))
	if err != nil || t.Status != "APPROVED" {
		return nil, fmt.Errorf("%w: transfer not fully approved", access.ErrConflict)
	}
	src, err := access.GetCreditLine(s, t.SourceLineID)
	if err != nil || src.Status != "ACTIVE" {
		return nil, fmt.Errorf("%w: source line not active", access.ErrConflict)
	}
	nl := &models.CreditLine{ID: newLineID, BorrowerID: src.BorrowerID, LenderOrg: t.DestLenderOrg, PledgeIDs: append([]string(nil), src.PledgeIDs...),
		Sanctioned: t.DestSanctioned, Drawn: src.Drawn, Status: "ACTIVE", Margin: models.Healthy, Drawdowns: map[string]int64{}}
	_ = models.Valuate(access.Loader{S: s}, nl, c.rp(), s.TxTime(), true)
	if nl.DrawingPower < nl.Drawn {
		return nil, fmt.Errorf("%w: destination drawing power cannot cover outstanding amount", access.ErrInvalid)
	}
	for _, pid := range nl.PledgeIDs {
		p, err := access.GetPledge(s, pid)
		if err != nil {
			return nil, err
		}
		p.LenderOrg, p.LineID = t.DestLenderOrg, newLineID
		if err := access.PutPledge(s, *p); err != nil {
			return nil, err
		}
	}
	src.Drawn, src.PledgeIDs, src.Status, src.DrawingPower, src.Available = 0, nil, "CLOSED", 0, 0
	t.Status = "COMPLETED"
	if err := access.PutCreditLine(s, *src); err != nil {
		return nil, err
	}
	if err := access.PutCreditLine(s, *nl); err != nil {
		return nil, err
	}
	return nl, access.Put(s, models.Key("transfer", id), t)
}

func (Contract) CancelTransfer(s access.Stub, id string) error {
	t, err := access.Get[models.Transfer](s, models.Key("transfer", id))
	if err != nil {
		return err
	}
	if _, req := t.Approvals[s.CallerOrg()]; !req || t.Status == "COMPLETED" || t.Status == "CANCELLED" {
		return fmt.Errorf("%w: cannot cancel", access.ErrUnauthorized)
	}
	t.Status = "CANCELLED"
	return access.Put(s, models.Key("transfer", id), t)
}
