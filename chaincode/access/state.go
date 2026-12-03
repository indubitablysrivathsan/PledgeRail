package access

import (
	"fmt"

	"github.com/pledgerail/chaincode/models"
)

// PutHolding splits Holding into public encumbrance state and private owner state.
func PutHolding(s Stub, h models.Holding) error {
	salt := ""
	if priv, err := GetPrivate[models.HoldingPrivate](s, models.CollectionHoldings, models.PrivateKey("holding", h.PositionID)); err == nil && priv.BorrowerID == h.BorrowerID {
		salt = priv.Salt
	} else {
		salt = models.DeterministicSalt(h.PositionID, s.TxTime())
	}
	pub := models.HoldingPublic{
		PositionID:    h.PositionID,
		AssetID:       h.AssetID,
		CustodianOrg:  h.CustodianOrg,
		TotalUnits:    h.TotalUnits,
		ReservedUnits: h.ReservedUnits,
		OwnerHash:     models.HashOwner(h.BorrowerID, salt),
	}
	priv := models.HoldingPrivate{
		PositionID: h.PositionID,
		BorrowerID: h.BorrowerID,
		Salt:       salt,
	}
	if err := Put(s, models.PublicKey("holding", h.PositionID), pub); err != nil {
		return err
	}
	return PutPrivate(s, models.CollectionHoldings, models.PrivateKey("holding", h.PositionID), priv)
}

// GetHolding hydrates Holding from public and private state and verifies the owner hash.
func GetHolding(s Stub, id string) (*models.Holding, error) {
	pub, err := Get[models.HoldingPublic](s, models.PublicKey("holding", id))
	if err != nil {
		return nil, err
	}
	priv, err := GetPrivate[models.HoldingPrivate](s, models.CollectionHoldings, models.PrivateKey("holding", id))
	if err != nil {
		return nil, err
	}
	if pub.OwnerHash != models.HashOwner(priv.BorrowerID, priv.Salt) {
		return nil, fmt.Errorf("%w: holding owner hash mismatch", ErrConflict)
	}
	return &models.Holding{
		PositionID:    pub.PositionID,
		BorrowerID:    priv.BorrowerID,
		AssetID:       pub.AssetID,
		CustodianOrg:  pub.CustodianOrg,
		TotalUnits:    pub.TotalUnits,
		ReservedUnits: pub.ReservedUnits,
	}, nil
}

// PutPledge splits Pledge into public encumbrance state and private borrower state.
func PutPledge(s Stub, p models.Pledge) error {
	salt := ""
	if priv, err := GetPrivate[models.PledgePrivate](s, models.CollectionLoans, models.PrivateKey("pledge", p.ID)); err == nil && priv.BorrowerID == p.BorrowerID {
		salt = priv.Salt
	} else {
		salt = models.DeterministicSalt(p.ID, s.TxTime())
	}
	pub := models.PledgePublic{
		ID:           p.ID,
		PositionID:   p.PositionID,
		AssetID:      p.AssetID,
		CustodianOrg: p.CustodianOrg,
		LenderOrg:    p.LenderOrg,
		Units:        p.Units,
		Priority:     p.Priority,
		Status:       p.Status,
		ConsentHash:  p.ConsentHash,
		LineID:       p.LineID,
		DetailsHash:  models.HashOwner(p.BorrowerID, salt),
	}
	priv := models.PledgePrivate{
		ID:         p.ID,
		BorrowerID: p.BorrowerID,
		Salt:       salt,
	}
	if err := Put(s, models.PublicKey("pledge", p.ID), pub); err != nil {
		return err
	}
	return PutPrivate(s, models.CollectionLoans, models.PrivateKey("pledge", p.ID), priv)
}

// GetPledge hydrates Pledge from public and private state and verifies the details hash.
func GetPledge(s Stub, id string) (*models.Pledge, error) {
	pub, err := Get[models.PledgePublic](s, models.PublicKey("pledge", id))
	if err != nil {
		return nil, err
	}
	priv, err := GetPrivate[models.PledgePrivate](s, models.CollectionLoans, models.PrivateKey("pledge", id))
	if err != nil {
		return nil, err
	}
	if pub.DetailsHash != models.HashOwner(priv.BorrowerID, priv.Salt) {
		return nil, fmt.Errorf("%w: pledge details hash mismatch", ErrConflict)
	}
	return &models.Pledge{
		ID:           pub.ID,
		PositionID:   pub.PositionID,
		BorrowerID:   priv.BorrowerID,
		AssetID:      pub.AssetID,
		CustodianOrg: pub.CustodianOrg,
		LenderOrg:    pub.LenderOrg,
		Units:        pub.Units,
		Priority:     pub.Priority,
		Status:       pub.Status,
		ConsentHash:  pub.ConsentHash,
		LineID:       pub.LineID,
	}, nil
}

// PutCreditLine splits CreditLine into public valuation state and private loan terms.
func PutCreditLine(s Stub, l models.CreditLine) error {
	salt := ""
	if priv, err := GetPrivate[models.CreditLinePrivate](s, models.CollectionLoans, models.PrivateKey("line", l.ID)); err == nil && priv.BorrowerID == l.BorrowerID {
		salt = priv.Salt
	} else {
		salt = models.DeterministicSalt(l.ID, s.TxTime())
	}
	pub := models.CreditLinePublic{
		ID:           l.ID,
		LenderOrg:    l.LenderOrg,
		PledgeIDs:    l.PledgeIDs,
		Drawn:        l.Drawn,
		DrawingPower: l.DrawingPower,
		Available:    l.Available,
		TotalMV:      l.TotalMV,
		LTVBps:       l.LTVBps,
		Margin:       l.Margin,
		Status:       l.Status,
		CureDeadline: l.CureDeadline,
		TermsHash:    models.HashTerms(l.BorrowerID, l.Sanctioned, salt),
	}
	priv := models.CreditLinePrivate{
		ID:         l.ID,
		BorrowerID: l.BorrowerID,
		Sanctioned: l.Sanctioned,
		Drawdowns:  l.Drawdowns,
		Salt:       salt,
	}
	if err := Put(s, models.PublicKey("line", l.ID), pub); err != nil {
		return err
	}
	return PutPrivate(s, models.CollectionLoans, models.PrivateKey("line", l.ID), priv)
}

// GetCreditLine hydrates CreditLine from public and private state and verifies the terms hash.
func GetCreditLine(s Stub, id string) (*models.CreditLine, error) {
	pub, err := Get[models.CreditLinePublic](s, models.PublicKey("line", id))
	if err != nil {
		return nil, err
	}
	priv, err := GetPrivate[models.CreditLinePrivate](s, models.CollectionLoans, models.PrivateKey("line", id))
	if err != nil {
		return nil, err
	}
	if pub.TermsHash != models.HashTerms(priv.BorrowerID, priv.Sanctioned, priv.Salt) {
		return nil, fmt.Errorf("%w: credit line terms hash mismatch", ErrConflict)
	}
	return &models.CreditLine{
		ID:           pub.ID,
		BorrowerID:   priv.BorrowerID,
		LenderOrg:    pub.LenderOrg,
		PledgeIDs:    pub.PledgeIDs,
		Sanctioned:   priv.Sanctioned,
		Drawn:        pub.Drawn,
		DrawingPower: pub.DrawingPower,
		Available:    pub.Available,
		TotalMV:      pub.TotalMV,
		LTVBps:       pub.LTVBps,
		Margin:       pub.Margin,
		Status:       pub.Status,
		CureDeadline: pub.CureDeadline,
		Drawdowns:    priv.Drawdowns,
	}, nil
}
