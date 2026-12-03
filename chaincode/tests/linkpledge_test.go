package tests

import (
	"testing"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/contracts/creditline"
	"github.com/pledgerail/chaincode/contracts/pledge"
	"github.com/pledgerail/chaincode/models"
)

// endorsedPledge creates and custodian-approves a pledge of units in favour of lender.
func (e *env) endorsedPledge(id, lender string, units int64) {
	pc := pledge.Contract{}
	if err := pc.CreatePledge(e.s.As("plat"), models.Pledge{ID: id, PositionID: "pos", BorrowerID: "b", LenderOrg: lender, Units: units, ConsentHash: "h"}); err != nil {
		e.t.Fatal(err)
	}
	if err := pc.ApprovePledge(e.s.As("cust"), id); err != nil {
		e.t.Fatal(err)
	}
}

func TestLinkPledgeAddsCollateralAndRaisesDrawingPower(t *testing.T) {
	e := setup(t)
	e.activeLine(1000*U, 200000_00)
	before, _ := access.GetCreditLine(e.s, "l1")
	e.endorsedPledge("p2", "lendA", 1000*U)

	l, err := creditline.Contract{}.LinkPledge(e.s.As("plat"), "l1", "p2")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.PledgeIDs) != 2 || l.TotalMV != 2*before.TotalMV || l.DrawingPower <= before.DrawingPower {
		t.Fatalf("collateral not added: before mv=%d dp=%d after pledges=%v mv=%d dp=%d", before.TotalMV, before.DrawingPower, l.PledgeIDs, l.TotalMV, l.DrawingPower)
	}
	p, _ := access.GetPledge(e.s, "p2")
	if p.LineID != "l1" {
		t.Fatalf("pledge not linked: %q", p.LineID)
	}
}

func TestLinkPledgeRules(t *testing.T) {
	e := setup(t)
	e.activeLine(1000*U, 200000_00)
	cl := creditline.Contract{}
	e.endorsedPledge("p2", "lendA", 500*U)

	if _, err := cl.LinkPledge(e.s.As("lendA"), "l1", "p2"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("non-operator caller: want unauthorized, got %v", err)
	}
	if _, err := cl.LinkPledge(e.s.As("plat"), "l1", "p1"); !is(err, access.ErrConflict) {
		t.Fatalf("pledge already on the line: want conflict, got %v", err)
	}
	if _, err := cl.LinkPledge(e.s.As("plat"), "l1", "p2"); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.LinkPledge(e.s.As("plat"), "l1", "p2"); !is(err, access.ErrConflict) {
		t.Fatalf("linking twice: want conflict, got %v", err)
	}
	e.endorsedPledge("p3", "lendB", 500*U)
	if _, err := cl.LinkPledge(e.s.As("plat"), "l1", "p3"); !is(err, access.ErrUnauthorized) {
		t.Fatalf("pledge for another lender: want unauthorized, got %v", err)
	}
	if err := (pledge.Contract{}).CreatePledge(e.s.As("plat"), models.Pledge{ID: "p4", PositionID: "pos", BorrowerID: "b", LenderOrg: "lendA", Units: 100 * U, ConsentHash: "h"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.LinkPledge(e.s.As("plat"), "l1", "p4"); !is(err, access.ErrConflict) {
		t.Fatalf("pledge not endorsed: want conflict, got %v", err)
	}
}
