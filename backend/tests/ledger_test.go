package tests

import (
	"testing"
	"time"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/shared"
)

var (
	cCust = ledger.Caller{OrgID: "cust", OrgType: shared.OrgCustodian}
	cLend = ledger.Caller{OrgID: "lend", OrgType: shared.OrgLender}
	cPlat = ledger.Caller{OrgID: "plat", OrgType: shared.OrgNetworkOperator}
	cPub  = ledger.Caller{OrgID: "pub", OrgType: shared.OrgPricePublisher}
)

func newLedger(t *testing.T) *ledger.MockLedgerAdapter {
	m := ledger.NewMock()
	m.RegisterPublisher("pub", "k")
	if _, err := m.AttestHolding(testCtx, cCust, ledger.Holding{PositionID: "pos", BorrowerID: "b", AssetID: "A", CustodianOrgID: "cust", TotalUnits: 100 * shared.UnitScale}); err != nil {
		t.Fatal(err)
	}
	return m
}

func price(m *ledger.MockLedgerAdapter, p, seq int64, ts time.Time, key string) error {
	a := shared.PriceAttestation{AssetID: "A", Price: p, Source: "pub", Timestamp: ts, Sequence: seq}
	a.Signature = ledger.SignPrice(key, a)
	_, err := m.SubmitPrice(testCtx, cPub, a)
	return err
}

func TestLedgerPriceRules(t *testing.T) {
	m := newLedger(t)
	now := time.Now()
	if err := price(m, 100*shared.PriceScale, 1, now, "wrong-key"); err == nil {
		t.Fatal("invalid signature accepted")
	}
	if err := price(m, 100*shared.PriceScale, 1, now, "k"); err != nil {
		t.Fatal(err)
	}
	if err := price(m, 99*shared.PriceScale, 1, now, "k"); err == nil {
		t.Fatal("out-of-order sequence accepted")
	}
	if err := price(m, 99*shared.PriceScale, 2, now.Add(-time.Hour), "k"); err == nil {
		t.Fatal("older-than-latest price accepted")
	}
	if err := price(m, 99*shared.PriceScale, 3, now.Add(-48*time.Hour), "k"); err == nil {
		t.Fatal("stale price accepted")
	}
	if err := price(m, 0, 4, now, "k"); err == nil {
		t.Fatal("zero price accepted")
	}
	a := shared.PriceAttestation{AssetID: "A", Price: 1, Source: "pub", Timestamp: now, Sequence: 9}
	a.Signature = ledger.SignPrice("k", a)
	if _, err := m.SubmitPrice(testCtx, cLend, a); err == nil {
		t.Fatal("non-publisher submitted price")
	}
}

func TestLedgerPledgeAccessAndTransitions(t *testing.T) {
	m := newLedger(t)
	rec := ledger.PledgeRecord{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrgID: "lend", Units: 60 * shared.UnitScale, ConsentHash: "h"}
	if _, err := m.CreatePledge(testCtx, cLend, rec); err == nil {
		t.Fatal("lender identity must not create pledges")
	}
	if _, err := m.CreatePledge(testCtx, cPlat, rec); err != nil {
		t.Fatal(err)
	}
	rec2 := rec
	rec2.ID = "p2"
	if _, err := m.CreatePledge(testCtx, cPlat, rec2); err == nil {
		t.Fatal("double encumbrance accepted")
	}
	if _, err := m.ApprovePledge(testCtx, ledger.Caller{OrgID: "other", OrgType: shared.OrgCustodian}, "p1"); err == nil {
		t.Fatal("wrong custodian endorsed")
	}
	if _, err := m.ApprovePledge(testCtx, cCust, "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApprovePledge(testCtx, cCust, "p1"); err == nil {
		t.Fatal("re-approval must be an invalid transition")
	}
	if n, _ := m.CheckAvailableUnits(testCtx, "pos"); n != 40*shared.UnitScale {
		t.Fatalf("available %d", n)
	}
	if _, err := m.ReleasePledge(testCtx, cLend, "p1"); err == nil {
		t.Fatal("lender released collateral")
	}
}

func TestLedgerDrawingPowerEnforced(t *testing.T) {
	m := newLedger(t)
	_ = price(m, 100*shared.PriceScale, 1, time.Now(), "k")
	m.CreatePledge(testCtx, cPlat, ledger.PledgeRecord{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrgID: "lend", Units: 100 * shared.UnitScale, ConsentHash: "h"})
	m.ApprovePledge(testCtx, cCust, "p1")
	if _, _, err := m.CreateCreditLine(testCtx, cPlat, ledger.CreditLineRecord{ID: "l", BorrowerID: "b", LenderOrgID: "lend", PledgeIDs: []string{"p1"}, Sanctioned: 1}); err == nil {
		t.Fatal("platform created a line")
	}
	_, _, err := m.CreateCreditLine(testCtx, cLend, ledger.CreditLineRecord{ID: "l", BorrowerID: "b", LenderOrgID: "lend", PledgeIDs: []string{"p1"}, Sanctioned: 100_000})
	if err != nil {
		t.Fatal(err)
	}
	upi := ledger.Caller{OrgID: "upi", OrgType: shared.OrgUPIIssuer}
	if _, _, err := m.RecordDrawdown(testCtx, upi, "l", "k1", 1000); err == nil {
		t.Fatal("drawdown on inactive line accepted")
	}
	rec, _, err := m.ActivateCreditLine(testCtx, cLend, "l")
	if err != nil || rec.DrawingPower != 100_000 { // MV=10,000 INR=1,000,000 paise; reg 50% => 500,000; sanctioned 100,000
		t.Fatalf("activate: %v dp=%d", err, rec.DrawingPower)
	}
	if _, _, err := m.RecordDrawdown(testCtx, upi, "l", "k1", 100_001); err == nil {
		t.Fatal("drawdown above drawing power accepted")
	}
	if _, _, err := m.RecordDrawdown(testCtx, cLend, "l", "k2", 10); err == nil {
		t.Fatal("non-UPI issuer recorded drawdown")
	}
	r1, _, _ := m.RecordDrawdown(testCtx, upi, "l", "k3", 40_000)
	r2, _, _ := m.RecordDrawdown(testCtx, upi, "l", "k3", 40_000)
	if r1.Drawn != 40_000 || r2.Drawn != 40_000 {
		t.Fatal("ledger replay created a second drawdown")
	}
	if _, _, err := m.FreezeCreditLine(testCtx, cLend, "l"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.RecordDrawdown(testCtx, upi, "l", "k4", 1); err == nil {
		t.Fatal("drawdown on frozen line accepted")
	}
	if _, err := m.CheckAvailableUnits(testCtx, "pos"); err != nil {
		t.Fatal(err)
	}
}

func TestLedgerTransactionsReportStatus(t *testing.T) {
	m := newLedger(t)
	tx, err := m.CreatePledge(testCtx, cPlat, ledger.PledgeRecord{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrgID: "l", Units: 1, ConsentHash: "h"})
	if err != nil || tx.TxID == "" || tx.Status != ledger.TxCommitted {
		t.Fatalf("%+v %v", tx, err)
	}
	tx, err = m.CreatePledge(testCtx, cPlat, ledger.PledgeRecord{ID: "p1", PositionID: "pos", BorrowerID: "b", LenderOrgID: "l", Units: 1, ConsentHash: "h"})
	if err == nil || tx.Status != ledger.TxFailed {
		t.Fatal("failed tx must report FAILED")
	}
}

func TestLedgerSnapshotRoundTrip(t *testing.T) {
	m := newLedger(t)
	var snap []byte
	m.Persist = func(b []byte) { snap = b }
	m.RegisterPublisher("pub2", "k2")
	m2 := ledger.NewMock()
	if err := m2.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if n, err := m2.CheckAvailableUnits(testCtx, "pos"); err != nil || n != 100*shared.UnitScale {
		t.Fatalf("restore lost holdings: %v %d", err, n)
	}
}
