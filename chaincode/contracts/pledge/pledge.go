package pledge

import (
	"fmt"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/models"
)

type Contract struct{}

// AttestHolding: the custodian attests a borrower's holding (legal source of truth).
func (Contract) AttestHolding(s access.Stub, h models.Holding) error {
	org, err := access.Caller(s, "CUSTODIAN")
	if err != nil {
		return err
	}
	if org != h.CustodianOrg || h.TotalUnits <= 0 {
		return fmt.Errorf("%w: holding attestation", access.ErrInvalid)
	}
	h.ReservedUnits = 0
	return access.Put(s, models.Key("holding", h.PositionID), h)
}

// CreatePledge reserves units atomically within the transaction; MVCC on the holding key
// makes concurrent pledges conflict at commit, so units cannot be double-encumbered.
// Invoked by the platform (NETWORK_OPERATOR) with the borrower's consent hash.
func (Contract) CreatePledge(s access.Stub, p models.Pledge) error {
	if _, err := access.Caller(s, "NETWORK_OPERATOR"); err != nil {
		return err
	}
	h, err := access.Get[models.Holding](s, models.Key("holding", p.PositionID))
	if err != nil || h.BorrowerID != p.BorrowerID {
		return fmt.Errorf("%w: no attested holding for borrower", access.ErrInvalid)
	}
	if p.Units <= 0 || p.ConsentHash == "" {
		return fmt.Errorf("%w: units and consent required", access.ErrInvalid)
	}
	if b, _ := s.GetState(models.Key("pledge", p.ID)); b != nil {
		return access.ErrConflict
	}
	if p.Units > h.TotalUnits-h.ReservedUnits {
		return fmt.Errorf("%w: insufficient available units (double encumbrance)", access.ErrConflict)
	}
	h.ReservedUnits += p.Units
	p.Status, p.AssetID, p.CustodianOrg, p.LineID = "PENDING", h.AssetID, h.CustodianOrg, ""
	if err := access.Put(s, models.Key("holding", h.PositionID), h); err != nil {
		return err
	}
	if err := access.Put(s, models.Key("pledgeb", p.BorrowerID+":"+p.ID), p.ID); err != nil {
		return err
	}
	return access.Put(s, models.Key("pledge", p.ID), p)
}

func (Contract) GetPledge(s access.Stub, id string) (*models.Pledge, error) {
	return access.Get[models.Pledge](s, models.Key("pledge", id))
}

func (c Contract) GetPledgesByBorrower(s access.Stub, borrower string) ([]models.Pledge, error) {
	ks, err := s.GetStateByPrefix(models.Key("pledgeb", borrower+":"))
	if err != nil {
		return nil, err
	}
	var out []models.Pledge
	for _, k := range ks {
		id, _ := access.Get[string](s, k)
		if p, err := c.GetPledge(s, *id); err == nil {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (c Contract) ApprovePledge(s access.Stub, id string) error {
	p, err := c.GetPledge(s, id)
	if err != nil {
		return err
	}
	org, err := access.Caller(s, "CUSTODIAN")
	if err != nil || org != p.CustodianOrg {
		return fmt.Errorf("%w: only the holding custodian may endorse", access.ErrUnauthorized)
	}
	if p.Status != "PENDING" {
		return fmt.Errorf("%w: invalid transition from %s", access.ErrConflict, p.Status)
	}
	p.Status = "ENDORSED"
	return access.Put(s, models.Key("pledge", id), p)
}

// ReleasePledge requires custodian endorsement and no outstanding loan against the pledge.
func (c Contract) ReleasePledge(s access.Stub, id string) error {
	p, err := c.GetPledge(s, id)
	if err != nil {
		return err
	}
	org, err := access.Caller(s, "CUSTODIAN")
	if err != nil || org != p.CustodianOrg {
		return fmt.Errorf("%w: release requires custodian endorsement", access.ErrUnauthorized)
	}
	if p.Status == "RELEASED" {
		return fmt.Errorf("%w: already released", access.ErrConflict)
	}
	if p.LineID != "" {
		l, err := access.Get[models.CreditLine](s, models.Key("line", p.LineID))
		if err == nil && l.Status != "CLOSED" {
			if l.Drawn > 0 {
				return fmt.Errorf("%w: loan outstanding", access.ErrConflict)
			}
			var keep []string
			for _, x := range l.PledgeIDs {
				if x != id {
					keep = append(keep, x)
				}
			}
			l.PledgeIDs = keep
			if err := access.Put(s, models.Key("line", l.ID), l); err != nil {
				return err
			}
		}
	}
	h, err := access.Get[models.Holding](s, models.Key("holding", p.PositionID))
	if err != nil {
		return err
	}
	h.ReservedUnits -= p.Units
	p.Status, p.LineID = "RELEASED", ""
	if err := access.Put(s, models.Key("holding", h.PositionID), h); err != nil {
		return err
	}
	return access.Put(s, models.Key("pledge", id), p)
}

func (Contract) CheckAvailableUnits(s access.Stub, positionID string) (int64, error) {
	h, err := access.Get[models.Holding](s, models.Key("holding", positionID))
	if err != nil {
		return 0, err
	}
	return h.TotalUnits - h.ReservedUnits, nil
}
