package ledger

import (
	"time"

	"github.com/pledgerail/backend/internal/shared"
)

// ProjectLine copies authoritative ledger state onto the application projection.
func ProjectLine(l shared.CreditLine, r CreditLineRecord, txID string, now time.Time) shared.CreditLine {
	l.SanctionedLimit, l.DrawnAmount, l.DrawingPower, l.AvailableCredit = r.Sanctioned, r.Drawn, r.DrawingPower, r.Available
	l.TotalMarketValue, l.CurrentLTV, l.MarginState, l.CureDeadline, l.Status = r.TotalMV, r.LTVBps, r.Margin, r.CureDeadline, r.Status
	l.PledgeIDs = append([]string(nil), r.PledgeIDs...)
	if txID != "" {
		l.LedgerReference = txID
	}
	l.UpdatedAt = now.UTC()
	return l
}
