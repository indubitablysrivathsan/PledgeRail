package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
)

// ledgerRoutes expose the ledger itself: which network the platform runs on, the recent
// ledger transactions, and live proofs read from the DRUNIX peers.
func (s *Server) ledgerRoutes() {
	app := s.app
	drunix, _ := app.Deps.Ledger.(*ledger.DrunixLedger)

	// Public, so the sign-in page can show that the platform is live on DRUNIX.
	s.public("GET /api/v1/ledger/status", func(r *http.Request) (int, any, error) {
		if drunix == nil {
			return 200, map[string]any{"network": "MOCK", "message": "in-process mock ledger (LEDGER_ADAPTER_MODE=mock)"}, nil
		}
		return 200, drunix.Status(r.Context()), nil
	})

	// Recent ledger transactions, newest first. Only operation metadata: no amounts or parties.
	s.route("GET /api/v1/ledger/transactions", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		txs, err := app.Deps.Store.LedgerTxs.List(r.Context(), func(t shared.LedgerTransaction) bool { return t.TxID != "" })
		if err != nil {
			return 0, nil, nil, err
		}
		sort.Slice(txs, func(i, j int) bool { return txs[i].CreatedAt.After(txs[j].CreatedAt) })
		if len(txs) > limit {
			txs = txs[:limit]
		}
		type row struct {
			TxID           string    `json:"tx_id"`
			Operation      string    `json:"operation"`
			Status         string    `json:"status"`
			EntityType     string    `json:"entity_type"`
			Network        string    `json:"network,omitempty"`
			BlockNumber    uint64    `json:"block_number,omitempty"`
			ValidationCode string    `json:"validation_code,omitempty"`
			CreatedAt      time.Time `json:"created_at"`
		}
		out := make([]row, 0, len(txs))
		for _, t := range txs {
			out = append(out, row{t.TxID, t.Operation, t.Status, t.EntityType, t.Network, t.BlockNumber, t.ValidationCode, t.CreatedAt})
		}
		return 200, out, nil, nil
	})

	// Asks the peers, right now, which block holds a transaction and whether it is VALID.
	s.route("GET /api/v1/ledger/tx/{txid}", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		if drunix == nil {
			return 0, nil, nil, shared.NotFound("not running on DRUNIX (mock ledger)")
		}
		p, err := drunix.TxStatus(r.Context(), r.PathValue("txid"))
		return 200, p, nil, err
	})

	// A credit line as the chaincode values it now, next to the platform's own record.
	s.route("GET /api/v1/ledger/credit-lines/{id}", []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		l, err := app.Lines.Get(r.Context(), a, r.PathValue("id")) // the same access rule as the credit-line page
		if err != nil {
			return 0, nil, nil, err
		}
		if drunix == nil {
			return 0, nil, nil, shared.NotFound("not running on DRUNIX (mock ledger)")
		}
		chain, err := drunix.ChainCreditLine(r.Context(), l.ID)
		if err != nil {
			return 0, nil, nil, err
		}
		return 200, map[string]any{"chain": json.RawMessage(chain), "platform": l, "read_at": time.Now().UTC(),
			"read_as": ledger.Org2MSP + " (lender organisation, member of the private loan collection)"}, nil, nil
	})
}

// PriceHeartbeat re-attests, as the price publisher, every asset price older than every.
// The chaincode stops new drawdowns on a price more than 24 hours old (fail closed), so a demo
// left running without a live price feed needs this. It runs once at start, then every 10 min.
func PriceHeartbeat(ctx context.Context, app *App, every time.Duration) {
	beat := func() {
		pubs, _ := app.Deps.Store.Orgs.List(ctx, func(o shared.Organisation) bool { return o.OrganisationType == shared.OrgPricePublisher })
		if len(pubs) == 0 {
			return
		}
		actor := shared.Actor{UserID: "price-heartbeat", Role: shared.RolePricePublisher, OrgID: pubs[0].ID}
		assets, _ := app.Deps.Store.Assets.List(ctx, nil)
		for _, a := range assets {
			if a.LatestPrice <= 0 || time.Since(a.PriceTimestamp) < every {
				continue
			}
			att, tx, err := app.Prices.Submit(ctx, actor, collateral.PriceRequest{AssetID: a.AssetID, Price: a.LatestPrice})
			if err != nil {
				slog.Warn("price heartbeat", "asset", a.AssetID, "err", err)
				continue
			}
			slog.Info("price heartbeat", "asset", att.AssetID, "price", att.Price, "tx", tx.TxID, "block", tx.BlockNumber)
		}
	}
	beat()
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			beat()
		}
	}
}
