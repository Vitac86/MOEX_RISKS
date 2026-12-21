package engine

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func TestExitBeforeRecovery(t *testing.T) {
	c := cfg()
	c.Horizon = 3
	d := series(10000, 9300, 8000, 10500)
	*d.Bars[2].Funding = 10
	r, err := Run(d, c, "2025-04-01")
	if err != nil {
		t.Fatal(err)
	}
	e := r.Entries[0]
	if e.ExitDay != 2 || e.Exit != e.Hit2 || e.PnL != -2010 || e.Funding != 10 || e.Move != -2000 || e.Gross != 10000 || e.Return != -100.5 || e.ExitNPR2 != -610 || r.Stats.Events != 1 || r.Stats.Unique != 1 || r.Legs[0].Close != 8000 {
		t.Fatal(e, r.Stats)
	}
}
func TestPriceDependentDepositAndCarryLoss(t *testing.T) {
	c := cfg()
	d := series(8300000, 8300100, 9000000, 9000000)
	*d.Bars[1].Funding = 150
	r := run(t, d, c)
	if r.Entries[0].Capital != 1660000 || r.Entries[2].Capital != 1800000 || r.Stats.Eroded != 1 || r.Stats.Events != 0 || r.Stats.Wins != 1 || r.Entries[0].PnL != -50 {
		t.Fatal(r.Entries, r.Stats)
	}
}
func TestPlanKeepsFullBase(t *testing.T) {
	c := cfg()
	d := series(10000, 8000, 10000)
	p, err := Plan(d, c, 0, 5200)
	if err != nil {
		t.Fatal(err)
	}
	if p.Capital != 2600 || p.Base != 2 || p.MaxPositions[0].Lots != 2 || p.Hits != 0 {
		t.Fatal(p)
	}
	p, err = Plan(d, c, 5000, 2999)
	if err != nil || p.Capital != 1500 || p.Hits != 1 || p.MaxPositions[0].Lots != 1 {
		t.Fatal(p, err)
	}
	d.Bars[1].Funding = nil
	p, err = Plan(d, c, 0, 1199)
	if err != nil || p.Base != 1 || p.MaxPositions[0].Lots != 0 || p.Capital != 1200 {
		t.Fatal(p, err)
	}
}
func TestMixedBasketSizing(t *testing.T) {
	d := series(10000, 10000)
	for _, b := range series(5000, 5000).Bars {
		b.Code = "CNYRUBF"
		d.Bars = append(d.Bars, b)
	}
	c := cfg()
	c.Positions = []Position{{"USDRUBF", 4, 150000}, {"CNYRUBF", -2, 100000}}
	p, err := Plan(d, c, 0, 10500)
	if err != nil || p.Capital != 7000 || p.MaxPositions[0].Lots != 6 || p.MaxPositions[1].Lots != -3 {
		t.Fatal(p, err)
	}
}
func TestNoMissingRatesInPlan(t *testing.T) {
	c := cfg()
	c.Level = "H"
	d := series(10000, 9000)
	d.Rates = []market.Rate{{Date: "2025-04-01", Asset: "USDRUBTOM", Level: "H", Stamp: "2025-04-01 10:00:00", PPM: 150000}}
	if _, err := Plan(d, c, 0, 1); err == nil {
		t.Fatal("missing rate accepted")
	}
}

// Compare the planner against a replay, including the kopeck below the cutoff.
func TestSizingAndReplayAgree(t *testing.T) {
	d := series(10000, 8700, 7600, 10900, 9000, 7400, 7600, 9300)
	for i := range d.Bars {
		*d.Bars[i].Funding = int64(20*i - 40)
	}
	d.Bars[2].Funding = nil
	for _, common := range []bool{false, true} {
		for _, target := range []int{0, 2500, 5000, 10000} {
			c := cfg()
			c.Horizon = 2
			c.Common = common
			s, err := Plan(d, c, target, 7200)
			if err != nil {
				t.Fatal(err)
			}
			c.DepositBP = 0
			c.Cash = s.Capital
			p := run(t, d, c).Curve[1]
			if p.Base != s.Base || p.Second != s.Hits || p.Second > s.Allowed || p.Missing != s.Missing {
				t.Fatal(p, s)
			}
			c.Cash--
			p = run(t, d, c).Curve[1]
			if p.Base == s.Base && p.Second <= s.Allowed {
				t.Fatal("not minimal", p, s)
			}
			c.Cash = s.Budget
			c.Positions = s.MaxPositions
			p = run(t, d, c).Curve[1]
			if p.Base != s.Base || p.Second > s.Allowed {
				t.Fatal("unsafe size", p, s)
			}
			c.Positions[0].Lots++
			p = run(t, d, c).Curve[1]
			if p.Base == s.Base && p.Second <= s.Allowed {
				t.Fatal("not maximal", p, s)
			}
		}
	}
}
