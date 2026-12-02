package models

import "time"

// MaxPriceAge is how old a price may be before a line stops accepting new drawdowns.
const MaxPriceAge = 24 * time.Hour

// Reader is the read-only state access Valuate needs.
type Reader interface {
	Load(kind, id string, out any) error
}

// Valuate recomputes valuation; with trigger=true it also advances the margin state machine.
// On a margin breach drawing power is capped at the drawn amount (no further spending).
func Valuate(r Reader, l *CreditLine, rp RiskParams, now time.Time, trigger bool) error {
	var mv, adj, reg int64
	stale := false
	for _, pid := range l.PledgeIDs {
		var p Pledge
		if err := r.Load("pledge", pid, &p); err != nil || p.Status != "ENDORSED" {
			continue
		}
		var px PriceAttestation
		_ = r.Load("price", p.AssetID, &px)
		// Fail closed: a missing or stale price blocks new spending (below), but does
		// not by itself move the line into margin call or liquidation.
		if px.Price <= 0 || px.Timestamp.IsZero() || now.Sub(px.Timestamp) > MaxPriceAge {
			stale = true
		}
		prm := AssetParams{AssetID: p.AssetID, HaircutBps: 2000, RegCapBps: 5000}
		_ = r.Load("params", p.AssetID, &prm)
		v := MarketValue(p.Units, px.Price)
		mv += v
		adj += Adjusted(v, prm.HaircutBps)
		reg += MulDiv(v, int64(prm.RegCapBps), 10000)
	}
	l.TotalMV, l.LTVBps = mv, LTVBps(l.Drawn, mv)
	dp := Min(adj, l.Sanctioned, reg)
	if stale {
		dp = Min(dp, l.Drawn)
	}
	if trigger {
		prev := l.Margin
		expired := !l.CureDeadline.IsZero() && now.After(l.CureDeadline)
		l.Margin = NextMargin(prev, l.LTVBps, rp, expired)
		if Rank(l.Margin) >= Rank(Call) {
			dp = Min(dp, l.Drawn)
			if Rank(prev) < Rank(Call) || l.CureDeadline.IsZero() {
				l.CureDeadline = now.Add(time.Duration(rp.CureWindowSeconds) * time.Second)
			}
		} else {
			l.CureDeadline = time.Time{}
		}
	}
	l.DrawingPower = dp
	if l.Drawn < dp {
		l.Available = dp - l.Drawn
	} else {
		l.Available = 0
	}
	return nil
}

// OverlayReader serves in-flight (uncommitted) pledge changes, since Fabric's GetState
// does not return a transaction's own writes.
type OverlayReader struct {
	Base    Reader
	Pledges map[string]Pledge
}

func (o OverlayReader) Load(kind, id string, out any) error {
	if kind == "pledge" {
		if p, ok := o.Pledges[id]; ok {
			*(out.(*Pledge)) = p
			return nil
		}
	}
	return o.Base.Load(kind, id, out)
}
