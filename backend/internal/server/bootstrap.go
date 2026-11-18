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

const ledgerSnapshotID = "00000000-0000-4000-8000-0000000000ff"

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
	switch cfg.LedgerMode {
	case "mock":
		mock = ledger.NewMock()
		mock.RP, mock.MaxPriceAge = cfg.RiskParams, cfg.MaxPriceAge
		if snap, ok, _ := store.LedgerState.Get(ctx, ledgerSnapshotID); ok {
			if err := mock.Restore(snap.Data); err != nil {
				return nil, nil, nil, err
			}
		}
		mock.Persist = func(b []byte) {
			_ = store.LedgerState.Put(context.Background(), repository.LedgerSnapshot{ID: ledgerSnapshotID, Data: b})
		}
		led = mock
	case "fabric":
		f, err := ledger.NewFabric(cfg.FabricPeerEndpoint)
		if err != nil {
			return nil, nil, nil, err
		}
		led = f
	default:
		return nil, nil, nil, fmt.Errorf("unknown LEDGER_ADAPTER_MODE %q", cfg.LedgerMode)
	}
	slog.Info("ledger adapter", "mode", cfg.LedgerMode)
	d := deps.Deps{Store: store, Ledger: led, Cache: cache, Cfg: cfg, Now: time.Now,
		Auth: auth.NewService(store, cfg.JWTSecret, cfg.JWTTTL, cfg.PlatformOrgID), Notify: notifications.New(store)}
	return NewApp(d), mock, pg, nil
}
