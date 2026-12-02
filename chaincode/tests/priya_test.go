package tests

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/contracts/creditline"
	"github.com/pledgerail/chaincode/contracts/margin"
	"github.com/pledgerail/chaincode/contracts/pledge"
	"github.com/pledgerail/chaincode/contracts/priceoracle"
	"github.com/pledgerail/chaincode/models"
)

// The demo network has two MSPs, each holding several roles.
const (
	org1 = "Org1MSP" // custodian, price publisher, network operator
	org2 = "Org2MSP" // lender and UPI issuer
)

const rupee = 100 // paise

type demo struct {
	t   *testing.T
	s   *access.MemStub
	key ed25519.PrivateKey
	seq int64
}

func newDemo(t *testing.T) *demo {
	s := access.NewMemStub()
	err := access.Bootstrap(s.As(org1), []models.Org{
		{ID: org1, Type: "CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"},
		{ID: org2, Type: "LENDER,UPI_ISSUER"},
	})
	must(t, err)
	pk, sk, _ := ed25519.GenerateKey(nil)
	must(t, priceoracle.Contract{}.RegisterPublisher(s.As(org1), org1, pk))
	must(t, priceoracle.Contract{}.SetAssetParams(s.As(org1), models.AssetParams{AssetID: "MF-DEMO-EQ", HaircutBps: 2000, RegCapBps: 5000}))
	return &demo{t: t, s: s, key: sk}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *demo) price(rupees int64) {
	d.t.Helper()
	d.seq++
	a := models.PriceAttestation{AssetID: "MF-DEMO-EQ", Price: rupees * 10_000, Source: org1, Timestamp: d.s.Now, Sequence: d.seq}
	a.Signature = ed25519.Sign(d.key, priceoracle.CanonicalPrice(a))
	must(d.t, priceoracle.Contract{}.SubmitPrice(d.s.As(org1), a))
}

func (d *demo) pay(key string, rupees int64) (*models.CreditLine, error) {
	return creditline.Contract{}.RecordDrawdown(d.s.As(org2), "line-priya", key, rupees*rupee)
}

// TestPriyaScenario is the demo script on the in-memory stub: pledge, spend,
// crash, instant freeze without any revaluation transaction, then cure.
func TestPriyaScenario(t *testing.T) {
	d := newDemo(t)
	pc, cc := pledge.Contract{}, creditline.Contract{}
	d.price(100)

	// ₹4,00,000 of fund units: 4,000 units at ₹100.
	must(t, pc.AttestHolding(d.s.As(org1), models.Holding{PositionID: "pos-priya", BorrowerID: "priya", AssetID: "MF-DEMO-EQ", CustodianOrg: org1, TotalUnits: 4000 * U}))
	must(t, pc.CreatePledge(d.s.As(org1), models.Pledge{ID: "p-priya", PositionID: "pos-priya", BorrowerID: "priya", LenderOrg: org2, Units: 4000 * U, ConsentHash: "consent-1"}))
	must(t, pc.ApprovePledge(d.s.As(org1), "p-priya"))

	// A second pledge of the same units is refused.
	err := pc.CreatePledge(d.s.As(org1), models.Pledge{ID: "p-dup", PositionID: "pos-priya", BorrowerID: "priya", LenderOrg: org2, Units: 1 * U, ConsentHash: "consent-2"})
	if !errors.Is(err, access.ErrConflict) {
		t.Fatalf("double pledge: want conflict, got %v", err)
	}

	// ₹2,00,000 line, then she spends ₹1,80,000 over UPI.
	must(t, cc.CreateCreditLine(d.s.As(org2), models.CreditLine{ID: "line-priya", BorrowerID: "priya", LenderOrg: org2, PledgeIDs: []string{"p-priya"}, Sanctioned: 200_000 * rupee}))
	_, err = cc.ActivateCreditLine(d.s.As(org2), "line-priya")
	must(t, err)
	_, err = d.pay("upi-001", 180_000)
	must(t, err)

	// Fund falls 9%. No revaluation transaction is sent: the price alone re-limits the line.
	d.price(91)
	if _, err := d.pay("upi-002", 30_000); err == nil {
		t.Fatal("₹30,000 payment should be refused after the price fall")
	}
	l, err := d.pay("upi-003", 500)
	must(t, err)
	if l.Margin != models.Watch {
		t.Fatalf("after 9%% fall: want WATCH, got %s (LTV %d bps)", l.Margin, l.LTVBps)
	}

	// A further fall puts the line into margin call; every payment is refused.
	d.price(85)
	if _, err := d.pay("upi-004", 100); err == nil {
		t.Fatal("payment should be refused in margin call")
	}
	l, err = margin.Contract{}.RevalueCreditLine(d.s.As(org2), "line-priya")
	must(t, err)
	if l.Margin != models.Call || l.Available != 0 {
		t.Fatalf("want MARGIN_CALL with nothing available, got %s, available %d", l.Margin, l.Available)
	}

	// She repays ₹50,000 and the line is healthy again.
	l, err = cc.RecordRepayment(d.s.As(org1), "line-priya", 50_000*rupee)
	must(t, err)
	if l.Margin != models.Healthy {
		t.Fatalf("after repayment: want HEALTHY, got %s (LTV %d bps)", l.Margin, l.LTVBps)
	}
}

// A stale price blocks new spending but does not push the line into margin call.
func TestStalePriceBlocksSpending(t *testing.T) {
	d := newDemo(t)
	d.price(100)
	pc, cc := pledge.Contract{}, creditline.Contract{}
	must(t, pc.AttestHolding(d.s.As(org1), models.Holding{PositionID: "pos", BorrowerID: "priya", AssetID: "MF-DEMO-EQ", CustodianOrg: org1, TotalUnits: 4000 * U}))
	must(t, pc.CreatePledge(d.s.As(org1), models.Pledge{ID: "p", PositionID: "pos", BorrowerID: "priya", LenderOrg: org2, Units: 4000 * U, ConsentHash: "c"}))
	must(t, pc.ApprovePledge(d.s.As(org1), "p"))
	must(t, cc.CreateCreditLine(d.s.As(org2), models.CreditLine{ID: "line-priya", BorrowerID: "priya", LenderOrg: org2, PledgeIDs: []string{"p"}, Sanctioned: 200_000 * rupee}))
	_, err := cc.ActivateCreditLine(d.s.As(org2), "line-priya")
	must(t, err)
	_, err = d.pay("upi-1", 10_000)
	must(t, err)

	d.s.Now = d.s.Now.Add(models.MaxPriceAge + time.Hour)
	if _, err := d.pay("upi-2", 1_000); err == nil {
		t.Fatal("payment on a stale price should be refused")
	}
	l, err := margin.Contract{}.RevalueCreditLine(d.s.As(org2), "line-priya")
	must(t, err)
	if l.Margin != models.Healthy {
		t.Fatalf("stale price alone should not change margin state, got %s", l.Margin)
	}
}

// Organisations can no longer register themselves or re-label others.
func TestOrgRegistrationLocked(t *testing.T) {
	d := newDemo(t)
	if err := access.RegisterOrg(d.s.As("Intruder"), models.Org{ID: "Intruder", Type: "NETWORK_OPERATOR"}); err == nil {
		t.Fatal("unregistered caller registered itself")
	}
	if err := access.RegisterOrg(d.s.As(org2), models.Org{ID: org1, Type: "LENDER"}); err == nil {
		t.Fatal("non-operator re-labelled another organisation")
	}
	if err := access.Bootstrap(d.s.As("Intruder"), []models.Org{{ID: "Intruder", Type: "NETWORK_OPERATOR"}}); err == nil {
		t.Fatal("bootstrap ran twice")
	}
	must(t, access.RegisterOrg(d.s.As(org1), models.Org{ID: "Org3MSP", Type: "LENDER"}))
}
