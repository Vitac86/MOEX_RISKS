package engine

import (
	"fmt"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
	"time"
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

func TestLargeLotsAndScaling(t *testing.T) {
	d := series(10_000_000, 9_000_000, 8_000_000, 11_000_000)
	*d.Bars[1].Funding = 1000
	for _, dir := range []int{1, -1} {
		c := cfg()
		c.Positions[0].Lots = dir
		want := run(t, d, c)
		for _, size := range []int{1_001, 25_000, 1_000_000} {
			c.Positions[0].Lots = dir * size
			got := run(t, d, c)
			for i, p := range want.Curve {
				if got.Curve[i] != p {
					t.Fatalf("size %d: %+v vs %+v", size, p, got.Curve[i])
				}
			}
			for i, e := range got.Entries {
				if e.Capital != int64(size)*want.Entries[i].Capital || e.Min1 != int64(size)*want.Entries[i].Min1 || e.Min2 != int64(size)*want.Entries[i].Min2 {
					t.Fatalf("scaling: %+v", e)
				}
			}
		}
	}
	for _, qty := range []int{0, 1_000_001, -1_000_001} {
		c := cfg()
		c.Positions[0].Lots = qty
		if _, err := Run(d, c, ""); err == nil {
			t.Fatalf("invalid quantity %d", qty)
		}
	}
}

func TestLargePortfolioArithmetic(t *testing.T) {
	c := cfg()
	c.Positions = nil
	c.DepositBP = 100_000
	c.Level = "H"
	var d market.Data
	for _, code := range market.Codes {
		c.Positions = append(c.Positions, Position{Code: code, Lots: 1_000_000})
		for _, bar := range series(100_000_000, 100_000_000).Bars {
			bar.Code = code
			d.Bars = append(d.Bars, bar)
			d.Rates = append(d.Rates, market.Rate{Date: bar.Date, Level: "H", Asset: market.Assets[code], Stamp: bar.Date + " 12:00:00", PPM: 5_000_000})
		}
	}
	r := run(t, d, c)
	if len(r.Entries) != 1 || r.Entries[0].Capital != 3_000_000_000_000_000 || r.Entries[0].Min1 != 1_500_000_000_000_000 {
		t.Fatal(r)
	}
}

func TestCurveCountsAllHitsOnceAndBaseCanShrink(t *testing.T) {
	d := series(10000, 10000, 10000, 7000)
	c := cfg()
	r := run(t, d, c)
	if r.Curve[0].Base != 3 || r.Curve[0].Second != 1 || r.Curve[1].Base != 2 || r.Curve[1].Second != 1 {
		t.Fatal(r.Curve)
	}
	c.Common = true
	r = run(t, d, c)
	if r.Curve[0].Base != 1 || r.Curve[1].Second != 0 || r.Curve[2].Second != 1 {
		t.Fatal(r.Curve)
	}
}

func TestEntryMarginRangeUsesCompleteCandidates(t *testing.T) {
	c := cfg()
	c.Horizon = 2
	c.DepositBP = 0
	c.Cash = 1200
	d := series(10000, 20000, 5000, 17000, 1000)
	r := run(t, d, c)
	if r.MinEntryMargin != 750 || r.MaxEntryMargin != 3000 || r.Curve[1].Unfunded != 2 || r.Curve[1].Base != 1 {
		t.Fatal(r)
	}
	c.Cash = 500
	c.Common = true
	r = run(t, d, c)
	if r.MinEntryMargin != 1500 || r.MaxEntryMargin != 3000 || r.Curve[1].Unfunded != 2 || r.Curve[1].Base != 0 {
		t.Fatal(r)
	}
	d.Bars[4].Funding = nil
	r = run(t, d, c)
	if r.MinEntryMargin != 1500 || r.MaxEntryMargin != 1500 || r.Curve[1].Missing != 1 {
		t.Fatal(r)
	}
}
func TestRoundShare(t *testing.T) {
	for _, v := range []int64{0, 3, 9900, 99_999_999, 1_000_001, 100_000_005} {
		for _, f := range []int64{1, 150000, 999999, 5000000} {
			const d = 1_000_000
			if roundedShare(v, f, d) != (v*f+d/2)/d {
				t.Fatal(v, f)
			}
		}
	}
}

// The day after the selected horizon must not leak into its table or journal.
func TestOneEntryPerDateAndInclusiveHorizon(t *testing.T) {
	c := cfg()
	c.Horizon, c.Max = 54, 55
	d := market.Data{}
	start := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i <= 55; i++ {
		price, funding := int64(10000), int64(0)
		if i >= 2 && i <= 6 {
			price = 9300
		}
		if i == 55 {
			price = 8000
		}
		d.Bars = append(d.Bars, market.Bar{Date: start.AddDate(0, 0, i).Format(time.DateOnly), Code: "USDRUBF", Price: &price, Funding: &funding})
	}
	r, err := Run(d, c, d.Bars[0].Date)
	if err != nil {
		t.Fatal(err)
	}
	if r.Curve[53].Base != 2 || r.Curve[53].First != 2 || r.Curve[53].Second != 1 || r.Curve[54].Base != 1 || r.Curve[54].Second != 1 {
		t.Fatal(r.Curve[53:])
	}
	if len(r.Entries) != 2 || len(r.Path) != 54 || r.Entries[0].End != d.Bars[54].Date || r.Entries[0].Hit1 != d.Bars[2].Date || r.Entries[0].Hit2 != "" || r.Entries[1].Hit2 != d.Bars[55].Date {
		t.Fatal(r.Entries)
	}
}

func TestFullHistorySwitchesSourceInsideTrade(t *testing.T) {
	c := cfg()
	c.Level, c.Horizon = "FULL", 3
	d := series(10000, 10000, 9000, 10000)
	dates := []string{"2025-03-28", "2025-03-31", "2025-04-01", "2025-04-02"}
	for i, day := range dates {
		d.Bars[i].Date = day
		for _, level := range []string{"BASE", "H"} {
			ppm := int64(900000) // wrong source would disqualify or close this trade
			if (i < 2) == (level == "BASE") {
				ppm = []int64{100000, 120000, 200000, 150000}[i]
			}
			d.Rates = append(d.Rates, market.Rate{Date: day, Asset: "USDRUBTOM", Level: level, Stamp: day + " 10:00:00", PPM: ppm})
		}
	}
	*d.Bars[0].Funding = 980
	*d.Bars[1].Funding = 50
	*d.Bars[2].Funding = 51
	r, err := Run(d, c, dates[0])
	if err != nil || len(r.Entries) != 1 || len(r.Path) != 3 {
		t.Fatal(r, err)
	}
	e := r.Entries[0]
	if r.MinEntryMargin != 1000 || r.Path[0].Margin != 1200 || r.Path[1].Margin != 1800 || e.ExitDay != 2 || e.Funding != 101 || e.ExitNPR2 != -1 {
		t.Fatal(e, r.Path)
	}
	if p, err := Plan(d, c, 0, 5000); err != nil || p.Base != 1 || p.Capital != 2001 {
		t.Fatal(p, err)
	}
	if RateAt(d.Rates, "USDRUBF", "FULL", dates[1], dates[1]+" 12:00:00") != 120000 || RateAt(d.Rates, "USDRUBF", "FULL", dates[2], dates[2]+" 12:00:00") != 200000 {
		t.Fatal("valuation disagrees with replay")
	}
	c.Level = "H"
	if r := run(t, d, c); r.Sessions != 2 || r.FirstDate != dates[2] {
		t.Fatal(r)
	}
	c.Level = "FULL"
	for _, i := range []int{2, 5} {
		original := d.Rates[i].Stamp
		d.Rates[i].Stamp = "2025-04-03 00:01:00"
		if r := run(t, d, c); r.Curve[2].Missing != 1 || r.Curve[2].Base != 0 {
			t.Fatal("fallback or lookahead", r.Curve)
		}
		d.Rates[i].Stamp = original
	}
}

func TestFullHistorySample(t *testing.T) {
	c := cfg()
	c.Horizon, c.Max = 102, 500
	var d market.Data
	boundary, _ := time.Parse(time.DateOnly, "2025-04-01")
	price, zero := int64(8300000), int64(0)
	for i := -591; i < 439; i++ {
		date := boundary.AddDate(0, 0, i).Format(time.DateOnly)
		level := "BASE"
		if i >= 0 {
			level = "H"
		}
		d.Bars = append(d.Bars, market.Bar{Date: date, Code: "USDRUBF", Price: &price, Funding: &zero})
		d.Rates = append(d.Rates, market.Rate{Date: date, Asset: "USDRUBTOM", Level: level, Stamp: date + " 12:00:00", PPM: 150000})
	}
	c.Level = "H"
	if got := run(t, d, c).Curve[101].Base; got != 337 {
		t.Fatal(got)
	}
	c.Level = "FULL"
	if got := run(t, d, c).Curve[101].Base; got != 928 {
		t.Fatal(got)
	}
	c.Common = true
	if got := run(t, d, c).Curve[101].Base; got != 530 {
		t.Fatal(got)
	}
}
