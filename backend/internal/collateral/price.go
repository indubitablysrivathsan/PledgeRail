package collateral

import (
	"context"
	"encoding/json"
	"time"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
)

type PriceService struct {
	deps.Deps
	// OnAccepted is invoked after the ledger commits a price (wired to risk notification).
	OnAccepted func(ctx context.Context, p shared.PriceAttestation)
}

func NewPriceService(d deps.Deps) *PriceService { return &PriceService{Deps: d} }

type PriceRequest struct {
	AssetID   string     `json:"asset_id"`
	Price     int64      `json:"price"` // 1/10_000 INR per unit
	Timestamp *time.Time `json:"timestamp,omitempty"`
	Sequence  int64      `json:"sequence_number,omitempty"`
	Signature string     `json:"signature,omitempty"`
}

func (s *PriceService) Submit(ctx context.Context, a shared.Actor, r PriceRequest) (shared.PriceAttestation, ledger.TxResult, error) {
	if r.AssetID == "" || r.Price <= 0 {
		return shared.PriceAttestation{}, ledger.TxResult{}, shared.BadRequest("asset_id and positive price required")
	}
	s.Store.Mu.Lock()
	defer s.Store.Mu.Unlock()
	ast, ok, _ := s.Store.Assets.Find(ctx, func(x shared.Asset) bool { return x.AssetID == r.AssetID || x.ID == r.AssetID })
	if !ok {
		return shared.PriceAttestation{}, ledger.TxResult{}, shared.NotFound("unknown asset")
	}
	c, err := s.Auth.CallerFor(ctx, a.OrgID)
	if err != nil {
		return shared.PriceAttestation{}, ledger.TxResult{}, err
	}
	att := shared.PriceAttestation{ID: shared.NewID(), AssetID: ast.AssetID, Price: r.Price, Currency: "INR", Source: a.OrgID, Sequence: r.Sequence, Signature: r.Signature}
	att.Timestamp = s.Now().UTC().Truncate(time.Microsecond) // microsecond precision stays exact across Go/Python/JSON
	if r.Timestamp != nil {
		att.Timestamp = r.Timestamp.UTC().Truncate(time.Microsecond)
	}
	if att.Sequence == 0 {
		att.Sequence = 1
		if last, err := s.Ledger.GetLatestPrice(ctx, ast.AssetID); err == nil {
			att.Sequence = last.Sequence + 1
		}
	}
	if att.Signature == "" {
		if s.Cfg.DemoPriceKey == "" {
			return att, ledger.TxResult{}, shared.BadRequest("signature required (no demo signing key configured)")
		}
		att.Signature = ledger.SignPrice(s.Cfg.DemoPriceKey, att) // DEMO ONLY: server signs on behalf of publisher
	}
	tx, err := s.Ledger.SubmitPrice(ctx, c, att)
	s.Tx(ctx, tx, "price", att.ID)
	if err != nil {
		s.Notify.Audit(ctx, "PRICE_REJECTED", "price", att.AssetID, "", nil, map[string]any{"price": att.Price, "reason": err.Error()})
		return att, tx, err
	}
	if err := s.Store.PriceHistory.Put(ctx, att); err != nil {
		return att, tx, err
	}
	ast.LatestPrice, ast.PriceTimestamp, ast.PriceSource = att.Price, att.Timestamp, att.Source
	if err := s.Store.Assets.Put(ctx, ast); err != nil {
		return att, tx, err
	}
	s.Cache.Del(ctx, "history:"+att.AssetID)
	s.Notify.Audit(ctx, "PRICE_ACCEPTED", "price", att.ID, tx.TxID, nil, att)
	return att, tx, nil
}

func (s *PriceService) Latest(ctx context.Context) ([]shared.Asset, error) {
	return New(s.Deps).Assets(ctx)
}

func (s *PriceService) History(ctx context.Context, assetID string) ([]shared.PriceAttestation, error) {
	if v, ok := s.Cache.Get(ctx, "history:"+assetID); ok {
		var out []shared.PriceAttestation
		if json.Unmarshal([]byte(v), &out) == nil {
			return out, nil
		}
	}
	h, err := s.Store.PriceHistory.List(ctx, func(p shared.PriceAttestation) bool { return p.AssetID == assetID })
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(h); err == nil {
		s.Cache.Set(ctx, "history:"+assetID, string(b), 5*time.Second)
	}
	return h, nil
}
