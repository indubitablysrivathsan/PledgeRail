package shared

import "testing"

func TestDemoScenarioNumbers(t *testing.T) {
	units := 4000 * UnitScale
	mv := MarketValue(units, 100*PriceScale)
	if mv != 40_000_000 {
		t.Fatalf("mv=%d", mv)
	}
	mv2 := MarketValue(units, 91*PriceScale) // 9% fall
	if mv2 != 36_400_000 {
		t.Fatalf("mv2=%d", mv2)
	}
	adj := AdjustedValue(mv2, 2000)
	reg := MulDiv(mv2, 5000, 10000)
	dp := DrawingPower(adj, 20_000_000, reg)
	if dp != 18_200_000 {
		t.Fatalf("dp=%d", dp)
	}
	if AvailableCredit(dp, 18_000_000) != 200_000 {
		t.Fatal("available")
	}
	if l := LTVBps(18_000_000, mv2); l != 4945 {
		t.Fatalf("ltv=%d", l)
	}
}

func TestLTVZeroCollateral(t *testing.T) {
	if LTVBps(0, 0) != 0 || LTVBps(100, 0) != LTVCapBps {
		t.Fatal("zero collateral handling")
	}
}

func TestNextMarginHysteresis(t *testing.T) {
	p := DefaultRiskParams()
	if NextMargin(MarginHealthy, 5300, p, false) != MarginCall {
		t.Fatal("call")
	}
	if NextMargin(MarginCall, 4800, p, false) != MarginCall {
		t.Fatal("must stay in call until safe")
	}
	if NextMargin(MarginCall, 3900, p, false) != MarginHealthy {
		t.Fatal("cure")
	}
	if NextMargin(MarginCall, 5300, p, true) != MarginLiquidation {
		t.Fatal("deadline escalation")
	}
}

func TestMinLiquidation(t *testing.T) {
	p := MinLiquidationValue(18_000_000, 32_000_000, 4000)
	if p != 8_666_667 {
		t.Fatalf("p=%d", p)
	}
	if (18_000_000-p)*10000 > 4000*(32_000_000-p) {
		t.Fatal("safe LTV not restored")
	}
	if MinLiquidationValue(1, 100, 4000) != 0 {
		t.Fatal("no liquidation needed")
	}
}
