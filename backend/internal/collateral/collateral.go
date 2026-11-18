package collateral

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct{ deps.Deps }

func New(d deps.Deps) *Service { return &Service{d} }

type PledgeRequest struct {
	PositionID string `json:"position_id"`
	Units      int64  `json:"units"` // micro-units
	LenderID   string `json:"lender_id"`
	Priority   int    `json:"lender_priority"`
	Consent    bool   `json:"borrower_consent"`
}

func (r PledgeRequest) Validate() error {
	switch {
	case r.PositionID == "":
		return shared.BadRequest("position_id required")
	case r.Units <= 0:
		return shared.BadRequest("units must be positive")
	case r.LenderID == "":
		return shared.BadRequest("lender_id required")
	case !r.Consent:
		return shared.BadRequest("borrower_consent must be true")
	}
	return nil
}

func reserved(ps []shared.Pledge) int64 {
	var n int64
	for _, p := range ps {
		if p.Status != shared.PledgeReleased {
			n += p.Units
		}
	}
	return n
}

// Hydrate computes derived valuation fields from live pledges and the latest price.
func (s *Service) Hydrate(ctx context.Context, p shared.CollateralPosition) (shared.CollateralPosition, error) {
	ps, err := s.Store.Pledges.List(ctx, func(x shared.Pledge) bool { return x.PositionID == p.ID })
	if err != nil {
		return p, err
	}
	p.PledgedUnits = reserved(ps)
	p.AvailableUnits = p.TotalUnits - p.PledgedUnits
	switch {
	case p.PledgedUnits == 0:
		p.EncumbranceStatus = "UNENCUMBERED"
	case p.AvailableUnits == 0:
		p.EncumbranceStatus = "FULLY_PLEDGED"
	default:
		p.EncumbranceStatus = "PARTIALLY_PLEDGED"
	}
	p.LenderPriority = 0
	for _, x := range ps {
		if x.Status != shared.PledgeReleased && (p.LenderPriority == 0 || x.LenderPriority < p.LenderPriority) {
			p.LenderPriority = x.LenderPriority
		}
	}
	if a, ok, _ := s.Store.Assets.Get(ctx, p.AssetID); ok {
		p.MarketValue = shared.MarketValue(p.TotalUnits, a.LatestPrice)
		p.Haircut = a.HaircutBps
		p.AdjustedValue = shared.AdjustedValue(p.MarketValue, a.HaircutBps)
	}
	return p, nil
}

func (s *Service) Positions(ctx context.Context, borrowerID string) ([]shared.CollateralPosition, error) {
	ps, err := s.Store.Positions.List(ctx, func(p shared.CollateralPosition) bool { return borrowerID == "" || p.BorrowerID == borrowerID })
	if err != nil {
		return nil, err
	}
	for i := range ps {
		if ps[i], err = s.Hydrate(ctx, ps[i]); err != nil {
			return nil, err
		}
	}
	return ps, nil
}

func (s *Service) CustodianPositions(ctx context.Context, orgID string) ([]shared.CollateralPosition, error) {
	all, err := s.Positions(ctx, "")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, p := range all {
		if p.CustodianID == orgID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) Assets(ctx context.Context) ([]shared.Asset, error) {
	a, err := s.Store.Assets.List(ctx, nil)
	sort.Slice(a, func(i, j int) bool { return a[i].AssetID < a[j].AssetID })
	return a, err
}

// CanSee: borrowers see their own, custodians/lenders only pledges naming their organisation.
func CanSee(a shared.Actor, p shared.Pledge) bool {
	switch a.Role {
	case shared.RoleAdmin:
		return true
	case shared.RoleBorrower:
		return p.BorrowerID == a.UserID
	case shared.RoleCustodian:
		return p.CustodianID == a.OrgID
	case shared.RoleLender:
		return p.LenderID == a.OrgID
	}
	return false
}

func (s *Service) ListPledges(ctx context.Context, a shared.Actor) ([]shared.Pledge, error) {
	return s.Store.Pledges.List(ctx, func(p shared.Pledge) bool { return CanSee(a, p) })
}

func (s *Service) GetPledge(ctx context.Context, a shared.Actor, id string) (shared.Pledge, error) {
	p, ok, err := s.Store.Pledges.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if !ok || !CanSee(a, p) {
		return p, shared.NotFound("pledge not found")
	}
	return p, nil
}

func (s *Service) CreatePledge(ctx context.Context, a shared.Actor, r PledgeRequest) (shared.Pledge, ledger.TxResult, error) {
	var zero ledger.TxResult
	if err := r.Validate(); err != nil {
		return shared.Pledge{}, zero, err
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	pos, ok, err := s.Store.Positions.Get(ctx, r.PositionID)
	if err != nil {
		return shared.Pledge{}, zero, err
	}
	if !ok || pos.BorrowerID != a.UserID {
		return shared.Pledge{}, zero, shared.NotFound("collateral position not found")
	}
	lender, ok, _ := s.Store.Orgs.Get(ctx, r.LenderID)
	if !ok || lender.OrganisationType != shared.OrgLender {
		return shared.Pledge{}, zero, shared.BadRequest("lender_id is not a lender organisation")
	}
	hp, err := s.Hydrate(ctx, pos)
	if err != nil {
		return shared.Pledge{}, zero, err
	}
	if r.Units > hp.AvailableUnits {
		return shared.Pledge{}, zero, shared.Conflict("requested units exceed available units")
	}
	now := s.Now().UTC()
	prio := r.Priority
	if prio <= 0 {
		prio = 1
	}
	id := shared.NewID()
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%s|%s", a.UserID, r.PositionID, r.Units, r.LenderID, now.Format("2006-01-02T15:04:05.000Z"))))
	consent := hex.EncodeToString(sum[:])
	tx, err := s.Ledger.CreatePledge(ctx, s.Auth.Platform(), ledger.PledgeRecord{ID: id, PositionID: pos.ID, BorrowerID: a.UserID, AssetID: pos.AssetID,
		CustodianOrgID: pos.CustodianID, LenderOrgID: r.LenderID, Units: r.Units, Priority: prio, ConsentHash: consent})
	s.Tx(ctx, tx, "pledge", id)
	if err != nil {
		return shared.Pledge{}, tx, err
	}
	p := shared.Pledge{ID: id, BorrowerID: a.UserID, PositionID: pos.ID, AssetID: pos.AssetID, CustodianID: pos.CustodianID, LenderID: r.LenderID,
		Units: r.Units, LenderPriority: prio, Status: shared.PledgePendingCustodian, ConsentAt: now, ConsentHash: consent, LedgerReference: tx.TxID, CreatedAt: now, UpdatedAt: now}
	if err := s.Store.Pledges.Put(ctx, p); err != nil {
		return p, tx, err
	}
	s.Notify.Notify(ctx, "", pos.CustodianID, "PLEDGE_PENDING", "New pledge awaiting custodian endorsement")
	s.Notify.Audit(ctx, "PLEDGE_CREATED", "pledge", id, tx.TxID, nil, p)
	return p, tx, nil
}

func (s *Service) CustodianApprove(ctx context.Context, a shared.Actor, id string) (shared.Pledge, ledger.TxResult, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	p, err := s.GetPledge(ctx, a, id)
	if err != nil {
		return p, ledger.TxResult{}, err
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return p, ledger.TxResult{}, err
	}
	prev := p
	tx, err := s.Ledger.ApprovePledge(ctx, c, id)
	s.Tx(ctx, tx, "pledge", id)
	if err != nil {
		return p, tx, err
	}
	p.Status, p.LedgerReference, p.UpdatedAt = shared.PledgeEndorsed, tx.TxID, s.Now().UTC()
	if err := s.Store.Pledges.Put(ctx, p); err != nil {
		return p, tx, err
	}
	s.Notify.Notify(ctx, p.BorrowerID, "", "PLEDGE_ENDORSED", "Your pledge was endorsed by the custodian")
	s.Notify.Audit(ctx, "PLEDGE_ENDORSED", "pledge", id, tx.TxID, prev, p)
	return p, tx, nil
}

// Release: a borrower requests; the custodian executes. The ledger refuses release while
// a loan is outstanding against the pledge.
func (s *Service) Release(ctx context.Context, a shared.Actor, id string) (shared.Pledge, ledger.TxResult, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	p, err := s.GetPledge(ctx, a, id)
	if err != nil {
		return p, ledger.TxResult{}, err
	}
	prev := p
	now := s.Now().UTC()
	if a.Role == shared.RoleBorrower {
		if p.Status != shared.PledgeEndorsed {
			return p, ledger.TxResult{}, shared.Conflict("only endorsed pledges can be released")
		}
		if p.CreditLineID != "" {
			if l, ok, _ := s.Store.Lines.Get(ctx, p.CreditLineID); ok && l.Status != shared.LineClosed && l.DrawnAmount > 0 {
				return p, ledger.TxResult{}, shared.Conflict("repay the outstanding amount before requesting release")
			}
		}
		p.Status, p.UpdatedAt = shared.PledgeReleaseRequested, now
		s.Notify.Notify(ctx, "", p.CustodianID, "RELEASE_REQUESTED", "Collateral release requested")
		s.Notify.Audit(ctx, "RELEASE_REQUESTED", "pledge", id, "", prev, p)
		return p, ledger.TxResult{}, s.Store.Pledges.Put(ctx, p)
	}
	if a.Role != shared.RoleCustodian && a.Role != shared.RoleAdmin {
		return p, ledger.TxResult{}, shared.Forbidden("not permitted")
	}
	if p.Status != shared.PledgeReleaseRequested {
		return p, ledger.TxResult{}, shared.Conflict("release has not been requested by the borrower")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return p, ledger.TxResult{}, err
	}
	tx, err := s.Ledger.ReleasePledge(ctx, c, id)
	s.Tx(ctx, tx, "pledge", id)
	if err != nil {
		return p, tx, err
	}
	p.Status, p.LedgerReference, p.UpdatedAt = shared.PledgeReleased, tx.TxID, now
	lineID := p.CreditLineID
	p.CreditLineID = ""
	if err := s.Store.Pledges.Put(ctx, p); err != nil {
		return p, tx, err
	}
	if lineID != "" {
		if l, ok, _ := s.Store.Lines.Get(ctx, lineID); ok {
			if rec, err := s.Ledger.GetCreditLine(ctx, lineID); err == nil {
				l = ledger.ProjectLine(l, rec, "", now)
				_ = s.Store.Lines.Put(ctx, l)
			}
		}
	}
	s.Notify.Notify(ctx, p.BorrowerID, "", "COLLATERAL_RELEASED", "Your collateral has been released")
	s.Notify.Audit(ctx, "PLEDGE_RELEASED", "pledge", id, tx.TxID, prev, p)
	return p, tx, nil
}

// PledgePreview shows the proposed drawing-power impact before the borrower confirms.
type PledgePreview struct {
	MarketValue   int64 `json:"market_value"`
	HaircutBps    int   `json:"haircut_bps"`
	AdjustedValue int64 `json:"adjusted_value"`
	RegLimit      int64 `json:"regulatory_limit"`
	MaxDrawing    int64 `json:"indicative_drawing_power"`
}

// Preview is a preliminary calculation; the ledger result is authoritative.
func (s *Service) Preview(ctx context.Context, a shared.Actor, positionID string, units int64) (PledgePreview, error) {
	pos, ok, err := s.Store.Positions.Get(ctx, positionID)
	if err != nil || !ok || pos.BorrowerID != a.UserID {
		return PledgePreview{}, shared.NotFound("collateral position not found")
	}
	ast, _, _ := s.Store.Assets.Get(ctx, pos.AssetID)
	mv := shared.MarketValue(units, ast.LatestPrice)
	adj := shared.AdjustedValue(mv, ast.HaircutBps)
	reg := shared.MulDiv(mv, int64(s.Cfg.RegCapBps[ast.AssetClass]), 10000)
	return PledgePreview{mv, ast.HaircutBps, adj, reg, shared.Min64(adj, reg)}, nil
}

var _ = repository.Page{}
