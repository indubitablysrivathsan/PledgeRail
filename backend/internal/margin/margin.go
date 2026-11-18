package margin

import (
	"context"
	"time"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/creditline"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/liquidation"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct {
	deps.Deps
	CL  *creditline.Service
	Liq *liquidation.Service
}

func New(d deps.Deps, cl *creditline.Service, liq *liquidation.Service) *Service {
	return &Service{d, cl, liq}
}

type RiskMetrics struct {
	VolatilityBps         *int  `json:"volatility_bps,omitempty"`
	RecommendedHaircutBps *int  `json:"recommended_haircut_bps,omitempty"`
	DrawdownBps           *int  `json:"drawdown_bps,omitempty"`
	PotentialBreach       *bool `json:"potential_breach,omitempty"`
}

// RevalueRequest is the event submitted by the risk engine (event_id doubles as idempotency key).
type RevalueRequest struct {
	EventID               string      `json:"event_id"`
	AssetID               string      `json:"asset_id"`
	Price                 int64       `json:"price"`
	PriceTimestamp        time.Time   `json:"price_timestamp"`
	AffectedCreditLineIDs []string    `json:"affected_credit_line_ids,omitempty"`
	RiskMetrics           RiskMetrics `json:"risk_metrics"`
	Source                string      `json:"source"`
}

type LineResult struct {
	CreditLineID string             `json:"credit_line_id"`
	TxID         string             `json:"tx_id"`
	TxStatus     ledger.TxStatus    `json:"tx_status"`
	MarginState  shared.MarginState `json:"margin_state"`
	LTV          int                `json:"current_ltv"`
	DrawingPower int64              `json:"drawing_power"`
	Error        string             `json:"error,omitempty"`
}

// Ack acknowledges processing; individual tx_status values (not the HTTP status) say
// whether the ledger committed each revaluation.
type Ack struct {
	EventID string       `json:"event_id"`
	Status  string       `json:"status"` // ACCEPTED | DUPLICATE | REJECTED
	Message string       `json:"message,omitempty"`
	Results []LineResult `json:"results"`
}

func (s *Service) Process(ctx context.Context, r RevalueRequest) (Ack, error) {
	ack := Ack{EventID: r.EventID, Status: "REJECTED", Results: []LineResult{}}
	if r.EventID == "" || r.AssetID == "" || r.Price <= 0 || r.PriceTimestamp.IsZero() {
		return ack, shared.BadRequest("event_id, asset_id, price and price_timestamp required")
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	if _, dup, _ := s.Store.Backend.GetKey(ctx, "risk-event", r.EventID); dup {
		ack.Status, ack.Message = "DUPLICATE", "event already processed"
		return ack, nil
	}
	latest, err := s.Ledger.GetLatestPrice(ctx, r.AssetID)
	if err != nil {
		return ack, shared.Unprocessable("no attested price on ledger for asset")
	}
	r.PriceTimestamp = r.PriceTimestamp.UTC().Truncate(time.Microsecond)
	switch {
	case r.PriceTimestamp.Before(latest.Timestamp):
		return ack, shared.Conflict("stale event: a newer attested price exists")
	case r.Price != latest.Price || !r.PriceTimestamp.Equal(latest.Timestamp):
		return ack, shared.Unprocessable("price provenance mismatch: event does not match the latest attested price")
	case s.Now().Sub(latest.Timestamp) > s.Cfg.MaxPriceAge:
		return ack, shared.Unprocessable("attested price is older than the allowed freshness window")
	}
	ast, ok, _ := s.Store.Assets.Find(ctx, func(a shared.Asset) bool { return a.AssetID == r.AssetID })
	if !ok {
		return ack, shared.NotFound("unknown asset")
	}
	if h := r.RiskMetrics.RecommendedHaircutBps; h != nil {
		hb := *h
		if max := s.Cfg.MaxHaircutBps[ast.AssetClass]; hb > max {
			hb = max
		}
		if hb < 0 {
			hb = 0
		}
		if hb != ast.HaircutBps {
			tx, err := s.Ledger.SetAssetParams(ctx, s.Auth.Platform(), ledger.AssetParams{AssetID: r.AssetID, HaircutBps: hb, RegCapBps: s.Cfg.RegCapBps[ast.AssetClass]})
			s.Tx(ctx, tx, "asset", ast.ID)
			if err != nil {
				return ack, err
			}
			ast.HaircutBps = hb
			_ = s.Store.Assets.Put(ctx, ast)
		}
	}
	ids := r.AffectedCreditLineIDs
	if len(ids) == 0 {
		ids = s.linesForAsset(ctx, r.AssetID)
	}
	ack.Results = s.revalueLocked(ctx, ids, r.AssetID, r.PriceTimestamp)
	ack.Status = "ACCEPTED"
	if _, _, err := s.Store.Backend.ClaimKey(ctx, "risk-event", r.EventID, "done"); err != nil {
		return ack, err
	}
	s.Notify.Audit(ctx, "RISK_EVENT_PROCESSED", "risk_event", r.EventID, "", nil, ack)
	return ack, nil
}

// linesForAsset takes the ledger asset code (e.g. MF-DEMO-EQ); DB pledges reference the asset UUID.
func (s *Service) linesForAsset(ctx context.Context, code string) []string {
	ast, ok, _ := s.Store.Assets.Find(ctx, func(a shared.Asset) bool { return a.AssetID == code })
	if !ok {
		return nil
	}
	ps, _ := s.Store.Pledges.List(ctx, func(p shared.Pledge) bool {
		return p.AssetID == ast.ID && p.Status == shared.PledgeEndorsed && p.CreditLineID != ""
	})
	seen := map[string]bool{}
	var out []string
	for _, p := range ps {
		if !seen[p.CreditLineID] {
			seen[p.CreditLineID] = true
			out = append(out, p.CreditLineID)
		}
	}
	return out
}

func (s *Service) revalueLocked(ctx context.Context, ids []string, asset string, trigger time.Time) []LineResult {
	out := []LineResult{}
	for _, id := range ids {
		l, ok, _ := s.Store.Lines.Get(ctx, id)
		if !ok || (l.Status != shared.LineActive && l.Status != shared.LineFrozen) {
			continue
		}
		l, _, err := s.CL.ReevaluateLocked(ctx, id, trigger)
		r := LineResult{CreditLineID: id, MarginState: l.MarginState, LTV: l.CurrentLTV, DrawingPower: l.DrawingPower, TxID: l.LedgerReference, TxStatus: ledger.TxCommitted}
		if err != nil {
			r.Error, r.TxStatus = err.Error(), ledger.TxFailed
		} else if _, err := s.Liq.ProposeLocked(ctx, l); err != nil {
			r.Error = "liquidation proposal: " + err.Error()
		}
		out = append(out, r)
	}
	return out
}

// OnPriceAccepted is the local fallback used when no risk engine is configured/reachable.
func (s *Service) OnPriceAccepted(ctx context.Context, p shared.PriceAttestation) []LineResult {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	return s.revalueLocked(ctx, s.linesForAsset(ctx, p.AssetID), p.AssetID, p.Timestamp)
}

// RevalueLine is a manual lender/admin trigger for one line.
func (s *Service) RevalueLine(ctx context.Context, a shared.Actor, id string) (shared.CreditLine, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	if _, err := s.CL.Get(ctx, a, id); err != nil {
		return shared.CreditLine{}, err
	}
	l, _, err := s.CL.ReevaluateLocked(ctx, id, s.Now())
	if err != nil {
		return l, err
	}
	_, err = s.Liq.ProposeLocked(ctx, l)
	return l, err
}

type CureRequest struct {
	Method   string `json:"method"` // REPAY | ADD_COLLATERAL | SUBSTITUTE
	Amount   int64  `json:"amount,omitempty"`
	PledgeID string `json:"pledge_id,omitempty"`
}

type CureResult struct {
	CreditLine shared.CreditLine   `json:"credit_line"`
	Event      *shared.MarginEvent `json:"event,omitempty"`
	Cured      bool                `json:"cured"`
}

func (s *Service) Cure(ctx context.Context, a shared.Actor, lineID string, r CureRequest) (CureResult, error) {
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	var (
		l   shared.CreditLine
		ev  *shared.MarginEvent
		err error
	)
	switch r.Method {
	case "REPAY":
		l, ev, err = s.CL.RepayLocked(ctx, a, lineID, r.Amount)
	case "ADD_COLLATERAL", "SUBSTITUTE":
		if r.PledgeID == "" {
			return CureResult{}, shared.BadRequest("pledge_id required")
		}
		if a.Role != shared.RoleBorrower {
			return CureResult{}, shared.Forbidden("only the borrower may add collateral")
		}
		l, ev, err = s.CL.LinkPledgeLocked(ctx, a, lineID, r.PledgeID)
	default:
		return CureResult{}, shared.BadRequest("method must be REPAY, ADD_COLLATERAL or SUBSTITUTE")
	}
	if err != nil {
		return CureResult{}, err
	}
	if l.MarginState == shared.MarginLiquidation {
		_, _ = s.Liq.ProposeLocked(ctx, l)
	}
	return CureResult{l, ev, l.MarginState.Rank() < shared.MarginCall.Rank()}, nil
}

func (s *Service) visible(a shared.Actor, e shared.MarginEvent) bool {
	switch a.Role {
	case shared.RoleAdmin:
		return true
	case shared.RoleBorrower:
		return e.BorrowerID == a.UserID
	case shared.RoleLender:
		return e.LenderID == a.OrgID
	}
	return false
}

func (s *Service) Events(ctx context.Context, a shared.Actor) ([]shared.MarginEvent, error) {
	return s.Store.MarginEvents.List(ctx, func(e shared.MarginEvent) bool { return s.visible(a, e) })
}

func (s *Service) Event(ctx context.Context, a shared.Actor, id string) (shared.MarginEvent, error) {
	e, ok, err := s.Store.MarginEvents.Get(ctx, id)
	if err != nil {
		return e, err
	}
	if !ok || !s.visible(a, e) {
		return e, shared.NotFound("margin event not found")
	}
	return e, nil
}

var _ = collateral.New

type ExposurePosition struct {
	AssetID    string `json:"asset_id"` // ledger asset code
	Units      int64  `json:"units"`
	AssetClass string `json:"asset_class"`
}

type Exposure struct {
	CreditLineID string             `json:"credit_line_id"`
	Drawn        int64              `json:"drawn"`
	Sanctioned   int64              `json:"sanctioned"`
	Positions    []ExposurePosition `json:"positions"`
}

// Exposures is a read-only view for the risk engine (service-key authenticated).
func (s *Service) Exposures(ctx context.Context) ([]Exposure, error) {
	lines, err := s.Store.Lines.List(ctx, func(l shared.CreditLine) bool { return l.Status == shared.LineActive || l.Status == shared.LineFrozen })
	out := []Exposure{}
	for _, l := range lines {
		e := Exposure{CreditLineID: l.ID, Drawn: l.DrawnAmount, Sanctioned: l.SanctionedLimit, Positions: []ExposurePosition{}}
		for _, pid := range l.PledgeIDs {
			p, ok, _ := s.Store.Pledges.Get(ctx, pid)
			if !ok || p.Status != shared.PledgeEndorsed {
				continue
			}
			if a, ok, _ := s.Store.Assets.Get(ctx, p.AssetID); ok {
				e.Positions = append(e.Positions, ExposurePosition{a.AssetID, p.Units, string(a.AssetClass)})
			}
		}
		out = append(out, e)
	}
	return out, err
}
