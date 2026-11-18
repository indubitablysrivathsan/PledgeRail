package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pledgerail/backend/internal/shared"
)

type Config struct {
	Port             string
	StoreMode        string // memory | postgres
	DatabaseURL      string
	KeyDBURL         string
	JWTSecret        string
	JWTTTL           time.Duration
	RiskEngineURL    string
	RiskEngineSecret string
	LedgerMode       string // mock | fabric
	CORSOrigins      []string
	SeedOnStart      bool
	AutoRevalue      bool
	DemoPriceKey     string // prototype HMAC key used to sign demo prices
	MaxPriceAge      time.Duration
	PlatformOrgID    string
	RiskParams       shared.RiskParams
	// Regulatory LTV cap (bps, market-value basis) and max haircut per asset class.
	RegCapBps     map[shared.AssetClass]int
	MaxHaircutBps map[shared.AssetClass]int

	// Fabric Gateway placeholders (names are generic Fabric Gateway concepts; verify against DRUNIX).
	FabricPeerEndpoint string
	FabricMSPID        string
	FabricChannel      string
	FabricCertPath     string
	FabricKeyPath      string
	FabricTLSCertPath  string
	FabricChaincode    string
}

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func geti(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func Load() (Config, error) {
	rp := shared.DefaultRiskParams()
	rp.WatchBps = geti("MARGIN_WATCH_BPS", rp.WatchBps)
	rp.MarginCallBps = geti("MARGIN_CALL_BPS", rp.MarginCallBps)
	rp.LiquidationBps = geti("MARGIN_LIQUIDATION_BPS", rp.LiquidationBps)
	rp.SafeBps = geti("MARGIN_SAFE_BPS", rp.SafeBps)
	rp.CureWindow = time.Duration(geti("CURE_WINDOW_HOURS", 48)) * time.Hour
	c := Config{
		Port: get("BACKEND_PORT", "8080"), StoreMode: get("STORE_MODE", "memory"), DatabaseURL: get("DATABASE_URL", ""),
		KeyDBURL: get("KEYDB_URL", ""), JWTSecret: get("JWT_SECRET", ""), JWTTTL: 8 * time.Hour,
		RiskEngineURL: get("RISK_ENGINE_URL", ""), RiskEngineSecret: get("RISK_ENGINE_SECRET", ""),
		LedgerMode: get("LEDGER_ADAPTER_MODE", "mock"), CORSOrigins: strings.Split(get("CORS_ORIGINS", "http://localhost:5173"), ","),
		SeedOnStart: get("SEED_ON_START", "false") == "true", AutoRevalue: get("AUTO_REVALUE_ON_PRICE", "true") == "true",
		DemoPriceKey: get("DEMO_PRICE_SIGNING_KEY", ""), MaxPriceAge: time.Duration(geti("MAX_PRICE_AGE_HOURS", 24)) * time.Hour,
		PlatformOrgID: get("PLATFORM_ORG_ID", "00000000-0000-4000-8000-000000000001"), RiskParams: rp,
		RegCapBps: map[shared.AssetClass]int{shared.ClassMutualFund: 5000, shared.ClassEquity: 5000, shared.ClassBond: 7000,
			shared.ClassFixedDeposit: 9000, shared.ClassGold: 7500},
		MaxHaircutBps: map[shared.AssetClass]int{shared.ClassMutualFund: 4000, shared.ClassEquity: 5000, shared.ClassBond: 3000,
			shared.ClassFixedDeposit: 1000, shared.ClassGold: 3500},
		FabricPeerEndpoint: get("FABRIC_PEER_ENDPOINT", ""), FabricMSPID: get("FABRIC_MSP_ID", ""), FabricChannel: get("FABRIC_CHANNEL", ""),
		FabricCertPath: get("FABRIC_CERT_PATH", ""), FabricKeyPath: get("FABRIC_KEY_PATH", ""), FabricTLSCertPath: get("FABRIC_TLS_CERT_PATH", ""),
		FabricChaincode: get("FABRIC_CHAINCODE", "pledgerail"),
	}
	for cls := range c.RegCapBps {
		if v := geti("REG_CAP_BPS_"+string(cls), 0); v > 0 {
			c.RegCapBps[cls] = v
		}
	}
	if len(c.JWTSecret) < 16 {
		return c, fmt.Errorf("JWT_SECRET must be set (>=16 chars); see .env.example")
	}
	if c.StoreMode == "postgres" && c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL required when STORE_MODE=postgres")
	}
	return c, nil
}
