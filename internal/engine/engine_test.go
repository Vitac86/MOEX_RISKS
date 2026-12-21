package engine

import (
	"fmt"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func series(prices ...int64) market.Data {
	d := market.Data{}
	for i, p := range prices {
		zero := int64(0)
		d.Bars = append(d.Bars, market.Bar{Date: fmt.Sprintf("2025-04-%02d", i+1), Code: "USDRUBF", Price: &p, Funding: &zero})
	}
	return d
}
func cfg() Config {
	return Config{Positions: []Position{{"USDRUBF", 1, 150000}}, DepositBP: 2000, Level: "FIX", Horizon: 1, Max: 3}
}
func run(t *testing.T, data market.Data, c Config) Result {
	t.Helper()
	r, err := Run(data, c, "")
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range r.Curve {
		horizon := i + 1
		if c.Common {
			horizon = c.Max
		}
		if p.Second > p.First || p.First > p.Base || p.Base+p.Missing+p.Unfunded != max(0, r.Sessions-horizon) {
			t.Fatalf("invalid counts %+v", p)
		}
	}
	if len(r.Entries) != r.Curve[c.Horizon-1].Base {
		t.Fatal("wrong number of entries")
	}
	return r
}

func TestFirstPassageAndRecovery(t *testing.T) {
	c := cfg()
	c.Horizon = 3
	r := run(t, series(10000, 9300, 8000, 10500), c)
	e := r.Entries[0]
	if e.Hit1 != "2025-04-02" || e.Hit2 != "2025-04-03" || e.Min2 != -600 || r.Curve[2].Second != 1 {
		t.Fatalf("%+v", r)
	}
}
func TestStrictThresholdAndFunding(t *testing.T) {
	d := series(10000, 10000, 10000)
	d.Bars[0].Funding = nil // no charge on entry
	*d.Bars[1].Funding = 500
	*d.Bars[2].Funding = 750
	c := cfg()
	c.Horizon = 2
	r := run(t, d, c)
	e := r.Entries[0]
	if e.Hit1 != "2025-04-03" || e.Hit2 != "" || e.Min2 != 0 {
		t.Fatal(e)
	}
	*d.Bars[2].Funding = 751
	if got := run(t, d, c).Entries[0].Hit2; got != "2025-04-03" {
		t.Fatal(got)
	}
}
func TestMissingAfterHitDisqualifiesEntry(t *testing.T) {
	d := series(10000, 7000, 10000, 9000, 9000)
	d.Bars[2].Funding = nil
	c := cfg()
	r := run(t, d, c)
	if r.Curve[0].Second != 1 || r.Curve[1].Second != 0 || r.Curve[1].Missing != 2 {
		t.Fatal(r.Curve)
	}
	c.Common = true
	r = run(t, d, c)
	for _, p := range r.Curve {
		if p.Base != 0 || p.Missing != 2 {
			t.Fatal(p)
		}
	}
}
func TestJointLongShort(t *testing.T) {
	d := series(10000, 9500)
	for _, b := range series(5000, 4500).Bars {
		b.Code = "CNYRUBF"
		d.Bars = append(d.Bars, b)
	}
	*d.Bars[1].Funding = 60
	*d.Bars[3].Funding = 100
	c := cfg()
	c.DepositBP = 0
	c.Cash = 5000
	c.Positions = []Position{{"USDRUBF", 2, 150000}, {"CNYRUBF", -3, 100000}}
	r, err := Run(d, c, "2025-04-01")
	if err != nil {
		t.Fatal(err)
	}
	p := r.Path[0]
	if p.Move != 500 || p.Funding != -180 || p.Equity != 5680 || p.Margin != 4200 || p.NPR1 != 1480 {
		t.Fatal(p)
	}
	c.Cash = 4499
	if run(t, d, c).Curve[0].Unfunded != 1 {
		t.Fatal("cash limit ignored")
	}
	c.Cash = 4500
	if run(t, d, c).Curve[0].Base != 1 {
		t.Fatal("entry equality must be allowed")
	}
	d.Bars = d.Bars[:3]
	if run(t, d, c).Curve[0].Missing != 1 {
		t.Fatal("missing second leg ignored")
	}
}
func TestRateSelection(t *testing.T) {
	c := cfg()
	c.Level = "H"
	d := series(10000, 10000)
	if run(t, d, c).Curve[0].Missing != 1 {
		t.Fatal("no silent fallback to FIX")
	}
	for _, day := range []string{"2025-04-01", "2025-04-02"} {
		d.Rates = append(d.Rates, market.Rate{Date: day, Asset: "USDRUBTOM", Level: "H", Stamp: day + " 10:00:00", PPM: 150000})
	}
	d.Rates = append(d.Rates, market.Rate{Date: "2025-04-02", Asset: "USDRUBTOM", Level: "H", Stamp: "2025-04-03 00:01:00", PPM: 300000})
	if run(t, d, c).Curve[0].First != 0 {
		t.Fatal("lookahead")
	}
	d.Rates = append(d.Rates, market.Rate{Date: "2025-04-02", Asset: "USDRUBTOM", Level: "H", Stamp: "2025-04-02 18:31:00", PPM: 250000})
	if run(t, d, c).Curve[0].First != 1 {
		t.Fatal("missing same-session revision")
	}
}
func TestCommonBase(t *testing.T) {
	c := cfg()
	c.Common = true
	r := run(t, series(10000, 9700, 8600, 8300, 11000, 10000), c)
	for i, p := range r.Curve {
		if p.Base != 3 || i > 0 && (p.First < r.Curve[i-1].First || p.Second < r.Curve[i-1].Second) {
			t.Fatal(r.Curve)
		}
	}
}
func TestRejectDuplicatePosition(t *testing.T) {
	c := cfg()
	c.Positions = append(c.Positions, c.Positions[0])
	if _, err := Run(series(1, 1), c, ""); err == nil {
		t.Fatal("accepted duplicate position")
	}
}
