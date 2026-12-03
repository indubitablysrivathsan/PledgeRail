package server

import (
	"context"
	"fmt"
	"github.com/pledgerail/backend/internal/creditline"
	"sync"
	"time"

	"github.com/pledgerail/backend/internal/auth"
	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/margin"
	"github.com/pledgerail/backend/internal/payments"
	"github.com/pledgerail/backend/internal/shared"
)

const DemoPassword = "Demo#Pass123"

func sid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// Seed loads deterministic demo data and runs the demo scenarios. It is idempotent:
// it does nothing if users already exist. Works with LEDGER_ADAPTER_MODE=mock and drunix (where
// every ledger write below is a committed DRUNIX transaction).
func Seed(ctx context.Context, app *App, mock *ledger.MockLedgerAdapter, out func(string, ...any)) error {
	d := app.Deps
	if mock == nil {
		return fmt.Errorf("seeding requires the mock ledger adapter")
	}
	if us, _ := d.Store.Users.List(ctx, nil); len(us) > 0 {
		out("seed: data already present, skipping")
		return nil
	}
	now := time.Now().UTC()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	// organisations
	orgs := []shared.Organisation{
		{ID: d.Cfg.PlatformOrgID, Name: "PledgeRail Platform", OrganisationType: shared.OrgNetworkOperator},
		{ID: sid(10), Name: "Custodian A", OrganisationType: shared.OrgCustodian},
		{ID: sid(11), Name: "Lender A", OrganisationType: shared.OrgLender},
		{ID: sid(12), Name: "Lender B", OrganisationType: shared.OrgLender},
		{ID: sid(13), Name: "Price Publisher", OrganisationType: shared.OrgPricePublisher},
		{ID: sid(14), Name: "UPI Issuer", OrganisationType: shared.OrgUPIIssuer},
	}
	for _, o := range orgs {
		o.Status, o.LedgerIdentity = "ACTIVE", "x509::CN="+o.ID
		must(d.Store.Orgs.Put(ctx, o))
	}
	pubKey := d.Cfg.DemoPriceKey
	if pubKey == "" {
		pubKey = "demo-publisher-key-change-me"
		d.Cfg.DemoPriceKey = pubKey
		app.Prices.Cfg.DemoPriceKey = pubKey
	}
	mock.RegisterPublisher(sid(13), pubKey)

	// users
	hash, err := auth.HashPassword(DemoPassword)
	must(err)
	users := []struct {
		n    int
		name string
		mail string
		role shared.Role
		org  string
	}{
		{1, "Asha Rao", "borrower1@demo.pledgerail", shared.RoleBorrower, ""},
		{2, "Ravi Iyer", "borrower2@demo.pledgerail", shared.RoleBorrower, ""},
		{3, "Meera Nair", "borrower3@demo.pledgerail", shared.RoleBorrower, ""},
		{4, "Kiran Shah", "borrower4@demo.pledgerail", shared.RoleBorrower, ""},
		{5, "Neha Verma", "borrower5@demo.pledgerail", shared.RoleBorrower, ""},
		{6, "Vikram Desai", "borrower6@demo.pledgerail", shared.RoleBorrower, ""},
		{20, "Lender A Officer", "lender@demo.pledgerail", shared.RoleLender, sid(11)},
		{21, "Lender B Officer", "lender-b@demo.pledgerail", shared.RoleLender, sid(12)},
		{22, "Custodian A Officer", "custodian@demo.pledgerail", shared.RoleCustodian, sid(10)},
		{23, "Price Publisher Desk", "publisher@demo.pledgerail", shared.RolePricePublisher, sid(13)},
		{24, "UPI Issuer Ops", "upi@demo.pledgerail", shared.RoleUPIIssuer, sid(14)},
		{25, "Platform Admin", "admin@demo.pledgerail", shared.RoleAdmin, d.Cfg.PlatformOrgID},
	}
	act := map[string]shared.Actor{}
	for _, u := range users {
		must(d.Store.Users.Put(ctx, shared.User{ID: sid(u.n + 1000), Name: u.name, Email: u.mail, Role: u.role, OrganisationID: u.org, PasswordHash: hash, CreatedAt: now}))
		act[u.mail] = shared.Actor{UserID: sid(u.n + 1000), Role: u.role, OrgID: u.org, Email: u.mail, RequestID: "seed"}
	}
	bor := func(n int) shared.Actor { return act[fmt.Sprintf("borrower%d@demo.pledgerail", n)] }
	lender, lenderB, cust, pub := act["lender@demo.pledgerail"], act["lender-b@demo.pledgerail"], act["custodian@demo.pledgerail"], act["publisher@demo.pledgerail"]
	_ = lenderB

	// assets: price in 1/10_000 INR
	type A struct {
		n     int
		id    string
		name  string
		class shared.AssetClass
		price int64
		hc    int
	}
	assets := []A{
		{100, "MF-DEMO-EQ", "Demo Equity Fund – Growth", shared.ClassMutualFund, 100 * shared.PriceScale, 2000},
		{101, "EQ-ACME", "Acme Industries Ltd", shared.ClassEquity, 500 * shared.PriceScale, 2500},
		{102, "BD-GSEC-34", "G-Sec 2034 (demo)", shared.ClassBond, 1000 * shared.PriceScale, 1000},
		{103, "FD-BANKA-01", "Bank A Fixed Deposit receipt (₹1/unit)", shared.ClassFixedDeposit, 1 * shared.PriceScale, 500},
		{104, "GOLD-1G", "Gold (per gram)", shared.ClassGold, 7500 * shared.PriceScale, 1500},
	}
	aid := map[string]string{}
	base := now.Add(-2 * time.Hour)
	for i, a := range assets {
		aid[a.id] = sid(a.n)
		must(d.Store.Assets.Put(ctx, shared.Asset{ID: sid(a.n), AssetID: a.id, AssetName: a.name, AssetClass: a.class, Currency: "INR", HaircutBps: a.hc}))
		_, err := d.Ledger.SetAssetParams(ctx, d.Auth.Platform(), ledger.AssetParams{AssetID: a.id, HaircutBps: a.hc, RegCapBps: d.Cfg.RegCapBps[a.class]})
		must(err)
		_, _, err = app.Prices.Submit(ctx, pub, collateral.PriceRequest{AssetID: a.id, Price: a.price, Timestamp: ptr(base.Add(time.Duration(i) * time.Second))})
		must(err)
	}

	// holdings (custodian attests, DB projection mirrors)
	posN := 200
	pos := map[string]string{}
	holding := func(b int, asset string, units int64) string {
		posN++
		id := sid(posN)
		bid := bor(b).UserID
		_, err := d.Ledger.AttestHolding(ctx, ledger.Caller{OrgID: sid(10), OrgType: shared.OrgCustodian}, ledger.Holding{PositionID: id, BorrowerID: bid, AssetID: asset, CustodianOrgID: sid(10), TotalUnits: units})
		must(err)
		must(d.Store.Positions.Put(ctx, shared.CollateralPosition{ID: id, BorrowerID: bid, AssetID: aid[asset], CustodianID: sid(10), TotalUnits: units, LedgerReference: "attested", CreatedAt: now, UpdatedAt: now}))
		pos[fmt.Sprintf("%d:%s", b, asset)] = id
		return id
	}
	U := shared.UnitScale
	holding(1, "MF-DEMO-EQ", 4000*U)
	holding(2, "GOLD-1G", 40*U)
	holding(2, "BD-GSEC-34", 100*U)
	holding(2, "FD-BANKA-01", 300000*U)
	holding(3, "EQ-ACME", 1000*U)
	holding(4, "GOLD-1G", 200*U)
	holding(5, "MF-DEMO-EQ", 1000*U)
	holding(5, "EQ-ACME", 100*U)

	pledgeAndLine := func(b int, assets []string, limit int64) shared.CreditLine {
		var ids []string
		for _, a := range assets {
			pid := pos[fmt.Sprintf("%d:%s", b, a)]
			p, _, _ := d.Store.Positions.Get(ctx, pid)
			pl, _, err := app.Collat.CreatePledge(ctx, bor(b), collateral.PledgeRequest{PositionID: pid, Units: p.TotalUnits, LenderID: sid(11), Priority: 1, Consent: true})
			must(err)
			_, _, err = app.Collat.CustodianApprove(ctx, cust, pl.ID)
			must(err)
			ids = append(ids, pl.ID)
		}
		l, err := app.Lines.Create(ctx, lender, creditlineReq(bor(b).UserID, ids, limit))
		must(err)
		l, err = app.Lines.Activate(ctx, lender, l.ID)
		must(err)
		return l
	}
	pay := func(b int, line shared.CreditLine, amt int64, key string) payments.PayResult {
		r, err := app.Payments.Pay(ctx, bor(b), payments.PayRequest{CreditLineID: line.ID, Recipient: "merchant@upi", Amount: amt, Note: "seed", IdempotencyKey: key})
		must(err)
		return r
	}
	seq := base.Add(10 * time.Second)
	publish := func(asset string, price int64) {
		seq = seq.Add(time.Second)
		att, _, err := app.Prices.Submit(ctx, pub, collateral.PriceRequest{AssetID: asset, Price: price, Timestamp: ptr(seq)})
		must(err)
		app.Margin.OnPriceAccepted(ctx, att)
	}
	rupee := func(r int64) int64 { return r * 100 }

	// 1) default scenario: ₹4,00,000 MF, ₹2,00,000 line, draw ₹1,80,000 (price fall is left for the live demo)
	l1 := pledgeAndLine(1, []string{"MF-DEMO-EQ"}, rupee(200000))
	pay(1, l1, rupee(180000), "seed-asha-draw-0001")
	// duplicate payment scenario: same key replayed
	p1 := pay(1, l1, rupee(1000), "seed-asha-dup-0001")
	p2 := pay(1, l1, rupee(1000), "seed-asha-dup-0001")
	out("scenario duplicate-payment: first replayed=%v second replayed=%v same payment=%v", p1.Replayed, p2.Replayed, p1.Payment.ID == p2.Payment.ID)
	// stale price scenario
	_, _, err = app.Prices.Submit(ctx, pub, collateral.PriceRequest{AssetID: "MF-DEMO-EQ", Price: 99 * shared.PriceScale, Timestamp: ptr(base.Add(-time.Hour))})
	out("scenario stale-price: rejected=%v (%v)", err != nil, err)

	// 2) healthy line
	l2 := pledgeAndLine(2, []string{"GOLD-1G", "BD-GSEC-34"}, rupee(500000))
	pay(2, l2, rupee(100000), "seed-ravi-draw-0001")

	// 3) margin call then successful cure
	l3 := pledgeAndLine(3, []string{"EQ-ACME"}, rupee(300000))
	pay(3, l3, rupee(240000), "seed-meera-draw-0001")
	publish("EQ-ACME", 450*shared.PriceScale)
	cur, _ := app.Lines.Get(ctx, shared.Actor{Role: shared.RoleAdmin}, l3.ID)
	out("scenario margin-call: state=%s ltv_bps=%d", cur.MarginState, cur.CurrentLTV)
	res, err := app.Margin.Cure(ctx, bor(3), l3.ID, margin.CureRequest{Method: "REPAY", Amount: rupee(60000)})
	must(err)
	out("scenario cure: cured=%v state=%s", res.Cured, res.CreditLine.MarginState)

	// 4) uncured margin call -> liquidation proposal
	l4 := pledgeAndLine(4, []string{"GOLD-1G"}, rupee(1000000))
	pay(4, l4, rupee(600000), "seed-kiran-draw-0001")
	publish("GOLD-1G", 5625*shared.PriceScale)
	publish("GOLD-1G", 5000*shared.PriceScale)
	liqs, _ := app.Liq.List(ctx, shared.Actor{Role: shared.RoleAdmin})
	out("scenario liquidation: proposals=%d (approve as lender+custodian, execute, confirm)", len(liqs))

	// 5) concurrent pledge rejection on Ravi's FD position
	fd := pos["2:FD-BANKA-01"]
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, rej := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := app.Collat.CreatePledge(ctx, bor(2), collateral.PledgeRequest{PositionID: fd, Units: 180000 * U, LenderID: sid(11), Consent: true})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else {
				rej++
			}
		}()
	}
	wg.Wait()
	out("scenario concurrent-pledge: accepted=%d rejected=%d (60%% of the FD each)", ok, rej)

	// 6) whole portfolio: fund, shares, G-Sec, FD and gold pledged to one line. Added last so the
	// price moves in scenarios 3 and 4 (EQ-ACME ₹450, gold ₹5,000) are already in place.
	holding(6, "MF-DEMO-EQ", 1500*U)
	holding(6, "EQ-ACME", 200*U)
	holding(6, "BD-GSEC-34", 100*U)
	holding(6, "FD-BANKA-01", 100000*U)
	holding(6, "GOLD-1G", 20*U)
	l6 := pledgeAndLine(6, []string{"MF-DEMO-EQ", "EQ-ACME", "BD-GSEC-34", "FD-BANKA-01", "GOLD-1G"}, rupee(250000))
	pay(6, l6, rupee(75000), "seed-vikram-draw-0001")
	l6, _ = app.Lines.Get(ctx, shared.Actor{Role: shared.RoleAdmin}, l6.ID)
	out("scenario multi-asset: collateral=%d paise drawing_power=%d drawn=%d state=%s ltv_bps=%d", l6.TotalMarketValue, l6.DrawingPower, l6.DrawnAmount, l6.MarginState, l6.CurrentLTV)
	out("seed complete. password for all demo users: %s", DemoPassword)
	return nil
}

func ptr[T any](v T) *T { return &v }

func creditlineReq(borrower string, pledges []string, limit int64) creditline.CreateRequest {
	return creditline.CreateRequest{BorrowerID: borrower, PledgeIDs: pledges, SanctionedLimit: limit}
}
