package tests

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/contracts/creditline"
	"github.com/pledgerail/chaincode/contracts/liquidation"
	"github.com/pledgerail/chaincode/contracts/margin"
	"github.com/pledgerail/chaincode/contracts/pledge"
	"github.com/pledgerail/chaincode/contracts/portability"
	"github.com/pledgerail/chaincode/contracts/priceoracle"
	"github.com/pledgerail/chaincode/models"
)

const U = models.UnitScale
const P = 10_000 // price scale

type env struct {
	t   *testing.T
	s   *access.MemStub
	pub ed25519.PrivateKey
	seq int64
}

func setup(t *testing.T) *env {
	s := access.NewMemStub()
	for id, typ := range map[string]string{"plat": "NETWORK_OPERATOR", "cust": "CUSTODIAN", "lendA": "LENDER", "lendB": "LENDER", "pub": "PRICE_PUBLISHER", "upi": "UPI_ISSUER"} {
		_ = access.Put(s, models.Key("org", id), models.Org{ID: id, Type: typ})
	}
	pk, sk, _ := ed25519.GenerateKey(nil)
	if err := (priceoracle.Contract{}).RegisterPublisher(s.As("plat"), "pub", pk); err != nil {
		t.Fatal(err)
	}
	_ = (priceoracle.Contract{}).SetAssetParams(s.As("plat"), models.AssetParams{AssetID: "A", HaircutBps: 2000, RegCapBps: 5000})
	e := &env{t: t, s: s, pub: sk}
	e.price(100*P, time.Now())
	if err := (pledge.Contract{}).AttestHolding(s.As("cust"), models.Holding{PositionID: "pos", BorrowerID: "b", AssetID: "A", CustodianOrg: "cust", TotalUnits: 4000 * U}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) price(px int64, ts time.Time) error { return e.priceSeq(px, ts, 0) }
func (e *env) priceSeq(px int64, ts time.Time, seq int64) error {
	if seq == 0 {
		e.seq++
		seq = e.seq
	}
	a := models.PriceAttestation{AssetID: "A", Price: px, Source: "pub", Timestamp: ts, Sequence: seq}
	a.Signature = ed25519.Sign(e.pub, priceoracle.CanonicalPrice(a))
	return (priceoracle.Contract{}).SubmitPrice(e.s.As("pub"), a)
}

func (e *env) activeLine(units, sanctioned int64) {
	pc := pledge.Contract{}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: units, ConsentHash: "h"}); err != nil {
		e.t.Fatal(err)
	}
	if err := pc.ApprovePledge(e.s.As("cust"), "p1"); err != nil {
		e.t.Fatal(err)
	}
	cl := creditline.Contract{}
	if err := cl.CreateCreditLine(e.s.As("lendA"), models.CreditLine{ID: "l1", BorrowerID: "b", LenderOrg: "lendA", PledgeIDs: []string{"p1"}, Sanctioned: sanctioned}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := cl.ActivateCreditLine(e.s.As("lendA"), "l1"); err != nil {
		e.t.Fatal(err)
	}
}

func is(err, target error) bool { return errors.Is(err, target) }

func TestDoublePledgePrevented(t *testing.T) {
	e := setup(t)
	pc := pledge.Contract{}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 2400 * U, ConsentHash: "h"}); err != nil {
		t.Fatal(err)
	}
	err := pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: "p2", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendB", Units: 2400 * U, ConsentHash: "h"})
	if !is(err, access.ErrConflict) {
		t.Fatalf("double pledge must conflict, got %v", err)
	}
	if n, _ := pc.CheckAvailableUnits(e.s, "pos"); n != 1600*U {
		t.Fatalf("available=%d", n)
	}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: "p3", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 1600 * U}); !is(err, access.ErrInvalid) {
		t.Fatalf("missing consent must be invalid, got %v", err)
	}
	if ps, _ := pc.GetPledgesByBorrower(e.s, "b"); len(ps) != 1 {
		t.Fatalf("pledges by borrower: %d", len(ps))
	}
}

func TestUnauthorizedCallers(t *testing.T) {
	e := setup(t)
	pc := pledge.Contract{}
	if err := pc.CreatePledge(e.s.As("lendA"), models.Pledge{ID: "p1", PositionID: "pos", BorrowerID: "b", Units: 1, ConsentHash: "h"}); !is(err, access.ErrUnauthorized) {
		t.Fatalf("lender created pledge: %v", err)
	}
	_ = pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 10 * U, ConsentHash: "h"})
	if err := pc.ApprovePledge(e.s.As("lendA"), "p1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("lender endorsed pledge: %v", err)
	}
	if err := pc.ApprovePledge(e.s.As("cust"), "p1"); err != nil {
		t.Fatal(err)
	}
	if err := pc.ApprovePledge(e.s.As("cust"), "p1"); !is(err, access.ErrConflict) {
		t.Fatalf("re-approval must be invalid transition: %v", err)
	}
	if err := (creditline.Contract{}).CreateCreditLine(e.s.As("lendB"), models.CreditLine{ID: "l", BorrowerID: "b", LenderOrg: "lendA", PledgeIDs: []string{"p1"}, Sanctioned: 1}); !is(err, access.ErrUnauthorized) {
		t.Fatalf("other lender created line: %v", err)
	}
}

func TestPriceValidation(t *testing.T) {
	e := setup(t)
	now := time.Now()
	if err := e.priceSeq(100*P, now, 1); !is(err, access.ErrConflict) {
		t.Fatalf("out-of-order seq: %v", err)
	}
	if err := e.price(90*P, now.Add(-time.Hour)); !is(err, access.ErrInvalid) {
		t.Fatalf("older-than-latest: %v", err)
	}
	if err := e.price(90*P, now.Add(-72*time.Hour)); !is(err, access.ErrInvalid) {
		t.Fatalf("stale: %v", err)
	}
	if err := e.price(0, now); !is(err, access.ErrInvalid) {
		t.Fatalf("zero price: %v", err)
	}
	bad := models.PriceAttestation{AssetID: "A", Price: 5, Source: "pub", Timestamp: now, Sequence: 99, Signature: []byte("junk")}
	if err := (priceoracle.Contract{}).SubmitPrice(e.s.As("pub"), bad); !is(err, access.ErrInvalid) {
		t.Fatalf("bad signature: %v", err)
	}
	if err := (priceoracle.Contract{}).SubmitPrice(e.s.As("lendA"), bad); !is(err, access.ErrUnauthorized) {
		t.Fatalf("non-publisher: %v", err)
	}
	if h, _ := (priceoracle.Contract{}).GetPriceHistory(e.s, "A"); len(h) != 1 {
		t.Fatalf("history len %d", len(h))
	}
}

func TestDrawingPowerEnforcement(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000) // ₹4L MV, sanctioned ₹2L
	cl := creditline.Contract{}
	l, _ := cl.GetCreditLine(e.s, "l1")
	if l.DrawingPower != 20_000_000 {
		t.Fatalf("dp=%d", l.DrawingPower)
	}
	if _, err := cl.RecordDrawdown(e.s.As("lendA"), "l1", "k", 1); !is(err, access.ErrUnauthorized) {
		t.Fatalf("only UPI issuer may record drawdown: %v", err)
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "k1", 20_000_001); !is(err, access.ErrInvalid) {
		t.Fatalf("over limit: %v", err)
	}
	l, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "k2", 18_000_000)
	if err != nil || l.Drawn != 18_000_000 {
		t.Fatalf("%v %+v", err, l)
	}
	l, _ = cl.RecordDrawdown(e.s.As("upi"), "l1", "k2", 18_000_000)
	if l.Drawn != 18_000_000 {
		t.Fatal("replayed drawdown duplicated")
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "k3", 2_000_001); !is(err, access.ErrInvalid) {
		t.Fatalf("drawdown beyond remaining power: %v", err)
	}
	// 9% fall -> dp 1.82M (regulatory 50% of 3.64M), drawn 1.8M
	if err := e.price(91*P, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	l, err = (margin.Contract{}).RevalueCreditLine(e.s.As("plat"), "l1")
	if err != nil || l.DrawingPower != 18_200_000 || l.Available != 200_000 || l.LTVBps != 4945 || l.Margin != models.Watch {
		t.Fatalf("%v dp=%d avail=%d ltv=%d m=%s", err, l.DrawingPower, l.Available, l.LTVBps, l.Margin)
	}
}

func TestMarginTransitionsAndCure(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	cl, mc := creditline.Contract{}, margin.Contract{}
	_, _ = cl.RecordDrawdown(e.s.As("upi"), "l1", "k1", 18_000_000)
	if _, err := mc.TriggerMarginCall(e.s.As("plat"), "l1"); !is(err, access.ErrInvalid) {
		t.Fatalf("margin call below threshold must be rejected: %v", err)
	}
	_ = e.price(80*P, time.Now().Add(time.Second)) // MV 3.2M -> LTV 56%
	l, err := mc.TriggerMarginCall(e.s.As("plat"), "l1")
	if err != nil || l.Margin != models.Call || l.Available != 0 || l.CureDeadline.IsZero() {
		t.Fatalf("%v %+v", err, l)
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "k9", 1); err == nil {
		t.Fatal("spending allowed during margin call")
	}
	if _, err := mc.CureMarginCall(e.s.As("plat"), "l1"); !is(err, access.ErrInvalid) {
		t.Fatalf("cure without improvement must fail: %v", err)
	}
	// repay to 40% of 3.2M = 1.28M => repay 0.52M
	if _, err := cl.RecordRepayment(e.s.As("plat"), "l1", 5_200_000); err != nil {
		t.Fatal(err)
	}
	l, err = mc.CureMarginCall(e.s.As("plat"), "l1")
	if err != nil || l.Margin != models.Healthy {
		t.Fatalf("cure: %v %+v", err, l)
	}
	if _, err := cl.RecordRepayment(e.s.As("plat"), "l1", 99_999_999); !is(err, access.ErrInvalid) {
		t.Fatal("over-repayment accepted")
	}
}

func TestInvalidStateTransitions(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	cl := creditline.Contract{}
	if _, err := cl.ActivateCreditLine(e.s.As("lendA"), "l1"); !is(err, access.ErrConflict) {
		t.Fatalf("re-activate: %v", err)
	}
	if _, err := cl.FreezeCreditLine(e.s.As("lendA"), "l1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.FreezeCreditLine(e.s.As("lendA"), "l1"); !is(err, access.ErrConflict) {
		t.Fatalf("double freeze: %v", err)
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "x", 1); !is(err, access.ErrConflict) {
		t.Fatalf("drawdown on frozen: %v", err)
	}
	if err := (pledge.Contract{}).ReleasePledge(e.s.As("cust"), "p1"); err != nil {
		t.Fatal(err) // no loan drawn: release permitted
	}
	if err := (pledge.Contract{}).ReleasePledge(e.s.As("cust"), "p1"); !is(err, access.ErrConflict) {
		t.Fatalf("double release: %v", err)
	}
}

func TestReleaseBlockedWithLoan(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k", 100)
	if err := (pledge.Contract{}).ReleasePledge(e.s.As("cust"), "p1"); !is(err, access.ErrConflict) {
		t.Fatalf("release with loan: %v", err)
	}
}

func TestLiquidationEndorsementRequirements(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	cl, mc, lq := creditline.Contract{}, margin.Contract{}, liquidation.Contract{}
	_, _ = cl.RecordDrawdown(e.s.As("upi"), "l1", "k", 18_000_000)
	q := models.Liquidation{ID: "q1", LineID: "l1", PledgeID: "p1", Units: 1000 * U}
	if err := lq.InitiateLiquidation(e.s.As("lendA"), q); !is(err, access.ErrConflict) {
		t.Fatalf("liquidation of healthy line: %v", err)
	}
	_ = e.price(80*P, time.Now().Add(time.Second))
	_, _ = mc.RevalueCreditLine(e.s.As("plat"), "l1")
	if err := lq.InitiateLiquidation(e.s.As("lendA"), q); err != nil {
		t.Fatal(err)
	}
	if _, err := lq.ApproveLiquidation(e.s.As("lendB"), "q1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("other lender approved: %v", err)
	}
	if _, err := lq.ApproveLiquidation(e.s.As("lendA"), "q1"); err != nil {
		t.Fatal(err)
	}
	if err := lq.RecordInstruction(e.s.As("lendA"), "q1"); !is(err, access.ErrConflict) {
		t.Fatalf("instruction with lender approval only: %v", err)
	}
	if _, err := lq.ApproveLiquidation(e.s.As("cust"), "q1"); err != nil {
		t.Fatal(err)
	}
	if err := lq.ConfirmCustodianExecution(e.s.As("cust"), "q1", 100); !is(err, access.ErrConflict) {
		t.Fatalf("confirm before instruction: %v", err)
	}
	if err := lq.RecordInstruction(e.s.As("lendA"), "q1"); err != nil {
		t.Fatal(err)
	}
	if err := lq.ConfirmCustodianExecution(e.s.As("lendA"), "q1", 100); !is(err, access.ErrUnauthorized) {
		t.Fatalf("lender confirmed execution: %v", err)
	}
	if err := lq.ConfirmCustodianExecution(e.s.As("cust"), "q1", 8_000_000); err != nil {
		t.Fatal(err)
	}
	l, err := lq.ApplyLiquidationProceeds(e.s.As("plat"), "q1")
	if err != nil || l.Drawn != 10_000_000 {
		t.Fatalf("%v drawn=%d", err, l.Drawn)
	}
	if n, _ := (pledge.Contract{}).CheckAvailableUnits(e.s, "pos"); n != 0 {
		t.Fatalf("available after sale: %d", n) // 4000 total -1000 sold = 3000 held, 3000 reserved
	}
	if l.TotalMV != 3000*U/U*80*100 {
		t.Fatalf("valuation must reflect reduced units: %d", l.TotalMV)
	}
}

func TestPortabilityConsistency(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k", 10_000_000)
	pc := portability.Contract{}
	if err := pc.InitiateTransfer(e.s.As("plat"), models.Transfer{ID: "t1", SourceLineID: "l1", DestLenderOrg: "lendA", DestSanctioned: 1}); !is(err, access.ErrConflict) {
		t.Fatalf("same-lender transfer: %v", err)
	}
	if err := pc.InitiateTransfer(e.s.As("plat"), models.Transfer{ID: "t1", SourceLineID: "l1", DestLenderOrg: "lendB", DestSanctioned: 20_000_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.CompleteTransfer(e.s.As("plat"), "t1", "l2"); !is(err, access.ErrConflict) {
		t.Fatalf("complete without approvals: %v", err)
	}
	if _, err := pc.ApproveTransfer(e.s.As("upi"), "t1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("non-party approved: %v", err)
	}
	for _, o := range []string{"lendA", "lendB", "cust"} {
		if _, err := pc.ApproveTransfer(e.s.As(o), "t1"); err != nil {
			t.Fatal(err)
		}
	}
	nl, err := pc.CompleteTransfer(e.s.As("plat"), "t1", "l2")
	if err != nil || nl.Drawn != 10_000_000 || nl.LenderOrg != "lendB" {
		t.Fatalf("%v %+v", err, nl)
	}
	old, _ := (creditline.Contract{}).GetCreditLine(e.s, "l1")
	p, _ := (pledge.Contract{}).GetPledge(e.s, "p1")
	if old.Status != "CLOSED" || old.Drawn != 0 || p.LenderOrg != "lendB" || p.LineID != "l2" {
		t.Fatalf("inconsistent transfer: %+v %+v", old, p)
	}
	if _, err := pc.CompleteTransfer(e.s.As("plat"), "t1", "l3"); !is(err, access.ErrConflict) {
		t.Fatal("transfer completed twice")
	}
}

func TestPrivateStateLayoutAndHashIntegrity(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "secret-idem-key", 1_000_000)

	// Public state must use *_pub keys and must not leak borrower ID, sanctioned limit, or drawdown keys.
	for _, pubKey := range []string{"holding_pub:pos", "pledge_pub:p1", "line_pub:l1"} {
		raw, ok := e.s.Data[pubKey]
		if !ok {
			t.Fatalf("missing public state key %s", pubKey)
		}
		s := string(raw)
		if strings.Contains(s, `"borrower_id"`) || strings.Contains(s, `"sanctioned"`) || strings.Contains(s, "secret-idem-key") {
			t.Fatalf("public state %s leaked private fields: %s", pubKey, s)
		}
	}

	// Private data collections must hold the split private records.
	if _, ok := e.s.PrivateData[models.CollectionHoldings]["holding_priv:pos"]; !ok {
		t.Fatal("missing private holding in pdc_holdings")
	}
	for _, privKey := range []string{"pledge_priv:p1", "line_priv:l1", "pledgeb:b:p1"} {
		if _, ok := e.s.PrivateData[models.CollectionLoans][privKey]; !ok {
			t.Fatalf("missing private record %s in pdc_loans", privKey)
		}
	}

	// Tampering with private data must fail the salted hash check on read.
	e.s.PrivateData[models.CollectionLoans]["line_priv:l1"] = []byte(`{"id":"l1","borrower_id":"attacker","sanctioned":999,"salt":"bad"}`)
	if _, err := (creditline.Contract{}).GetCreditLine(e.s, "l1"); !is(err, access.ErrConflict) {
		t.Fatalf("expected hash mismatch ErrConflict, got %v", err)
	}
}

func TestPrivateCollectionUnauthorizedAccess(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)

	// Enforce collection membership matching collections_config.json.
	e.s.CollectionMembers = map[string]map[string]bool{
		models.CollectionHoldings: {"plat": true, "cust": true},
		models.CollectionLoans:    {"plat": true, "cust": true, "lendA": true, "upi": true},
	}

	// Price publisher is not a member of either private collection.
	if _, err := (pledge.Contract{}).GetPledge(e.s.As("pub"), "p1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for pub reading pdc_loans, got %v", err)
	}
	if _, err := (creditline.Contract{}).GetCreditLine(e.s.As("pub"), "l1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for pub reading credit line, got %v", err)
	}
	if _, err := e.s.As("pub").GetPrivateData(models.CollectionHoldings, "holding_priv:pos"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for pub reading pdc_holdings, got %v", err)
	}
	if err := e.s.As("pub").PutPrivateData(models.CollectionLoans, "hack", []byte("1")); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for pub writing pdc_loans, got %v", err)
	}

	// Lender is not a member of pdc_holdings (custodian-only), but can read pdc_loans.
	if _, err := e.s.As("lendA").GetPrivateData(models.CollectionHoldings, "holding_priv:pos"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for lendA reading pdc_holdings, got %v", err)
	}
	if _, err := (creditline.Contract{}).GetCreditLine(e.s.As("lendA"), "l1"); err != nil {
		t.Fatalf("expected lendA to read its own credit line, got %v", err)
	}
}

func TestLazyValuationOnRead(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	if _, err := (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k1", 18_100_000); err != nil {
		t.Fatal(err)
	}

	// Price drops to ₹80 without anyone calling RevalueCreditLine.
	if err := e.price(80*P, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.s.Now = time.Now().Add(time.Minute)

	// GetCreditLine and GetMarginState must lazily reflect MARGIN_CALL and zero available credit.
	l, err := (creditline.Contract{}).GetCreditLine(e.s.As("lendA"), "l1")
	if err != nil {
		t.Fatal(err)
	}
	if l.Margin != models.Call || l.Available != 0 || l.TotalMV != 32_000_000 {
		t.Fatalf("expected lazy MARGIN_CALL valuation, got %+v", l)
	}
	st, err := (margin.Contract{}).GetMarginState(e.s.As("lendA"), "l1")
	if err != nil || st != models.Call {
		t.Fatalf("expected lazy margin state %s, got %s (%v)", models.Call, st, err)
	}
}

func TestMinSaleLiquidationEnforced(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k1", 18_000_000)
	_ = e.price(80*P, time.Now().Add(time.Second))
	_, _ = (margin.Contract{}).RevalueCreditLine(e.s.As("plat"), "l1")

	lq := liquidation.Contract{}
	// Attempting to liquidate the entire 4000-unit holding must be rejected.
	if err := lq.InitiateLiquidation(e.s.As("lendA"), models.Liquidation{ID: "q-all", LineID: "l1", PledgeID: "p1", Units: 4000 * U}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for over-liquidation, got %v", err)
	}
	// Minimum sale for drawn=18M, mv=32M, safe=4000bps at ₹80 is ~1083.33 units (1_083_333_375 micro-units).
	minVal := models.MinLiquidationValue(18_000_000, 32_000_000, models.DefaultRiskParams().SafeBps)
	minUnits := models.UnitsForValue(minVal, 80*P)
	if err := lq.InitiateLiquidation(e.s.As("lendA"), models.Liquidation{ID: "q-min", LineID: "l1", PledgeID: "p1", Units: minUnits}); err != nil {
		t.Fatalf("expected min-sale proposal to succeed, got %v", err)
	}
}

func TestStateBasedEndorsementHelpers(t *testing.T) {
	e := setup(t)
	key := models.Key("liq", "q1")
	if err := access.SetKeyEndorsement(e.s, key, "Org1MSP", "Org2MSP"); err != nil {
		t.Fatalf("SetKeyEndorsement: %v", err)
	}
	orgs, err := access.GetKeyEndorsers(e.s, key)
	if err != nil {
		t.Fatalf("GetKeyEndorsers: %v", err)
	}
	if len(orgs) != 2 {
		t.Fatalf("expected 2 endorsers, got %v", orgs)
	}
	if err := access.ClearKeyEndorsement(e.s, key); err != nil {
		t.Fatalf("ClearKeyEndorsement: %v", err)
	}
	orgs, err = access.GetKeyEndorsers(e.s, key)
	if err != nil || len(orgs) != 0 {
		t.Fatalf("expected cleared endorsers, got %v (%v)", orgs, err)
	}
}

func TestSecurityHardening(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k1", 18_000_000)
	_ = e.price(80*P, time.Now().Add(time.Second))
	_, _ = (margin.Contract{}).RevalueCreditLine(e.s.As("plat"), "l1")

	// Unrelated lender (lendB) cannot initiate liquidation or read lendA's line.
	if err := (liquidation.Contract{}).InitiateLiquidation(e.s.As("lendB"), models.Liquidation{ID: "q-unauth", LineID: "l1", PledgeID: "p1", Units: 100 * U}); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for lendB initiating liquidation, got %v", err)
	}
	if _, err := (creditline.Contract{}).GetCreditLine(e.s.As("lendB"), "l1"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for lendB reading lendA's line, got %v", err)
	}

	// Re-attesting holding cannot wipe ReservedUnits or shrink TotalUnits below ReservedUnits.
	if err := (pledge.Contract{}).AttestHolding(e.s.As("cust"), models.Holding{PositionID: "pos", BorrowerID: "b", AssetID: "A", CustodianOrg: "cust", TotalUnits: 100 * U}); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict when TotalUnits < ReservedUnits, got %v", err)
	}
	if err := (pledge.Contract{}).AttestHolding(e.s.As("cust"), models.Holding{PositionID: "pos", BorrowerID: "b", AssetID: "A", CustodianOrg: "cust", TotalUnits: 5000 * U}); err != nil {
		t.Fatalf("re-attest larger holding: %v", err)
	}
	if avail, _ := (pledge.Contract{}).CheckAvailableUnits(e.s, "pos"); avail != 1000*U {
		t.Fatalf("expected 1000*U available (4000*U still reserved), got %d", avail)
	}

	// Verify SBE policies were automatically attached to pledge and liquidation keys.
	if endorsers, err := access.GetKeyEndorsers(e.s, models.PublicKey("pledge", "p1")); err != nil || len(endorsers) != 1 || endorsers[0] != "cust" {
		t.Fatalf("expected pledge SBE [cust], got %v (%v)", endorsers, err)
	}
	if err := (liquidation.Contract{}).InitiateLiquidation(e.s.As("lendA"), models.Liquidation{ID: "q-sbe", LineID: "l1", PledgeID: "p1", Units: 100 * U}); err != nil {
		t.Fatal(err)
	}
	if endorsers, err := access.GetKeyEndorsers(e.s, models.Key("liq", "q-sbe")); err != nil || len(endorsers) != 2 {
		t.Fatalf("expected liquidation SBE [lendA, cust], got %v (%v)", endorsers, err)
	}
}
