package engine

import (
	"math"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Synthetic units. Each price and funding is already in kopecks per contract.
func genericPortfolio() (market.Data, Config) {
	d := series(1, 1, 1, 1, 1, 1) // unrelated USD feed must not alter the calendar
	d.Specs = map[string]market.Spec{
		"AAZ5": {Code: "AAZ5", Asset: "ALPHA", Scale: 100, Expiry: "2025-04-04"},
		"XYZF": {Code: "XYZF", Asset: "INDEX", Scale: 250, Perpetual: true, FundingScale: 250},
	}
	c := Config{Positions: []Position{{Code: "AAZ5", Lots: 2}, {Code: "XYZF", Lots: -1}}, Level: "FULL", DepositBP: 2000, Horizon: 1, Max: 2}
	for i, b := range series(300_000_000, 300_000_000, 301_000_000, 302_000_000, 303_000_000).Bars {
		b.Code = "AAZ5"
		d.Bars = append(d.Bars, b)
		if i == 0 {
			continue
		}
		p := int64(50_000_000 + 500_000*(i-1))
		f := int64(300)
		d.Bars = append(d.Bars, market.Bar{Code: "XYZF", Date: b.Date, Price: &p, Funding: &f})
		for _, a := range []string{"ALPHA", "INDEX"} {
			rate := int64(100000)
			if a == "INDEX" {
				rate = 200000
			}
			d.Rates = append(d.Rates, market.Rate{Asset: a, Date: b.Date, Level: "H", PPM: rate, Stamp: b.Date + " 12:00:00"})
		}
	}
	return d, c
}

func TestNonFXPortfolioAndSeriesBoundaries(t *testing.T) {
	d, c := genericPortfolio()
	r, err := Run(d, c, "2025-04-02")
	if err != nil {
		t.Fatal(err)
	}
	if r.FirstDate != "2025-04-02" || r.LastDate != "2025-04-04" || r.Sessions != 3 || r.Curve[0].Base != 2 || r.Curve[1].Base != 1 || r.Rates.CategoryReady != 3 {
		t.Fatal(r)
	}
	e := r.Entries[0]
	if e.Gross != 650_000_000 || e.Capital != 130_000_000 || e.Move != 1_500_000 || e.Funding != -300 || e.PnL != 1_500_300 || r.Path[0].Margin != 70_300_000 {
		t.Fatal(e, r.Path)
	}
	if len(r.Legs) != 2 || r.Legs[0].Funding != 0 || r.Legs[1].BreakEven != 50_000_300 || r.Legs[0].PnL+r.Legs[1].PnL != e.PnL {
		t.Fatal(r.Legs)
	}
	p, err := Plan(d, c, 0, 140_600_000)
	if err != nil || p.Capital != 70_300_000 || p.Base != 2 || p.MaxPositions[0].Lots != 4 || p.MaxPositions[1].Lots != -2 {
		t.Fatal(p, err)
	}
	c.Level = "FIX"
	c.Positions[0].PPM = 1_500_000
	c.Positions[1].PPM = 5_000_000
	c.DepositBP = 100_000
	if r := run(t, d, c); r.Curve[0].Base != 2 || r.MinEntryMargin != 1_150_000_000 {
		t.Fatal(r)
	}
}

func TestNonFXNoLeakageAcrossDaysOrCodes(t *testing.T) {
	d, c := genericPortfolio()
	// One observation absent within a series' lifetime blocks both adjacent entries.
	for i, b := range d.Bars {
		if b.Date == "2025-04-03" && b.Code == "XYZF" {
			d.Bars = append(d.Bars[:i], d.Bars[i+1:]...)
			break
		}
	}
	if p := run(t, d, c).Curve[0]; p.Base != 0 || p.Missing != 2 {
		t.Fatal(p)
	}
	d, c = genericPortfolio()
	for i, b := range d.Bars {
		if b.Date == "2025-04-03" && b.Code == "XYZF" {
			d.Bars[i].Funding = nil
		}
	}
	if p := run(t, d, c).Curve[0]; p.Base != 1 || p.Missing != 1 {
		t.Fatal(p)
	}
	d, c = genericPortfolio()
	d.Rates[2].Stamp = "2025-04-04 00:00:01"
	if p := run(t, d, c).Curve[0]; p.Base != 0 || p.Missing != 2 {
		t.Fatal(p)
	}
	d, c = genericPortfolio()
	d.Bars = append(d.Bars, d.Bars[7])
	if _, err := Run(d, c, ""); err == nil {
		t.Fatal("duplicate series date accepted")
	}
	delete(d.Specs, "AAZ5")
	if _, err := Run(d, c, ""); err == nil {
		t.Fatal("unknown series accepted")
	}
}

func TestNonFXAssessmentStressAndExpiry(t *testing.T) {
	d, c := genericPortfolio()
	c.To = "2025-04-04"
	z, err := Assess(d, Book{Config: c}, nil, nil)
	if err != nil || z.Date != c.To || z.Now.Margin != 70_600_000 {
		t.Fatal(z, err)
	}
	c.DepositBP = 0
	c.Cash = 130_000_000
	book := Book{Config: c, Open: []Trade{{"AAZ5", "2025-04-02", 300_000_000}, {"XYZF", "2025-04-02", 50_000_000}}}
	if _, err := Assess(d, book, nil, nil); err == nil {
		t.Fatal("marked after expiration")
	}
	d.Bars = d.Bars[:len(d.Bars)-2] // remove both observations for April 5
	z, err = Assess(d, book, nil, []Shock{{Code: "AAZ5", PriceBP: -1000}, {Code: "XYZF", FundingBP: 10000, Days: 2}})
	if err != nil || z.Legs[0].Scale != 100 || z.Now.Move != 3_000_000 || z.Now.Funding != -600 || z.Now.PnL != 3_000_600 || z.Then.PnL != -57_398_800 {
		t.Fatal(z, err)
	}
	q := []market.Quote{{Code: "AAZ5", Date: "2025-04-05", Price: 1, PPM: 1}, {Code: "XYZF", Date: "2025-04-05", Price: 1, PPM: 1}}
	if _, err := Assess(d, book, q, nil); err == nil {
		t.Fatal("expired live valuation")
	}
}

func TestRangeChecksAndPlannerUpperBound(t *testing.T) {
	d, c := genericPortfolio()
	c.Positions = c.Positions[:1]
	c.Level = "FIX"
	c.Positions[0].PPM = 100_000
	for _, b := range d.Bars {
		if b.Code == "AAZ5" {
			*b.Price = 20_000_000_000
		}
	}
	p, err := Plan(d, c, 0, 40_000_000_000)
	if err != nil || p.MaxPositions[0].Lots != 20 {
		t.Fatal(p, err)
	}
	c.Positions[0].Lots = 1_000_000
	if _, err := Run(d, c, ""); err == nil {
		t.Fatal("unsafe notional accepted")
	}
	c.Positions[0].Lots = 2
	for _, b := range d.Bars {
		if b.Code == "AAZ5" {
			*b.Price = math.MaxInt64
		}
	}
	if _, err := Run(d, c, ""); err == nil {
		t.Fatal("unsafe multiplication accepted")
	}
	if _, err := Plan(d, c, 0, 10_000); err == nil {
		t.Fatal("unsafe planning accepted")
	}
	if _, err := Assess(d, Book{Config: c}, nil, nil); err == nil {
		t.Fatal("unsafe valuation accepted")
	}
}

func TestVariableTickUsesDailyMovesNotNotionalChange(t *testing.T) {
	// Quoted 100 -> 100 -> 90, RUB tick rises on day 2. No P&L on day 2.
	d := series(10000, 20000, 18000)
	c := cfg()
	c.Positions[0].Code = "VAR"
	c.Positions[0].PPM = 100000
	c.Horizon = 2
	for i := range d.Bars {
		d.Bars[i].Code = "VAR"
	}
	d.Specs = map[string]market.Spec{"VAR": {Code: "VAR", Asset: "OIL", Expiry: "2025-04-30", Scale: 250}}
	d.Moves = map[string]map[string]int64{"VAR": {"2025-04-02": 0, "2025-04-03": -2000}}
	d.Factors = map[string]map[string]float64{"VAR": {"2025-04-01": 100, "2025-04-02": 200, "2025-04-03": 200}}
	r, err := Run(d, c, "2025-04-01")
	if err != nil {
		t.Fatal(err)
	}
	if r.Path[0].Move != 0 || r.Path[0].Margin != 2000 || r.Path[0].NPR1 != 0 || r.Path[1].Move != -2000 || r.Entries[0].Capital != 2000 || r.Entries[0].Hit2 != "2025-04-03" {
		t.Fatal(r)
	}
	f := r.Legs[0]
	if f.Scale != 250 || f.Open != 25000 || f.Close != 22500 || f.Move != -2000 || f.PnL != -2000 || f.BreakEven != 25000 {
		t.Fatal(f)
	}
	p, err := Plan(d, c, 0, 5800)
	if err != nil || p.Capital != 2900 || p.MaxPositions[0].Lots != 2 {
		t.Fatal(p, err)
	}
	delete(d.Moves["VAR"], "2025-04-02")
	if r = run(t, d, c); r.Curve[1].Missing != 1 || r.Curve[0].Base != 1 {
		t.Fatal(r)
	}
	if _, err = Plan(d, c, 0, 100000); err == nil {
		t.Fatal("silently used notional change")
	}
	delete(d.Factors["VAR"], "2025-04-02")
	if r = run(t, d, c); r.Curve[0].Base != 0 {
		t.Fatal(r)
	}
}

func TestDividendAdjustmentsSeparateFromFunding(t *testing.T) {
	d := series(10_000, 8_000, 8_000)
	for i := range d.Bars {
		d.Bars[i].Code = "EQUITY"
		*d.Bars[i].Funding = 5
	}
	d.Specs = map[string]market.Spec{"EQUITY": {Code: "EQUITY", Asset: "STOCK", Scale: 100, Perpetual: true, FundingScale: 100}}
	d.Adjustments = map[string]map[string]int64{"EQUITY": {"2025-04-02": 1_000, "2025-04-03": 0}}
	c := cfg()
	c.Positions[0] = Position{Code: "EQUITY", Lots: 2, PPM: 150000}
	c.Horizon = 2
	r, err := Run(d, c, "2025-04-01")
	if err != nil || r.Path[0].Move != -2000 || r.Path[0].Funding != 10 || r.Path[0].NPR2 != 790 || r.Entries[0].PnL != -2020 || r.Entries[0].Hit2 != "" || r.Legs[0].BreakEven != 9_010 || r.Legs[0].Adjustment != 2000 {
		t.Fatal(r, err)
	}
	p, err := Plan(d, c, 0, 6_440)
	if err != nil || p.Capital != 3_220 || p.MaxPositions[0].Lots != 4 {
		t.Fatal(p, err)
	}
	c.Cash = 4_000
	c.DepositBP = 0
	c.Positions[0].Lots = -2
	b := Book{Config: c, Open: []Trade{{"EQUITY", "2025-04-01", 10_000}}}
	z, err := Assess(d, b, nil, []Shock{{Code: "EQUITY", PriceBP: 1000}})
	if err != nil || z.Now.PnL != 2020 || z.Then.PnL != 420 || z.Legs[0].BreakEven != 9_010 || z.Legs[0].Adjustment != -2000 {
		t.Fatal(z, err)
	}
	delete(d.Adjustments["EQUITY"], "2025-04-03")
	if _, err := Assess(d, b, nil, nil); err == nil {
		t.Fatal("accepted missing adjustment")
	}
	if _, err := Plan(d, c, 0, 10000); err == nil {
		t.Fatal("planned across missing adjustment")
	}
	if r = run(t, d, c); r.Curve[1].Missing != 1 || r.Curve[0].Base != 1 {
		t.Fatal(r)
	}
	b.Open[0] = Trade{"EQUITY", "2025-04-03", 8000}
	z, err = Assess(d, b, nil, nil)
	if err != nil || z.Now.Move != 0 || z.Now.Funding != 0 {
		t.Fatal(z, err)
	}
}

func TestPublishedFirstDayKeepsEarlyMissingObservations(t *testing.T) {
	d, c := genericPortfolio()
	s := d.Specs["XYZF"]
	s.FirstDay = "2025-04-01"
	d.Specs[s.Code] = s
	c.Level = "FIX"
	c.Positions[0].PPM = 100000
	c.Positions[1].PPM = 200000
	r := run(t, d, c)
	if r.FirstDate != "2025-04-01" || r.LastDate != "2025-04-04" || r.Curve[0].Missing != 1 || r.Curve[0].Base != 2 {
		t.Fatal(r)
	}
	s.FirstDay = "2025-04-03"
	d.Specs[s.Code] = s
	if r = run(t, d, c); r.FirstDate != "2025-04-03" || r.Curve[0].Base != 1 {
		t.Fatal(r)
	}
}

func TestDateFilterDoesNotUseNextDayOrForeignSessions(t *testing.T) {
	d, c := genericPortfolio()
	c.Level = "FIX"
	c.Positions[0].PPM = 100_000
	c.Positions[1].PPM = 200_000
	c.To = "2025-04-03"
	before := d
	before.Bars = nil
	for _, b := range d.Bars {
		if b.Code == "XYZF" && b.Date <= c.To {
			continue
		}
		before.Bars = append(before.Bars, b)
	}
	after := before
	before.Bars = nil
	for _, b := range after.Bars {
		if b.Date <= c.To {
			before.Bars = append(before.Bars, b)
		}
	}
	old, now := run(t, before, c), run(t, after, c)
	if old.Sessions != now.Sessions || old.Curve[0] != now.Curve[0] {
		t.Fatal(old, now)
	}
	c.From = "2025-04-03"
	c.To = "2025-04-04"
	c.Positions = c.Positions[:1]
	c.Positions[0].Code = "USDRUBF"
	if _, err := Run(market.Data{}, c, c.From); err == nil {
		t.Fatal("missing trade detail accepted")
	}
}
