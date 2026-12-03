package tests

import (
	"crypto/ed25519"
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

func TestPledgeEdgeCases(t *testing.T) {
	e := setup(t)
	pc := pledge.Contract{}

	// Invalid lender org (non-existent or non-LENDER role) must be rejected.
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "p-bad-lender", PositionID: "pos", BorrowerID: "b", LenderOrg: "pub", Units: 100 * U, ConsentHash: "h",
	}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for non-lender org, got %v", err)
	}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "p-missing-lender", PositionID: "pos", BorrowerID: "b", LenderOrg: "unknown", Units: 100 * U, ConsentHash: "h",
	}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for unknown lender org, got %v", err)
	}

	// Zero units or empty consent hash must be rejected.
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "p-zero", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 0, ConsentHash: "h",
	}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for 0 units, got %v", err)
	}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "p-noconsent", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 100 * U, ConsentHash: "",
	}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty consent, got %v", err)
	}

	// Create and endorse two pledges for different lenders; verify GetPledgesByBorrower isolation.
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "pA", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 1000 * U, ConsentHash: "hA",
	}); err != nil {
		t.Fatal(err)
	}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{
		ID: "pB", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendB", Units: 500 * U, ConsentHash: "hB",
	}); err != nil {
		t.Fatal(err)
	}

	psA, err := pc.GetPledgesByBorrower(e.s.As("lendA"), "b")
	if err != nil || len(psA) != 1 || psA[0].ID != "pA" {
		t.Fatalf("lendA should see only pA, got %+v (%v)", psA, err)
	}
	psCust, err := pc.GetPledgesByBorrower(e.s.As("cust"), "b")
	if err != nil || len(psCust) != 2 {
		t.Fatalf("cust should see both pledges, got %d (%v)", len(psCust), err)
	}

	// Fail-closed ReleasePledge: if linked credit line's private data is missing, release must fail.
	_ = pc.ApprovePledge(e.s.As("cust"), "pA")
	_ = (creditline.Contract{}).CreateCreditLine(e.s.As("lendA"), models.CreditLine{
		ID: "lA", BorrowerID: "b", LenderOrg: "lendA", PledgeIDs: []string{"pA"}, Sanctioned: 10_000_000,
	})
	savedPriv := e.s.PrivateData[models.CollectionLoans][models.PrivateKey("line", "lA")]
	delete(e.s.PrivateData[models.CollectionLoans], models.PrivateKey("line", "lA"))
	if err := pc.ReleasePledge(e.s.As("cust"), "pA"); !is(err, access.ErrNotFound) {
		t.Fatalf("expected fail-closed ErrNotFound when line private data missing, got %v", err)
	}
	e.s.PrivateData[models.CollectionLoans][models.PrivateKey("line", "lA")] = savedPriv

	// Normal release when Drawn == 0 succeeds and frees units.
	if err := pc.ReleasePledge(e.s.As("cust"), "pA"); err != nil {
		t.Fatalf("release with 0 drawn failed: %v", err)
	}
	if avail, _ := pc.CheckAvailableUnits(e.s, "pos"); avail != 3500*U {
		t.Fatalf("expected 3500*U available after release, got %d", avail)
	}
}

func TestPriceOracleEdgeCases(t *testing.T) {
	e := setup(t)
	po := priceoracle.Contract{}
	pk, _, _ := ed25519.GenerateKey(nil)

	// Invalid publisher registration.
	if err := po.RegisterPublisher(e.s.As("plat"), "", pk); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty org, got %v", err)
	}
	if err := po.RegisterPublisher(e.s.As("plat"), "pub2", []byte("short")); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for short key, got %v", err)
	}

	// Empty AssetID or future-dated price (>5m) rejected.
	bad := models.PriceAttestation{AssetID: "", Price: 100 * P, Source: "pub", Timestamp: e.s.Now, Sequence: 99}
	bad.Signature = ed25519.Sign(e.pub, priceoracle.CanonicalPrice(bad))
	if err := po.SubmitPrice(e.s.As("pub"), bad); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty AssetID, got %v", err)
	}
	if err := e.priceSeq(105*P, e.s.Now.Add(10*time.Minute), 99); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for future-dated price, got %v", err)
	}

	// Out-of-bounds AssetParams rejected.
	if err := po.SetAssetParams(e.s.As("plat"), models.AssetParams{AssetID: "A", HaircutBps: 10000, RegCapBps: 5000}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for 100%% haircut, got %v", err)
	}
	if err := po.SetAssetParams(e.s.As("plat"), models.AssetParams{AssetID: "A", HaircutBps: 1000, RegCapBps: 0}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for 0 reg cap, got %v", err)
	}

	// Price history returns attested prices in sequence order.
	_ = e.price(102*P, e.s.Now.Add(time.Second))
	hist, err := po.GetPriceHistory(e.s, "A")
	if err != nil || len(hist) != 2 || hist[1].Price != 102*P {
		t.Fatalf("unexpected price history: %+v (%v)", hist, err)
	}
}

func TestCreditLineAndMarginEdgeCases(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	cl := creditline.Contract{}
	mc := margin.Contract{}

	// Idempotent drawdown replay succeeds without double-charging; mismatched amount conflicts.
	l1, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "idem-1", 5_000_000)
	if err != nil || l1.Drawn != 5_000_000 {
		t.Fatalf("first drawdown failed: %v %+v", err, l1)
	}
	lReplay, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "idem-1", 5_000_000)
	if err != nil || lReplay.Drawn != 5_000_000 {
		t.Fatalf("idempotent replay failed: %v %+v", err, lReplay)
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "idem-1", 6_000_000); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict on idempotency key reuse with different amount, got %v", err)
	}

	// Drawdown that would hit MarginCallBps (52% of 40M = 20.8M; already drawn 5M) is rejected.
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "idem-big", 16_000_000); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid when drawdown exceeds available/margin threshold, got %v", err)
	}

	// Invalid repayment amounts rejected.
	if _, err := cl.RecordRepayment(e.s.As("plat"), "l1", 0); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for 0 repayment, got %v", err)
	}
	if _, err := cl.RecordRepayment(e.s.As("plat"), "l1", 9_000_000); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for overpayment, got %v", err)
	}

	// Freezing line blocks new drawdowns.
	if _, err := cl.FreezeCreditLine(e.s.As("lendA"), "l1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RecordDrawdown(e.s.As("upi"), "l1", "idem-frozen", 100_000); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict on frozen line, got %v", err)
	}

	// TriggerMarginCall fails while healthy; CureMarginCall fails while still in MARGIN_CALL.
	if _, err := mc.TriggerMarginCall(e.s.As("plat"), "l1"); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid triggering margin call on healthy line, got %v", err)
	}

	// Draw more before freeze? Unfreeze isn't in contract, so test hysteresis + cure deadline on a fresh line.
	e2 := setup(t)
	e2.activeLine(4000*U, 20_000_000)
	_, _ = cl.RecordDrawdown(e2.s.As("upi"), "l1", "k1", 18_000_000)
	_ = e2.price(85*P, e2.s.Now.Add(time.Second)) // MV=34M, LTV=5294 bps -> MARGIN_CALL
	lMC, err := mc.TriggerMarginCall(e2.s.As("plat"), "l1")
	if err != nil || lMC.Margin != models.Call {
		t.Fatalf("expected MARGIN_CALL, got %+v (%v)", lMC, err)
	}

	// Hysteresis: price recovers to ₹95 (MV=38M, LTV=4736 bps > SafeBps 4000) -> stays MARGIN_CALL.
	_ = e2.price(95*P, e2.s.Now.Add(2*time.Second))
	lHyst, err := mc.RevalueCreditLine(e2.s.As("plat"), "l1")
	if err != nil || lHyst.Margin != models.Call {
		t.Fatalf("hysteresis should keep MARGIN_CALL at 4736 bps, got %+v (%v)", lHyst, err)
	}
	if _, err := mc.CureMarginCall(e2.s.As("plat"), "l1"); !is(err, access.ErrInvalid) {
		t.Fatalf("expected CureMarginCall to fail above SafeBps, got %v", err)
	}

	// Cure deadline expiration escalates MARGIN_CALL -> LIQUIDATION lazily on read.
	e2.s.Now = e2.s.Now.Add(49 * time.Hour)
	_ = e2.price(95*P, e2.s.Now) // keep price fresh while advancing clock past 48h cure window
	st, err := mc.GetMarginState(e2.s.As("lendA"), "l1")
	if err != nil || st != models.Liq {
		t.Fatalf("expected expired cure deadline to escalate to LIQUIDATION, got %s (%v)", st, err)
	}
}

func TestLiquidationAndPortabilityEdgeCases(t *testing.T) {
	e := setup(t)
	e.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e.s.As("upi"), "l1", "k1", 18_000_000)

	// Price drops to ₹80 WITHOUT RevalueCreditLine:
	// 1. Portability InitiateTransfer must block because lazy valuation detects MARGIN_CALL.
	_ = e.price(80*P, e.s.Now.Add(time.Second))
	pc := portability.Contract{}
	if err := pc.InitiateTransfer(e.s.As("plat"), models.Transfer{
		ID: "t-mc", SourceLineID: "l1", DestLenderOrg: "lendB", DestSanctioned: 20_000_000,
	}); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict initiating transfer on lazy MARGIN_CALL line, got %v", err)
	}

	// 2. Liquidation InitiateLiquidation must succeed via lazy valuation, and reject empty/duplicate IDs.
	lq := liquidation.Contract{}
	if err := lq.InitiateLiquidation(e.s.As("lendA"), models.Liquidation{
		ID: "", LineID: "l1", PledgeID: "p1", Units: 100 * U,
	}); !is(err, access.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty liquidation ID, got %v", err)
	}
	if err := lq.InitiateLiquidation(e.s.As("lendA"), models.Liquidation{
		ID: "q-lazy", LineID: "l1", PledgeID: "p1", Units: 500 * U,
	}); err != nil {
		t.Fatalf("expected lazy InitiateLiquidation to succeed, got %v", err)
	}
	if err := lq.InitiateLiquidation(e.s.As("lendA"), models.Liquidation{
		ID: "q-lazy", LineID: "l1", PledgeID: "p1", Units: 500 * U,
	}); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate liquidation ID, got %v", err)
	}

	// Portability WATCH preservation + collision + cancel edge cases on a fresh WATCH line.
	e2 := setup(t)
	e2.activeLine(4000*U, 20_000_000)
	_, _ = (creditline.Contract{}).RecordDrawdown(e2.s.As("upi"), "l1", "k1", 18_000_000)
	_ = e2.price(95*P, e2.s.Now.Add(time.Second)) // MV=38M, LTV=4736 bps -> WATCH

	if err := pc.InitiateTransfer(e2.s.As("plat"), models.Transfer{
		ID: "t-watch", SourceLineID: "l1", DestLenderOrg: "lendB", DestSanctioned: 20_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := pc.InitiateTransfer(e2.s.As("plat"), models.Transfer{
		ID: "t-watch", SourceLineID: "l1", DestLenderOrg: "lendB", DestSanctioned: 20_000_000,
	}); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate transfer ID, got %v", err)
	}
	for _, o := range []string{"lendA", "lendB", "cust"} {
		_, _ = pc.ApproveTransfer(e2.s.As(o), "t-watch")
	}
	// Colliding newLineID ("l1") must be rejected.
	if _, err := pc.CompleteTransfer(e2.s.As("plat"), "t-watch", "l1"); !is(err, access.ErrConflict) {
		t.Fatalf("expected ErrConflict for colliding newLineID, got %v", err)
	}
	nl, err := pc.CompleteTransfer(e2.s.As("plat"), "t-watch", "l2")
	if err != nil {
		t.Fatal(err)
	}
	if nl.Margin != models.Watch {
		t.Fatalf("expected transferred line to preserve WATCH margin state, got %s", nl.Margin)
	}

	// CancelTransfer: unauthorized org rejected; authorized org cancels cleanly.
	if err := pc.InitiateTransfer(e2.s.As("plat"), models.Transfer{
		ID: "t-cancel", SourceLineID: "l2", DestLenderOrg: "lendA", DestSanctioned: 20_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := pc.CancelTransfer(e2.s.As("pub"), "t-cancel"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for pub cancelling transfer, got %v", err)
	}
	if err := pc.CancelTransfer(e2.s.As("lendB"), "t-cancel"); err != nil {
		t.Fatalf("cancel transfer failed: %v", err)
	}
	if _, err := pc.ApproveTransfer(e2.s.As("lendA"), "t-cancel"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("expected approval on cancelled transfer to fail, got %v", err)
	}
}
