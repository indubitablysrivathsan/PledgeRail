package server

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/pledgerail/backend/internal/auth"
	"github.com/pledgerail/backend/internal/config"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/notifications"
	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared/deps"
)

const (
	ledgerSnapshotID = "00000000-0000-4000-8000-0000000000ff"
	drunixSnapshotID = "00000000-0000-4000-8000-0000000000fe"
)

// Build constructs the application graph from configuration.
func Build(ctx context.Context, cfg config.Config) (*App, *ledger.MockLedgerAdapter, *repository.Postgres, error) {
	var backend repository.Backend
	var pg *repository.Postgres
	if cfg.StoreMode == "postgres" {
		p, err := repository.OpenPostgres(ctx, cfg.DatabaseURL)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("database: %w", err)
		}
		pg, backend = p, p
	} else {
		backend = repository.NewMemory()
	}
	store := repository.NewStore(backend)
	var cache repository.Cache = repository.NewMemCache()
	if cfg.KeyDBURL != "" {
		if kc, err := repository.NewKeyDBCache(cfg.KeyDBURL); err == nil {
			cache = kc
		}
	}
	var led ledger.Ledger
	var mock *ledger.MockLedgerAdapter
	// local returns a mock ledger whose state is snapshotted under snapshotID. In mock mode it
	// is the ledger; in drunix mode it is the read model kept in step with the chain.
	local := func(snapshotID string) (*ledger.MockLedgerAdapter, error) {
		m := ledger.NewMock()
		m.RP, m.MaxPriceAge = cfg.RiskParams, cfg.MaxPriceAge
		if snap, ok, _ := store.LedgerState.Get(ctx, snapshotID); ok {
			if err := m.Restore(snap.Data); err != nil {
				return nil, err
			}
		}
		m.Persist = func(b []byte) {
			_ = store.LedgerState.Put(context.Background(), repository.LedgerSnapshot{ID: snapshotID, Data: b})
		}
		return m, nil
	}
	switch cfg.LedgerMode {
	case "mock":
		m, err := local(ledgerSnapshotID)
		if err != nil {
			return nil, nil, nil, err
		}
		mock, led = m, m
	case "drunix", "fabric":
		// A separate snapshot: a database seeded against the mock ledger must not be read as
		// if its state were on the chain (re-seed when switching modes).
		m, err := local(drunixSnapshotID)
		if err != nil {
			return nil, nil, nil, err
		}
		dl, err := ledger.NewDrunix(ledger.DrunixConfig{TestNetworkDir: cfg.DrunixTestNetwork, Channel: cfg.DrunixChannel,
			Chaincode: cfg.DrunixChaincode, Org1Peer: cfg.DrunixOrg1Peer, Org2Peer: cfg.DrunixOrg2Peer, Org1Committer: cfg.DrunixOrg1CP, Org2Committer: cfg.DrunixOrg2CP,
			PublisherSeed: cfg.DrunixPriceSeed}, m)
		if err != nil {
			return nil, nil, nil, err
		}
		mock, led = m, dl
	default:
		return nil, nil, nil, fmt.Errorf("unknown LEDGER_ADAPTER_MODE %q", cfg.LedgerMode)
	}
	slog.Info("ledger adapter", "mode", cfg.LedgerMode)
	d := deps.Deps{Store: store, Ledger: led, Cache: cache, Cfg: cfg, Now: time.Now,
		Auth: auth.NewService(store, cfg.JWTSecret, cfg.JWTTTL, cfg.PlatformOrgID), Notify: notifications.New(store)}
	return NewApp(d), mock, pg, nil
}
