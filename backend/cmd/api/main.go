package main

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	"github.com/pledgerail/backend/internal/config"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/server"
	"github.com/pledgerail/backend/migrations"
)

// usage: api [serve|migrate|seed]
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app, mock, pg, err := server.Build(ctx, cfg)
	if err != nil {
		slog.Error("startup", "err", err)
		os.Exit(1)
	}
	if dl, ok := app.Deps.Ledger.(*ledger.DrunixLedger); ok && cmd != "migrate" {
		// Registers the founding organisations (first run) and the price publisher's key.
		if err := dl.Bootstrap(ctx); err != nil {
			slog.Error("drunix bootstrap", "err", err)
			if cmd == "seed" {
				os.Exit(1)
			}
		}
	}
	switch cmd {
	case "migrate":
		if pg == nil {
			slog.Error("migrate requires STORE_MODE=postgres")
			os.Exit(1)
		}
		if err := migrate(ctx, pg.DB()); err != nil {
			slog.Error("migrate", "err", err)
			os.Exit(1)
		}
	case "seed":
		if err := server.Seed(ctx, app, mock, func(f string, a ...any) { fmt.Printf(f+"\n", a...) }); err != nil {
			slog.Error("seed", "err", err)
			os.Exit(1)
		}
	default:
		if cfg.SeedOnStart {
			_ = server.Seed(ctx, app, mock, func(f string, a ...any) { slog.Info(fmt.Sprintf(f, a...)) })
		}
		if cfg.PriceHeartbeat > 0 {
			go server.PriceHeartbeat(ctx, app, cfg.PriceHeartbeat)
		}
		srv := &http.Server{Addr: ":" + cfg.Port, Handler: server.New(app), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			slog.Info("listening", "addr", srv.Addr)
			if err := srv.ListenAndServe(); err != http.ErrServerClosed {
				slog.Error("server", "err", err)
				os.Exit(1)
			}
		}()
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ DEFAULT now())`); err != nil {
		return err
	}
	files, _ := fs.Glob(migrations.FS, "*.sql")
	sort.Strings(files)
	for _, f := range files {
		var n int
		_ = db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE name=$1`, f).Scan(&n)
		if n > 0 {
			continue
		}
		b, _ := migrations.FS.ReadFile(f)
		if _, err := db.ExecContext(ctx, string(b)); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES($1)`, f); err != nil {
			return err
		}
		slog.Info("applied migration", "name", f)
	}
	return nil
}
