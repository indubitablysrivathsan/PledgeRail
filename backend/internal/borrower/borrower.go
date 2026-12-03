package borrower

import (
	"context"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type Service struct {
	deps.Deps
	Col *collateral.Service
}

func New(d deps.Deps, c *collateral.Service) *Service { return &Service{d, c} }

type Dashboard struct {
	TotalCollateralValue int64                       `json:"total_collateral_value"`
	TotalPledgedValue    int64                       `json:"total_pledged_value"`
	ActiveCreditLimit    int64                       `json:"active_credit_limit"`
	DrawnAmount          int64                       `json:"drawn_amount"`
	AvailableCredit      int64                       `json:"available_credit"`
	CurrentLTV           int                         `json:"current_ltv"`
	MarginCallLTVBps     int                         `json:"margin_call_ltv_bps"`
	MarginState          shared.MarginState          `json:"margin_state"`
	RecentTransactions   []shared.Payment            `json:"recent_transactions"`
	Positions            []shared.CollateralPosition `json:"active_positions"`
	CreditLines          []shared.CreditLine         `json:"credit_lines"`
}

func (s *Service) Dashboard(ctx context.Context, borrowerID string) (Dashboard, error) {
	d := Dashboard{MarginCallLTVBps: s.Cfg.RiskParams.MarginCallBps, MarginState: shared.MarginHealthy, RecentTransactions: []shared.Payment{}, Positions: []shared.CollateralPosition{}, CreditLines: []shared.CreditLine{}}
	ps, err := s.Col.Positions(ctx, borrowerID)
	if err != nil {
		return d, err
	}
	for _, p := range ps {
		d.TotalCollateralValue += p.MarketValue
		if p.PledgedUnits > 0 {
			d.TotalPledgedValue += shared.MulDiv(p.MarketValue, p.PledgedUnits, p.TotalUnits)
			d.Positions = append(d.Positions, p)
		}
	}
	lines, _ := s.Store.Lines.List(ctx, func(l shared.CreditLine) bool { return l.BorrowerID == borrowerID && l.Status != shared.LineClosed })
	var mv int64
	for _, l := range lines {
		if l.Status == shared.LineActive || l.Status == shared.LineFrozen {
			d.ActiveCreditLimit += l.SanctionedLimit
			d.DrawnAmount += l.DrawnAmount
			d.AvailableCredit += l.AvailableCredit
			mv += l.TotalMarketValue
			if l.MarginState.Rank() > d.MarginState.Rank() {
				d.MarginState = l.MarginState
			}
		}
	}
	d.CurrentLTV = shared.LTVBps(d.DrawnAmount, mv)
	d.CreditLines = lines
	pays, _ := s.Store.Payments.List(ctx, func(p shared.Payment) bool { return p.BorrowerID == borrowerID })
	if len(pays) > 5 {
		for i := 0; i < len(pays); i++ {
			for j := i + 1; j < len(pays); j++ {
				if pays[j].Timestamp.After(pays[i].Timestamp) {
					pays[i], pays[j] = pays[j], pays[i]
				}
			}
		}
		pays = pays[:5]
	}
	d.RecentTransactions = pays
	return d, nil
}
