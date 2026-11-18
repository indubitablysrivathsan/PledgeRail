package tests

import (
	"context"
	"testing"

	"github.com/pledgerail/backend/internal/config"
	"github.com/pledgerail/backend/internal/server"
	"github.com/pledgerail/backend/internal/shared"
)

func testApp(t *testing.T) (*server.App, context.Context) {
	t.Helper()
	cfg := config.Config{StoreMode: "memory", LedgerMode: "mock", JWTSecret: "test-secret-0123456789", JWTTTL: 3600e9, DemoPriceKey: "k-demo",
		MaxPriceAge: 24 * 3600e9, PlatformOrgID: "00000000-0000-4000-8000-000000000001", RiskParams: shared.DefaultRiskParams(), AutoRevalue: true,
		RegCapBps:     map[shared.AssetClass]int{shared.ClassMutualFund: 5000, shared.ClassEquity: 5000, shared.ClassBond: 7000, shared.ClassFixedDeposit: 9000, shared.ClassGold: 7500},
		MaxHaircutBps: map[shared.AssetClass]int{shared.ClassMutualFund: 4000, shared.ClassEquity: 5000, shared.ClassBond: 3000, shared.ClassFixedDeposit: 1000, shared.ClassGold: 3500}}
	ctx := context.Background()
	app, mock, _, err := server.Build(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	if err := server.Seed(ctx, app, mock, func(f string, a ...any) { out = append(out, f) }); err != nil {
		t.Fatal(err)
	}
	return app, ctx
}

func TestSeedRuns(t *testing.T) { testApp(t) }
