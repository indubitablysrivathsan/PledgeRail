package liquidation

import (
	"fmt"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/models"
)

// Contract records liquidation instructions and outcomes. It NEVER sells assets:
// the custodian redeems externally and ConfirmCustodianExecution attests the result.
type Contract struct{ RP models.RiskParams }

func (c Contract) rp() models.RiskParams {
	if c.RP.MarginCallBps == 0 {
		return models.DefaultRiskParams()
	}
	return c.RP
}

func load(s access.Stub, id string) (*models.Liquidation, *models.CreditLine, *models.Pledge, error) {
	q, err := access.Get[models.Liquidation](s, models.Key("liq", id))
	if err != nil {
		return nil, nil, nil, err
	}
	l, err := access.GetCreditLine(s, q.LineID)
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := access.GetPledge(s, q.PledgeID)
	return q, l, p, err
}

func (c Contract) InitiateLiquidation(s access.Stub, q models.Liquidation) error {
	isOperator := false
	lenderOrg, err := access.Caller(s, "LENDER")
	if err != nil {
		if _, err2 := access.Caller(s, "NETWORK_OPERATOR"); err2 != nil {
			return err
		}
		isOperator = true
	}
	if q.ID == "" {
		return fmt.Errorf("%w: liquidation id required", access.ErrInvalid)
	}
	if b, _ := s.GetState(models.Key("liq", q.ID)); b != nil {
		return access.ErrConflict
	}
	l, err := access.GetCreditLine(s, q.LineID)
	if err != nil {
		return err
	}
	if !isOperator && lenderOrg != l.LenderOrg {
		return fmt.Errorf("%w: only the line's lender or network operator may initiate liquidation", access.ErrUnauthorized)
	}
	if l.Status != "ACTIVE" && l.Status != "FROZEN" {
		return fmt.Errorf("%w: line is not live", access.ErrConflict)
	}
	_ = models.Valuate(access.Loader{S: s}, l, c.rp(), s.TxTime(), true)
	p, err := access.GetPledge(s, q.PledgeID)
	if err != nil || p.LineID != l.ID {
		return fmt.Errorf("%w: pledge does not back line", access.ErrInvalid)
	}
	if models.Rank(l.Margin) < models.Rank(models.Call) {
		return fmt.Errorf("%w: line is not in margin call", access.ErrConflict)
	}
	if q.Units <= 0 || q.Units > p.Units {
		return access.ErrInvalid
	}
	px, err := access.Get[models.PriceAttestation](s, models.Key("price", p.AssetID))
	if err != nil || px.Price <= 0 {
		return fmt.Errorf("%w: no attested price for asset %s", access.ErrInvalid, p.AssetID)
	}
	minVal := models.MinLiquidationValue(l.Drawn, l.TotalMV, c.rp().SafeBps)
	maxUnits := models.Min(models.UnitsForValue(minVal, px.Price), p.Units)
	if q.Units > maxUnits {
		return fmt.Errorf("%w: units %d exceed minimum sale %d needed to restore safe LTV", access.ErrInvalid, q.Units, maxUnits)
	}
	q.Status, q.LenderOK, q.CustodianOK = "PROPOSED", false, false
	if err := access.Put(s, models.Key("liq", q.ID), q); err != nil {
		return err
	}
	return access.SetKeyEndorsement(s, models.Key("liq", q.ID), l.LenderOrg, p.CustodianOrg)
}

// ApproveLiquidation: lender and custodian must each approve (two separate endorsements).
func (Contract) ApproveLiquidation(s access.Stub, id string) (*models.Liquidation, error) {
	q, l, p, err := load(s, id)
	if err != nil {
		return nil, err
	}
	org := s.CallerOrg()
	if _, e := access.Caller(s, "LENDER"); e == nil && org == l.LenderOrg {
		q.LenderOK = true
	} else if _, e := access.Caller(s, "CUSTODIAN"); e == nil && org == p.CustodianOrg {
		q.CustodianOK = true
	} else {
		return nil, fmt.Errorf("%w: only the line's lender or the holding custodian may approve", access.ErrUnauthorized)
	}
	if q.Status == "PROPOSED" && q.LenderOK && q.CustodianOK {
		q.Status = "APPROVED"
	}
	return q, access.Put(s, models.Key("liq", id), q)
}

// RecordInstruction stores the invocation instruction; requires both approvals.
func (Contract) RecordInstruction(s access.Stub, id string) error {
	q, l, _, err := load(s, id)
	if err != nil {
		return err
	}
	if org, e := access.Caller(s, "LENDER"); e != nil || org != l.LenderOrg {
		return access.ErrUnauthorized
	}
	if q.Status != "APPROVED" {
		return fmt.Errorf("%w: needs lender and custodian approval", access.ErrConflict)
	}
	q.Status = "INSTRUCTED"
	return access.Put(s, models.Key("liq", id), q)
}

func (Contract) ConfirmCustodianExecution(s access.Stub, id string, proceeds int64) error {
	q, _, p, err := load(s, id)
	if err != nil {
		return err
	}
	if org, e := access.Caller(s, "CUSTODIAN"); e != nil || org != p.CustodianOrg {
		return access.ErrUnauthorized
	}
	if q.Status != "INSTRUCTED" || proceeds <= 0 {
		return fmt.Errorf("%w: not instructed or invalid proceeds", access.ErrConflict)
	}
	q.Status, q.Proceeds = "CONFIRMED", proceeds
	return access.Put(s, models.Key("liq", id), q)
}

// ApplyLiquidationProceeds reduces the loan and the pledged/held units, then revalues.
func (c Contract) ApplyLiquidationProceeds(s access.Stub, id string) (*models.CreditLine, error) {
	if _, e := access.Caller(s, "NETWORK_OPERATOR"); e != nil {
		return nil, e
	}
	q, l, p, err := load(s, id)
	if err != nil {
		return nil, err
	}
	if q.Status != "CONFIRMED" {
		return nil, fmt.Errorf("%w: custodian has not confirmed", access.ErrConflict)
	}
	apply := models.Min(q.Proceeds, l.Drawn)
	l.Drawn -= apply
	h, err := access.GetHolding(s, p.PositionID)
	if err != nil {
		return nil, err
	}
	p.Units -= q.Units
	h.TotalUnits -= q.Units
	h.ReservedUnits -= q.Units
	if p.Units <= 0 {
		p.Status, p.LineID = "RELEASED", ""
		var keep []string
		for _, x := range l.PledgeIDs {
			if x != p.ID {
				keep = append(keep, x)
			}
		}
		l.PledgeIDs = keep
	}
	q.Status = "SETTLED"
	_ = models.Valuate(models.OverlayReader{Base: access.Loader{S: s}, Pledges: map[string]models.Pledge{p.ID: *p}}, l, c.rp(), s.TxTime(), true)
	if err := access.PutHolding(s, *h); err != nil {
		return nil, err
	}
	if err := access.PutPledge(s, *p); err != nil {
		return nil, err
	}
	if err := access.Put(s, models.Key("liq", id), q); err != nil {
		return nil, err
	}
	return l, access.PutCreditLine(s, *l)
}
