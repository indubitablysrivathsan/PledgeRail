package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/margin"
	"github.com/pledgerail/backend/internal/server"
	"github.com/pledgerail/backend/internal/shared"
)

type client struct {
	t *testing.T
	h http.Handler
}

func (c client) do(method, path, token string, body any, hdr ...string) (int, map[string]any) {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (c client) login(email string) string {
	code, out := c.do("POST", "/api/v1/auth/login", "", map[string]string{"email": email, "password": server.DemoPassword})
	if code != 200 {
		c.t.Fatalf("login %s: %d %v", email, code, out)
	}
	return out["data"].(map[string]any)["token"].(string)
}

func actor(t *testing.T, app *server.App, email string) shared.Actor {
	u, ok, _ := app.Deps.Store.Users.Find(testCtx, func(u shared.User) bool { return u.Email == email })
	if !ok {
		t.Fatalf("no user %s", email)
	}
	return shared.Actor{UserID: u.ID, Role: u.Role, OrgID: u.OrganisationID, Email: u.Email, RequestID: "test"}
}

func lineFor(t *testing.T, app *server.App, email string) shared.CreditLine {
	a := actor(t, app, email)
	ls, _ := app.Deps.Store.Lines.List(testCtx, func(l shared.CreditLine) bool { return l.BorrowerID == a.UserID && l.Status == shared.LineActive })
	if len(ls) == 0 {
		t.Fatalf("no line for %s", email)
	}
	return ls[0]
}

func TestAuthAndRBAC(t *testing.T) {
	app, _ := testApp(t)
	c := client{t, server.New(app)}
	if code, _ := c.do("POST", "/api/v1/auth/login", "", map[string]string{"email": "borrower1@demo.pledgerail", "password": "wrong"}); code != 401 {
		t.Fatalf("bad password: %d", code)
	}
	if code, _ := c.do("GET", "/api/v1/borrower/dashboard", "", nil); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	bt, lt, pt := c.login("borrower1@demo.pledgerail"), c.login("lender@demo.pledgerail"), c.login("publisher@demo.pledgerail")
	if code, dashboard := c.do("GET", "/api/v1/borrower/dashboard", bt, nil); code != 200 {
		t.Fatalf("borrower dashboard: %d", code)
	} else if got := dashboard["data"].(map[string]any)["margin_call_ltv_bps"]; got != float64(5200) {
		t.Fatalf("borrower dashboard margin-call threshold = %v, want 5200", got)
	}
	if code, _ := c.do("GET", "/api/v1/borrower/dashboard", lt, nil); code != 403 {
		t.Fatalf("lender on borrower route should be 403, got %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/prices", bt, map[string]any{"asset_id": "MF-DEMO-EQ", "price": 1}); code != 403 {
		t.Fatalf("borrower must not publish prices: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/prices", pt, map[string]any{"asset_id": "MF-DEMO-EQ", "price": 990000}); code != 201 {
		t.Fatalf("publisher price: %d", code)
	}
	// password is stored hashed
	u, _, _ := app.Deps.Store.Users.Find(testCtx, func(u shared.User) bool { return u.Email == "borrower1@demo.pledgerail" })
	if !strings.HasPrefix(u.PasswordHash, "pbkdf2-sha256$") || strings.Contains(u.PasswordHash, server.DemoPassword) {
		t.Fatal("password not hashed")
	}
	// borrower cannot see another borrower's credit line
	other := lineFor(t, app, "borrower2@demo.pledgerail")
	if code, _ := c.do("GET", "/api/v1/credit-lines/"+other.ID, bt, nil); code != 404 {
		t.Fatalf("cross-borrower access: %d", code)
	}
	// responses carry a request id
	_, out := c.do("GET", "/api/v1/auth/me", bt, nil)
	if out["request_id"] == "" || out["request_id"] == nil {
		t.Fatal("missing request_id")
	}
}

// The web client repeats the record ID in the body ({id, amount}); routes decode bodies with
// unknown fields disallowed, so they must accept a matching id and refuse a different one.
func TestBodyIDMustMatchPath(t *testing.T) {
	app, _ := testApp(t)
	c := client{t, server.New(app)}
	bt, ct := c.login("borrower1@demo.pledgerail"), c.login("custodian@demo.pledgerail")
	l := lineFor(t, app, "borrower1@demo.pledgerail")
	if code, out := c.do("POST", "/api/v1/credit-lines/"+l.ID+"/repay", bt, map[string]any{"id": l.ID, "amount": 10000}); code != 200 {
		t.Fatalf("repay with matching id in body: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/api/v1/credit-lines/"+l.ID+"/repay", bt, map[string]any{"amount": 10000}); code != 200 {
		t.Fatalf("repay without id in body: %d", code)
	}
	cases := []struct{ path, token string }{
		{"/api/v1/credit-lines/" + l.ID + "/repay", bt},
		{"/api/v1/margin/" + l.ID + "/cure", bt},
		{"/api/v1/margin/" + l.ID + "/add-collateral", bt},
		{"/api/v1/liquidations/some-liquidation/custodian-confirm", ct},
	}
	for _, tc := range cases {
		if code, out := c.do("POST", tc.path, tc.token, map[string]any{"id": "a-different-id"}); code != 400 {
			t.Fatalf("%s with a different id in body: want 400, got %d %v", tc.path, code, out)
		}
	}
	code, out := c.do("POST", "/api/v1/margin/"+l.ID+"/cure", bt, map[string]any{"id": l.ID, "method": "REPAY", "amount": 10000})
	errBody, _ := out["error"].(map[string]any)
	if msg, _ := errBody["message"].(string); code == 400 && strings.Contains(msg, "unknown field") {
		t.Fatalf("cure with matching id in body was refused as an unknown field: %v", out)
	}
}

func TestSupervisorViewsAreAdminOnly(t *testing.T) {
	app, _ := testApp(t)
	c := client{t, server.New(app)}
	adminToken := c.login("admin@demo.pledgerail")
	lenderToken := c.login("lender@demo.pledgerail")
	kinds := []string{"credit-lines", "margin-events", "liquidations", "portability-requests", "payments", "ledger-transactions"}
	for _, kind := range kinds {
		path := "/api/v1/admin/supervisor/" + kind + "?page=1&page_size=10"
		if code, _ := c.do("GET", path, "", nil); code != 401 {
			t.Fatalf("unauthenticated supervisor %s: status %d", kind, code)
		}
		if code, _ := c.do("GET", path, lenderToken, nil); code != 403 {
			t.Fatalf("lender supervisor %s: status %d", kind, code)
		}
		if code, out := c.do("GET", path, adminToken, nil); code != 200 || out["meta"] == nil {
			t.Fatalf("admin supervisor %s: status %d response %v", kind, code, out)
		}
	}
}

func TestDefaultScenarioDrawingPower(t *testing.T) {
	app, _ := testApp(t)
	l := lineFor(t, app, "borrower1@demo.pledgerail")
	if l.DrawnAmount != 18_000_000+100_000 || l.SanctionedLimit != 20_000_000 { // 1.8L + the 1,000 duplicate-test payment
		t.Fatalf("unexpected seeded line: drawn=%d", l.DrawnAmount)
	}
	pub := actor(t, app, "publisher@demo.pledgerail")
	att, _, err := app.Prices.Submit(testCtx, pub, collateral.PriceRequest{AssetID: "MF-DEMO-EQ", Price: 91 * shared.PriceScale})
	if err != nil {
		t.Fatal(err)
	}
	app.Margin.OnPriceAccepted(testCtx, att)
	l, _, _ = app.Deps.Store.Lines.Get(testCtx, l.ID)
	if l.TotalMarketValue != 36_400_000 {
		t.Fatalf("market value after 9%% fall = %d", l.TotalMarketValue)
	}
	if l.DrawingPower != 18_200_000 || l.AvailableCredit != 18_200_000-l.DrawnAmount {
		t.Fatalf("drawing power %d available %d", l.DrawingPower, l.AvailableCredit)
	}
	if l.MarginState != shared.MarginWatch {
		t.Fatalf("expected WATCH, got %s", l.MarginState)
	}
	bor := actor(t, app, "borrower1@demo.pledgerail")
	r, err := app.Payments.Pay(testCtx, bor, payReq(l.ID, 3_000_000, "t-over-limit-1"))
	if err != nil || r.Payment.Status != shared.PayRejected {
		t.Fatalf("over-limit payment must be rejected: %+v %v", r.Payment.Status, err)
	}
	r, err = app.Payments.Pay(testCtx, bor, payReq(l.ID, 50_000, "t-under-limit-1"))
	if err != nil || r.Payment.Status != shared.PaySettled {
		t.Fatalf("payment within drawing power should settle: %v %v", r.Payment.Status, err)
	}
}

func TestDuplicatePaymentAndIdempotencyMismatch(t *testing.T) {
	app, _ := testApp(t)
	l := lineFor(t, app, "borrower2@demo.pledgerail")
	bor := actor(t, app, "borrower2@demo.pledgerail")
	a, _ := app.Payments.Pay(testCtx, bor, payReq(l.ID, 10_000, "t-dup-key-01"))
	b, _ := app.Payments.Pay(testCtx, bor, payReq(l.ID, 10_000, "t-dup-key-01"))
	if !b.Replayed || a.Payment.ID != b.Payment.ID {
		t.Fatal("replay must return original payment")
	}
	after, _, _ := app.Deps.Store.Lines.Get(testCtx, l.ID)
	if after.DrawnAmount != l.DrawnAmount+10_000 {
		t.Fatalf("duplicate created second drawdown: %d vs %d", after.DrawnAmount, l.DrawnAmount)
	}
	if _, err := app.Payments.Pay(testCtx, bor, payReq(l.ID, 20_000, "t-dup-key-01")); err == nil {
		t.Fatal("same key with different amount must be rejected")
	}
}

func TestConcurrentPledgeNoDoubleEncumbrance(t *testing.T) {
	app, _ := testApp(t)
	bor := actor(t, app, "borrower5@demo.pledgerail")
	ps, _ := app.Collat.Positions(testCtx, bor.UserID)
	pos := ps[0]
	lender, _, _ := app.Deps.Store.Orgs.Find(testCtx, func(o shared.Organisation) bool { return o.Name == "Lender A" })
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := app.Collat.CreatePledge(testCtx, bor, collateral.PledgeRequest{PositionID: pos.ID, Units: pos.TotalUnits * 6 / 10, LenderID: lender.ID, Consent: true}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("exactly one 60%% pledge may succeed, got %d", ok)
	}
	hp, _ := app.Collat.Hydrate(testCtx, pos)
	if hp.PledgedUnits > hp.TotalUnits {
		t.Fatal("over-pledged")
	}
}

func TestPledgeRequiresConsentAndOwnership(t *testing.T) {
	app, _ := testApp(t)
	b5 := actor(t, app, "borrower5@demo.pledgerail")
	b1 := actor(t, app, "borrower1@demo.pledgerail")
	ps, _ := app.Collat.Positions(testCtx, b5.UserID)
	lender, _, _ := app.Deps.Store.Orgs.Find(testCtx, func(o shared.Organisation) bool { return o.Name == "Lender A" })
	if _, _, err := app.Collat.CreatePledge(testCtx, b5, collateral.PledgeRequest{PositionID: ps[0].ID, Units: 1, LenderID: lender.ID}); err == nil {
		t.Fatal("pledge without consent accepted")
	}
	if _, _, err := app.Collat.CreatePledge(testCtx, b1, collateral.PledgeRequest{PositionID: ps[0].ID, Units: 1, LenderID: lender.ID, Consent: true}); err == nil {
		t.Fatal("pledging another borrower's holding accepted")
	}
}

func TestMarginCallCureAndBlockedSpending(t *testing.T) {
	app, _ := testApp(t)
	l := lineFor(t, app, "borrower3@demo.pledgerail") // seeded: call then cured
	if l.MarginState != shared.MarginHealthy {
		t.Fatalf("seeded cured line should be HEALTHY, got %s", l.MarginState)
	}
	evs, _ := app.Deps.Store.MarginEvents.List(testCtx, func(e shared.MarginEvent) bool { return e.CreditLineID == l.ID })
	var sawCall, sawCured bool
	for _, e := range evs {
		sawCall = sawCall || e.MarginState == shared.MarginCall
		sawCured = sawCured || e.Status == "CURED"
	}
	if !sawCall || !sawCured {
		t.Fatalf("expected margin-call and cured events: %+v", evs)
	}
	// push it back into a margin call and verify spending is blocked, then cure via repayment
	pub := actor(t, app, "publisher@demo.pledgerail")
	att, _, _ := app.Prices.Submit(testCtx, pub, collateral.PriceRequest{AssetID: "EQ-ACME", Price: 330 * shared.PriceScale})
	app.Margin.OnPriceAccepted(testCtx, att)
	l, _, _ = app.Deps.Store.Lines.Get(testCtx, l.ID)
	if l.MarginState != shared.MarginCall || l.AvailableCredit != 0 {
		t.Fatalf("expected MARGIN_CALL with no available credit, got %s avail=%d", l.MarginState, l.AvailableCredit)
	}
	bor := actor(t, app, "borrower3@demo.pledgerail")
	if r, _ := app.Payments.Pay(testCtx, bor, payReq(l.ID, 1_000, "t-blocked-001")); r.Payment.Status != shared.PayRejected {
		t.Fatal("spending must be blocked during margin call")
	}
	need := shared.RequiredRepayment(l.DrawnAmount, l.TotalMarketValue, app.Deps.Cfg.RiskParams.SafeBps)
	res, err := app.Margin.Cure(testCtx, bor, l.ID, margin.CureRequest{Method: "REPAY", Amount: need})
	if err != nil || !res.Cured {
		t.Fatalf("repaying the required amount must cure: %v %+v", err, res.CreditLine.MarginState)
	}
}

func TestPartialLiquidationFlow(t *testing.T) {
	app, _ := testApp(t)
	l := lineFor(t, app, "borrower4@demo.pledgerail")
	if l.MarginState != shared.MarginLiquidation {
		t.Fatalf("seeded line should be in LIQUIDATION, got %s", l.MarginState)
	}
	lender, cust := actor(t, app, "lender@demo.pledgerail"), actor(t, app, "custodian@demo.pledgerail")
	liqs, _ := app.Liq.List(testCtx, lender)
	if len(liqs) != 1 {
		t.Fatalf("expected one proposal, got %d", len(liqs))
	}
	lq := liqs[0]
	if _, err := app.Liq.Execute(testCtx, lender, lq.ID); err == nil {
		t.Fatal("execute without both approvals must fail")
	}
	if _, err := app.Liq.Approve(testCtx, lender, lq.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Liq.Execute(testCtx, lender, lq.ID); err == nil {
		t.Fatal("execute with only lender approval must fail")
	}
	if _, err := app.Liq.Approve(testCtx, cust, lq.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Liq.CustodianConfirm(testCtx, cust, lq.ID, lq.EstimatedValue); err == nil {
		t.Fatal("confirm before instruction must fail")
	}
	if _, err := app.Liq.Execute(testCtx, lender, lq.ID); err != nil {
		t.Fatal(err)
	}
	done, err := app.Liq.CustodianConfirm(testCtx, cust, lq.ID, lq.EstimatedValue)
	if err != nil || done.ExecutionStatus != "SETTLED" {
		t.Fatalf("settle: %v %+v", err, done)
	}
	after, _, _ := app.Deps.Store.Lines.Get(testCtx, l.ID)
	if after.DrawnAmount != l.DrawnAmount-lq.EstimatedValue {
		t.Fatalf("proceeds not applied: %d", after.DrawnAmount)
	}
	if after.CurrentLTV > app.Deps.Cfg.RiskParams.SafeBps+10 || after.MarginState != shared.MarginHealthy {
		t.Fatalf("safe LTV not restored: ltv=%d state=%s", after.CurrentLTV, after.MarginState)
	}
	// a borrower may not approve liquidations
	if _, err := app.Liq.Approve(testCtx, actor(t, app, "borrower4@demo.pledgerail"), lq.ID); err == nil {
		t.Fatal("borrower approved liquidation")
	}
}

func TestPortabilityConstraints(t *testing.T) {
	app, _ := testApp(t)
	l := lineFor(t, app, "borrower2@demo.pledgerail")
	bor := actor(t, app, "borrower2@demo.pledgerail")
	lenderB, _, _ := app.Deps.Store.Orgs.Find(testCtx, func(o shared.Organisation) bool { return o.Name == "Lender B" })
	if _, err := app.Port.Create(testCtx, bor, portReq(l.ID, l.LenderID)); err == nil {
		t.Fatal("transfer to same lender accepted")
	}
	req, err := app.Port.Create(testCtx, bor, portReq(l.ID, lenderB.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Port.Complete(testCtx, bor, req.ID); err == nil {
		t.Fatal("complete without approvals must fail")
	}
	for _, e := range []string{"lender@demo.pledgerail", "lender-b@demo.pledgerail", "custodian@demo.pledgerail"} {
		if req, err = app.Port.Approve(testCtx, actor(t, app, e), req.ID); err != nil {
			t.Fatal(err)
		}
	}
	if req.Status != "APPROVED" {
		t.Fatalf("status %s", req.Status)
	}
	done, err := app.Port.Complete(testCtx, bor, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	nl, _, _ := app.Deps.Store.Lines.Get(testCtx, done.DestCreditLineID)
	old, _, _ := app.Deps.Store.Lines.Get(testCtx, l.ID)
	if nl.LenderID != lenderB.ID || nl.DrawnAmount != l.DrawnAmount || nl.Status != shared.LineActive || old.Status != shared.LineClosed {
		t.Fatalf("transfer inconsistent: new=%+v old=%s", nl, old.Status)
	}
	for _, pid := range nl.PledgeIDs {
		pr, _ := app.Deps.Ledger.GetPledge(testCtx, pid)
		if pr.LenderOrgID != lenderB.ID || pr.LineID != nl.ID {
			t.Fatal("collateral not re-pointed atomically")
		}
	}
}

func TestReleaseOnlyAfterRepayment(t *testing.T) {
	app, _ := testApp(t)
	bor := actor(t, app, "borrower2@demo.pledgerail")
	cust := actor(t, app, "custodian@demo.pledgerail")
	l := lineFor(t, app, "borrower2@demo.pledgerail")
	pid := l.PledgeIDs[0]
	if _, _, err := app.Collat.Release(testCtx, bor, pid); err == nil {
		t.Fatal("release request with outstanding loan accepted")
	}
	if _, _, err := app.Lines.Repay(testCtx, bor, l.ID, l.DrawnAmount); err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.Collat.Release(testCtx, cust, pid); err == nil {
		t.Fatal("custodian release before borrower request must fail")
	}
	if _, _, err := app.Collat.Release(testCtx, bor, pid); err != nil {
		t.Fatal(err)
	}
	if p, _, err := app.Collat.Release(testCtx, cust, pid); err != nil || p.Status != shared.PledgeReleased {
		t.Fatalf("custodian release: %v %v", err, p.Status)
	}
}

func TestRiskEventProcessing(t *testing.T) {
	app, _ := testApp(t)
	pub := actor(t, app, "publisher@demo.pledgerail")
	att, _, _ := app.Prices.Submit(testCtx, pub, collateral.PriceRequest{AssetID: "EQ-ACME", Price: 400 * shared.PriceScale})
	hc := 3000
	ev := margin.RevalueRequest{EventID: "evt-1", AssetID: "EQ-ACME", Price: att.Price, PriceTimestamp: att.Timestamp, Source: "risk-engine", RiskMetrics: margin.RiskMetrics{RecommendedHaircutBps: &hc}}
	ack, err := app.Margin.Process(testCtx, ev)
	if err != nil || ack.Status != "ACCEPTED" || len(ack.Results) == 0 || ack.Results[0].TxStatus != ledger.TxCommitted {
		t.Fatalf("ack: %+v %v", ack, err)
	}
	if dup, _ := app.Margin.Process(testCtx, ev); dup.Status != "DUPLICATE" {
		t.Fatal("duplicate event not detected")
	}
	bad := ev
	bad.EventID, bad.Price = "evt-2", att.Price+1
	if _, err := app.Margin.Process(testCtx, bad); err == nil {
		t.Fatal("price not matching attestation must be rejected")
	}
	stale := ev
	stale.EventID, stale.PriceTimestamp = "evt-3", att.Timestamp.Add(-time.Minute)
	if _, err := app.Margin.Process(testCtx, stale); err == nil {
		t.Fatal("stale event must be rejected")
	}
	over := 9000
	hb := ev
	hb.EventID, hb.RiskMetrics.RecommendedHaircutBps = "evt-4", &over
	if _, err := app.Margin.Process(testCtx, hb); err != nil {
		t.Fatal(err)
	}
	a, _, _ := app.Deps.Store.Assets.Find(testCtx, func(a shared.Asset) bool { return a.AssetID == "EQ-ACME" })
	if a.HaircutBps != 5000 {
		t.Fatalf("haircut must be clamped to regulatory max 5000, got %d", a.HaircutBps)
	}
}

func TestRiskEngineEndpointAuth(t *testing.T) {
	app, _ := testApp(t)
	app.Deps.Cfg.RiskEngineSecret = "engine-secret"
	h := server.New(app)
	c := client{t, h}
	body := map[string]any{"event_id": "x", "asset_id": "EQ-ACME", "price": 1, "price_timestamp": time.Now()}
	if code, _ := c.do("POST", "/api/v1/margin/revalue", "", body); code != 401 {
		t.Fatalf("unauthenticated revalue: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/margin/revalue", "", body, "X-Risk-Engine-Key", "wrong"); code != 401 {
		t.Fatalf("wrong key: %d", code)
	}
}
