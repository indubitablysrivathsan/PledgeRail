package margin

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

func (c Contract) operator(s access.Stub) error {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err == nil {
		return nil
	}
	_, err := access.Caller(s, "LENDER")
	return err
}

// RevalueCreditLine recomputes valuation and advances the margin state machine. The
// backend (on behalf of the risk engine) requests it; the contract validates independently.
func (c Contract) RevalueCreditLine(s access.Stub, id string) (*models.CreditLine, error) {
	if err := c.operator(s); err != nil {
		return nil, err
	}
	l, err := access.GetCreditLine(s, id)
	if err != nil {
		return nil, err
	}
	if l.Status != "ACTIVE" && l.Status != "FROZEN" {
		return nil, fmt.Errorf("%w: line not live", access.ErrConflict)
	}
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	return l, access.PutCreditLine(s, *l)
}

func (c Contract) GetMarginState(s access.Stub, id string) (string, error) {
	l, err := access.GetCreditLine(s, id)
	if err != nil {
		return "", err
	}
	if err := access.CanRead(s, l.LenderOrg); err != nil {
		return "", err
	}
	if l.Status == "ACTIVE" || l.Status == "FROZEN" {
		_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	}
	return l.Margin, nil
}

// TriggerMarginCall explicitly moves a line to MARGIN_CALL only if the LTV warrants it.
func (c Contract) TriggerMarginCall(s access.Stub, id string) (*models.CreditLine, error) {
	l, err := c.RevalueCreditLine(s, id)
	if err != nil {
		return nil, err
	}
	if models.Rank(l.Margin) < models.Rank(models.Call) {
		return nil, fmt.Errorf("%w: LTV below margin-call threshold", access.ErrInvalid)
	}
	return l, nil
}

// CureMarginCall succeeds only if revaluation restores the safe LTV.
func (c Contract) CureMarginCall(s access.Stub, id string) (*models.CreditLine, error) {
	l, err := c.RevalueCreditLine(s, id)
	if err != nil {
		return nil, err
	}
	if models.Rank(l.Margin) >= models.Rank(models.Call) {
		return nil, fmt.Errorf("%w: LTV %d bps still above safe level", access.ErrInvalid, l.LTVBps)
	}
	return l, nil
}

// UpdateDrawingPower refreshes drawing power without advancing the margin state.
func (c Contract) UpdateDrawingPower(s access.Stub, id string) (*models.CreditLine, error) {
	if err := c.operator(s); err != nil {
		return nil, err
	}
	l, err := access.GetCreditLine(s, id)
	if err != nil {
		return nil, err
	}
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), false)
	if models.Rank(l.Margin) >= models.Rank(models.Call) && l.DrawingPower > l.Drawn {
		l.DrawingPower, l.Available = l.Drawn, 0
	}
	return l, access.PutCreditLine(s, *l)
}
