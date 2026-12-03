package creditline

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

func load(s access.Stub, id string) (*models.CreditLine, error) {
	return access.GetCreditLine(s, id)
}

func (c Contract) CreateCreditLine(s access.Stub, l models.CreditLine) error {
	org, err := access.Caller(s, "LENDER")
	if err != nil || org != l.LenderOrg {
		return fmt.Errorf("%w: only an authorised lender may create a credit line", access.ErrUnauthorized)
	}
	if l.Sanctioned <= 0 || len(l.PledgeIDs) == 0 {
		return access.ErrInvalid
	}
	if b, _ := s.GetState(models.PublicKey("line", l.ID)); b != nil {
		return access.ErrConflict
	}
	pledges := make([]*models.Pledge, 0, len(l.PledgeIDs))
	for _, id := range l.PledgeIDs {
		p, err := access.GetPledge(s, id)
		if err != nil || p.BorrowerID != l.BorrowerID || p.Status != "ENDORSED" || p.LineID != "" || p.LenderOrg != l.LenderOrg {
			return fmt.Errorf("%w: pledge %s not eligible", access.ErrConflict, id)
		}
		pledges = append(pledges, p)
	}
	for _, p := range pledges {
		p.LineID = l.ID
		if err := access.PutPledge(s, *p); err != nil {
			return err
		}
	}
	l.Status, l.Margin, l.Drawn, l.Drawdowns = "PENDING", models.Healthy, 0, map[string]int64{}
	_ = models.Valuate(access.Loader{S: s}, &l, c.rp(), s.TxTime(), false)
	return access.PutCreditLine(s, l)
}

func (c Contract) lenderOp(s access.Stub, id string, f func(*models.CreditLine) error) (*models.CreditLine, error) {
	l, err := load(s, id)
	if err != nil {
		return nil, err
	}
	if org, err := access.Caller(s, "LENDER"); err != nil || org != l.LenderOrg {
		return nil, fmt.Errorf("%w: caller is not the lender of this line", access.ErrUnauthorized)
	}
	if err := f(l); err != nil {
		return nil, err
	}
	return l, access.PutCreditLine(s, *l)
}

func (c Contract) ActivateCreditLine(s access.Stub, id string) (*models.CreditLine, error) {
	return c.lenderOp(s, id, func(l *models.CreditLine) error {
		if l.Status != "PENDING" {
			return fmt.Errorf("%w: line is %s", access.ErrConflict, l.Status)
		}
		_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), false)
		if l.TotalMV <= 0 || l.DrawingPower <= 0 {
			return fmt.Errorf("%w: no valid pledged collateral", access.ErrInvalid)
		}
		l.Status = "ACTIVE"
		return nil
	})
}

func (c Contract) FreezeCreditLine(s access.Stub, id string) (*models.CreditLine, error) {
	return c.lenderOp(s, id, func(l *models.CreditLine) error {
		if l.Status != "ACTIVE" {
			return fmt.Errorf("%w: only ACTIVE lines can be frozen", access.ErrConflict)
		}
		l.Status = "FROZEN"
		return nil
	})
}

func (c Contract) GetCreditLine(s access.Stub, id string) (*models.CreditLine, error) {
	l, err := load(s, id)
	if err != nil {
		return nil, err
	}
	if err := access.CanRead(s, l.LenderOrg); err != nil {
		return nil, err
	}
	if l.Status == "ACTIVE" || l.Status == "FROZEN" {
		_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	}
	return l, nil
}

// RecordDrawdown is invoked by the UPI issuer; replays of an idempotency key are no-ops.
func (c Contract) RecordDrawdown(s access.Stub, id, key string, amount int64) (*models.CreditLine, error) {
	if _, err := access.Caller(s, "UPI_ISSUER"); err != nil {
		return nil, err
	}
	l, err := load(s, id)
	if err != nil {
		return nil, err
	}
	if key == "" || amount <= 0 {
		return nil, access.ErrInvalid
	}
	if prev, ok := l.Drawdowns[key]; ok {
		if prev != amount {
			return nil, fmt.Errorf("%w: idempotency key reused", access.ErrConflict)
		}
		return l, nil
	}
	if l.Status != "ACTIVE" {
		return nil, fmt.Errorf("%w: line is %s", access.ErrConflict, l.Status)
	}
	// Recompute from the latest prices before checking the limit. Without this the
	// check used the amount stored at the last revaluation, so after a price fall a
	// payment still cleared against the old limit until someone revalued the line.
	// Now one price transaction re-limits every line that pledges that asset.
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	if models.Rank(l.Margin) >= models.Rank(models.Call) {
		return nil, fmt.Errorf("%w: line is in %s", access.ErrConflict, l.Margin)
	}
	if amount > l.Available {
		return nil, fmt.Errorf("%w: exceeds available drawing power", access.ErrInvalid)
	}
	if models.LTVBps(l.Drawn+amount, l.TotalMV) >= c.rp().MarginCallBps {
		return nil, fmt.Errorf("%w: drawdown would reach margin-call threshold", access.ErrInvalid)
	}
	l.Drawn += amount
	l.Drawdowns[key] = amount
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	return l, access.PutCreditLine(s, *l)
}

// LinkPledge adds an endorsed pledge to an existing line: the "add collateral" cure for a
// margin call. Invoked by the platform (NETWORK_OPERATOR) with the borrower's consent, like
// CreatePledge. The pledge must belong to the line's borrower, favour the line's lender and
// not back another line. A live line is then revalued, so a sufficient top-up cures it here.
func (c Contract) LinkPledge(s access.Stub, lineID, pledgeID string) (*models.CreditLine, error) {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return nil, err
	}
	l, err := load(s, lineID)
	if err != nil {
		return nil, err
	}
	if l.Status == "CLOSED" {
		return nil, fmt.Errorf("%w: line is CLOSED", access.ErrConflict)
	}
	p, err := access.GetPledge(s, pledgeID)
	switch {
	case err != nil || p.BorrowerID != l.BorrowerID:
		return nil, fmt.Errorf("%w: pledge not found for borrower", access.ErrInvalid)
	case p.Status != "ENDORSED":
		return nil, fmt.Errorf("%w: pledge is not custodian-endorsed", access.ErrConflict)
	case p.LineID != "":
		return nil, fmt.Errorf("%w: pledge already backs a credit line", access.ErrConflict)
	case p.LenderOrg != l.LenderOrg:
		return nil, fmt.Errorf("%w: pledge is in favour of another lender", access.ErrUnauthorized)
	}
	p.LineID = l.ID
	l.PledgeIDs = append(l.PledgeIDs, p.ID)
	if err := access.PutPledge(s, *p); err != nil {
		return nil, err
	}
	// Fabric's GetState does not return this transaction's own pledge write, so valuation
	// reads the updated pledge through the overlay.
	live := l.Status == "ACTIVE" || l.Status == "FROZEN"
	_ = models.Valuate(models.OverlayReader{Base: access.Loader{S: s}, Pledges: map[string]models.Pledge{p.ID: *p}}, l, c.rp(), s.TxTime(), live)
	return l, access.PutCreditLine(s, *l)
}

func (c Contract) RecordRepayment(s access.Stub, id string, amount int64) (*models.CreditLine, error) {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return nil, err
	}
	l, err := load(s, id)
	if err != nil {
		return nil, err
	}
	if amount <= 0 || amount > l.Drawn {
		return nil, fmt.Errorf("%w: invalid repayment", access.ErrInvalid)
	}
	l.Drawn -= amount
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	return l, access.PutCreditLine(s, *l)
}
