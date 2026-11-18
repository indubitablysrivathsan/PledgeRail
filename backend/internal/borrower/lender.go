package borrower

import (
	"context"

	"github.com/pledgerail/backend/internal/shared"
)

type LenderDashboard struct {
	TotalOutstanding int64                `json:"total_outstanding_exposure"`
	TotalCollateral  int64                `json:"total_collateral_value"`
	AggregateLTV     int                  `json:"aggregate_ltv"`
	Healthy          int                  `json:"healthy_lines"`
	Watch            int                  `json:"watch_lines"`
	MarginCall       int                  `json:"margin_call_lines"`
	Liquidation      int                  `json:"liquidation_cases"`
	ByAssetClass     map[string]int64     `json:"asset_class_exposure"`
	RecentEvents     []shared.MarginEvent `json:"recent_events"`
}

func (s *Service) LenderLines(ctx context.Context, orgID string) ([]shared.CreditLine, error) {
	return s.Store.Lines.List(ctx, func(l shared.CreditLine) bool {
		return l.LenderID == orgID && l.Status != shared.LineClosed && l.Status != shared.LinePending
	})
}

func (s *Service) LenderDashboard(ctx context.Context, orgID string) (LenderDashboard, error) {
	d := LenderDashboard{ByAssetClass: map[string]int64{}, RecentEvents: []shared.MarginEvent{}}
	lines, err := s.LenderLines(ctx, orgID)
	if err != nil {
		return d, err
	}
	for _, l := range lines {
		d.TotalOutstanding += l.DrawnAmount
		d.TotalCollateral += l.TotalMarketValue
		switch l.MarginState {
		case shared.MarginHealthy:
			d.Healthy++
		case shared.MarginWatch:
			d.Watch++
		case shared.MarginCall:
			d.MarginCall++
		case shared.MarginLiquidation:
			d.Liquidation++
		}
		for _, pid := range l.PledgeIDs {
			if p, ok, _ := s.Store.Pledges.Get(ctx, pid); ok && p.Status == shared.PledgeEndorsed {
				if a, ok, _ := s.Store.Assets.Get(ctx, p.AssetID); ok {
					d.ByAssetClass[string(a.AssetClass)] += shared.MarketValue(p.Units, a.LatestPrice)
				}
			}
		}
	}
	d.AggregateLTV = shared.LTVBps(d.TotalOutstanding, d.TotalCollateral)
	evs, _ := s.Store.MarginEvents.List(ctx, func(e shared.MarginEvent) bool { return e.LenderID == orgID })
	for i := 0; i < len(evs); i++ {
		for j := i + 1; j < len(evs); j++ {
			if evs[j].EventTimestamp.After(evs[i].EventTimestamp) {
				evs[i], evs[j] = evs[j], evs[i]
			}
		}
	}
	if len(evs) > 10 {
		evs = evs[:10]
	}
	d.RecentEvents = evs
	return d, nil
}

type Exposure struct {
	BorrowerID   string `json:"borrower_id"`
	BorrowerName string `json:"borrower_name"`
	Outstanding  int64  `json:"outstanding"`
	Collateral   int64  `json:"collateral_value"`
	LTV          int    `json:"ltv"`
	Lines        int    `json:"lines"`
}

func (s *Service) LenderExposures(ctx context.Context, orgID string) ([]Exposure, error) {
	lines, err := s.LenderLines(ctx, orgID)
	m := map[string]*Exposure{}
	for _, l := range lines {
		e := m[l.BorrowerID]
		if e == nil {
			u, _, _ := s.Store.Users.Get(ctx, l.BorrowerID)
			e = &Exposure{BorrowerID: l.BorrowerID, BorrowerName: u.Name}
			m[l.BorrowerID] = e
		}
		e.Outstanding += l.DrawnAmount
		e.Collateral += l.TotalMarketValue
		e.Lines++
	}
	out := []Exposure{}
	for _, e := range m {
		e.LTV = shared.LTVBps(e.Outstanding, e.Collateral)
		out = append(out, *e)
	}
	return out, err
}

type RiskRow struct {
	CreditLineID       string             `json:"credit_line_id"`
	LTV                int                `json:"current_ltv"`
	MarginState        shared.MarginState `json:"margin_state"`
	DropToMarginCallBp int                `json:"price_drop_to_margin_call_bps"`
}

type RiskSummary struct {
	Thresholds shared.RiskParams `json:"thresholds"`
	Rows       []RiskRow         `json:"rows"`
	AtRisk     int               `json:"lines_within_10pct_of_margin_call"`
}

// RiskSummary reports how far collateral can fall (uniformly) before each line hits MARGIN_CALL.
func (s *Service) RiskSummary(ctx context.Context, orgID string, rp shared.RiskParams) (RiskSummary, error) {
	lines, err := s.LenderLines(ctx, orgID)
	out := RiskSummary{Thresholds: rp, Rows: []RiskRow{}}
	for _, l := range lines {
		drop := 0
		if l.DrawnAmount > 0 && l.TotalMarketValue > 0 {
			// MV*(1-x) = D/call  =>  x = 1 - D*10000/(call*MV)
			drop = 10000 - int(shared.MulDiv(l.DrawnAmount, 10000*10000, int64(rp.MarginCallBps)*l.TotalMarketValue))
			if drop < 0 {
				drop = 0
			}
		} else if l.DrawnAmount == 0 {
			drop = 10000
		}
		if drop < 1000 {
			out.AtRisk++
		}
		out.Rows = append(out.Rows, RiskRow{l.ID, l.CurrentLTV, l.MarginState, drop})
	}
	return out, err
}
