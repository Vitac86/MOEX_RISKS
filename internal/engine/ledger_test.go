package engine

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func TestLedgerOrderPartialAndReverse(t *testing.T) {
	step, tick, last, im := 0.5, 10., 94., 100.
	const k = "forts/RFUD/TEST"
	s := market.Snapshot{Items: []market.Instrument{{Key: k, Date: "2025-01-03", Step: &step, Tick: &tick, Price: &last, Margin: &im}}}
	r := market.Register{Operations: []market.Operation{
		{Key: k, Day: "2025-01-02", Lots: 3, Price: 98},
		{Key: k, Day: "2025-01-01", Lots: 5, Price: 90},
		{Key: k, Day: "2025-01-02", Lots: -2, Price: 95},
	}}
	mark := func() Inventory {
		a, err := MarkLedger(r, "2025-01-03", s)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := mark()
	if a.Rows[0].Average != 93 || a.Rows[0].Lots != 6 || *a.Move != 120 || *a.Closed != 80 || *a.Margin != 600 {
		t.Fatal(a.Rows)
	}
	r.Operations = append(r.Operations, market.Operation{Key: k, Day: "2025-01-02", Lots: -8, Price: 97})
	a = mark()
	if a.Rows[0].Average != 97 || a.Rows[0].Lots != -2 || *a.Move != 120 || *a.Closed != 560 || *a.Margin != 200 {
		t.Fatal(a.Rows)
	}
	r.Operations = append(r.Operations, market.Operation{Key: k, Day: "2025-01-03", Lots: 2, Price: 98})
	a = mark()
	if a.OpenCount != 0 || *a.Closed != 520 || *a.Margin != 0 {
		t.Fatal(a)
	}
}
func TestNoPartialTotals(t *testing.T) {
	step, tick, last, im := 1., 10., 94., 100.
	r := market.Register{Operations: []market.Operation{{Key: "forts/RFUD/T1", Day: "2025-01-02", Lots: 1, Price: 94}, {Key: "forts/RFUD/T2", Day: "2025-01-02", Lots: -1, Price: 99}}}
	l := market.Instrument{Key: r.Operations[0].Key, Date: "2025-01-03", Step: &step, Tick: &tick, Price: &last, Margin: &im}
	s := market.Snapshot{Items: []market.Instrument{l}}
	a, e := MarkLedger(r, "2025-01-03", s)
	if e != nil || a.OpenCount != 2 || a.Move != nil || a.Margin != nil || a.Marked != 1 || *a.Rows[0].OpenRub != 0 {
		t.Fatal(a, e)
	}
	l.Key = r.Operations[1].Key
	l.Expiry = "2025-01-02"
	s.Items = append(s.Items, l)
	a, e = MarkLedger(r, "2025-01-03", s)
	if e != nil || a.Move != nil || a.Margin != nil || a.Rows[1].Issue == "" {
		t.Fatal(a, e)
	}
	s.Items[1].Expiry = ""
	s.Items[1].Date = "2025-01-01"
	a, e = MarkLedger(r, "2025-01-03", s)
	if e != nil || a.Move != nil || a.Margin != nil {
		t.Fatal(a, e)
	}
	s.Items[1].Date = "2025-01-03"
	s.Items[1].Tick = nil
	a, e = MarkLedger(r, "2025-01-03", s)
	if e != nil || a.Move != nil || *a.Margin != 200 {
		t.Fatal(a, e)
	}
}
func TestRejectInvalidTrade(t *testing.T) {
	for _, op := range []market.Operation{{Day: "2025-01-04", Key: "forts/RFUD/AB", Lots: 1}, {Day: "2025-01-01", Key: "forts/RFUD/AB", Lots: 0}, {Day: "2025-01-01", Key: "other", Lots: 1}} {
		if _, err := Apply(market.Register{Operations: []market.Operation{op}}, "2025-01-03"); err == nil {
			t.Fatal(op)
		}
	}
}

func TestCarryUsesPriorQuantity(t *testing.T) {
	d := series(10000, 10000, 10000, 10000)
	for i, b := range d.Bars {
		*b.Funding = int64(i+1) * 100
	}
	r := market.Register{Operations: []market.Operation{
		{Key: prefix + "USDRUBF", Day: "2025-04-01", Lots: 2, Price: 100},
		{Key: prefix + "USDRUBF", Day: "2025-04-02", Lots: -1, Price: 100},
		{Key: prefix + "USDRUBF", Day: "2025-04-03", Lots: -2, Price: 100},
	}}
	a := CurrencyCarry(r, d, "2025-04-04")
	if len(a) != 1 || *a[0].Contribution != -3 {
		t.Fatal(a)
	}
	d.Bars[2].Funding = nil
	if CurrencyCarry(r, d, "2025-04-04")[0].Contribution != nil {
		t.Fatal("missing funding silently accepted")
	}
	if *CurrencyCarry(r, d, "2025-04-02")[0].Contribution != -4 {
		t.Fatal("later funding used")
	}
}

func inventoryFixture() (market.Register, market.Snapshot, market.Data) {
	step, tick, p, margin := 1., 1., 110., 50.01
	const day = "2025-04-04"
	listing := func(code, end string) market.Instrument {
		return market.Instrument{
			Segment: "forts", Board: "RFUD", Key: prefix + code, Asset: code, Code: code, Date: day, Expiry: end,
			Price: &p, Step: &step, Tick: &tick, Lot: &step, Margin: &margin,
		}
	}
	s := market.Snapshot{Day: day, Items: []market.Instrument{
		listing("EF", "2100-01-01"), listing("EX", "2025-05-10"), listing("PF", "2100-01-01")}}
	r := market.Register{Cash: 1000, Operations: []market.Operation{
		{Key: prefix + "EF", Day: "2025-04-01", Lots: 2, Price: 100},
		{Key: prefix + "EF", Day: "2025-04-02", Lots: -1, Price: 106},
		{Key: prefix + "EX", Day: "2025-04-03", Lots: -2, Price: 102},
		{Key: prefix + "PF", Day: "2025-04-01", Lots: -3, Price: 105},
		{Key: prefix + "PF", Day: "2025-04-02", Lots: 3, Price: 100},
	}}
	d := market.Data{Specs: map[string]market.Spec{}, Adjustments: map[string]map[string]int64{"EF": {"2025-04-02": 500, "2025-04-03": 0}}}
	for _, l := range s.Items {
		sp, err := market.Contract(l)
		if err != nil {
			panic(err)
		}
		if !sp.Perpetual {
			continue
		}
		d.Specs[sp.Code] = sp
		for i, b := range series(10000, 10000, 10000, 10000).Bars {
			b.Code = sp.Code
			*b.Funding = []int64{9999, 100, 200, 9999}[i]
			d.Bars = append(d.Bars, b)
		}
	}
	return r, s, d
}
func TestCarryForNonCurrencyPerpetualAndClosedSeries(t *testing.T) {
	r, _, d := inventoryFixture()
	a := CurrencyCarry(r, d, "2025-04-03")
	if len(a) != 2 || a[0].Code != "EF" || a[1].Code != "PF" || *a[0].Contribution != -4 || *a[1].Contribution != 3 {
		t.Fatal(a)
	}
}

func TestIndicativeAccountCompleteAndPartial(t *testing.T) {
	r, s, d := inventoryFixture()
	mark := func(asOf string) Inventory {
		x, err := MarkLedger(r, s.Day, s)
		if err != nil {
			t.Fatal(err)
		}
		EnrichInventory(&x, r, d, asOf, s)
		return x
	}
	const yesterday = "2025-04-03"
	a := mark(yesterday)
	if a.Issue != "" || a.Equity == nil || *a.Equity != 1024 || *a.NPR1 != 873.97 || *a.NPR2 != 948.985 || *a.Carry[0].Adjustment != 10 || *a.Carry[1].Adjustment != 0 || a.Carry[0].Until != yesterday {
		t.Fatal(a)
	}
	fail := func(asOf string) Inventory {
		x := mark(asOf)
		if x.Issue == "" || x.Equity != nil || x.NPR1 != nil || x.NPR2 != nil {
			t.Fatal("partial account", x)
		}
		return x
	}
	r.Cash = 0
	fail(yesterday)
	r.Cash = 1000
	s.Items[1].Date = yesterday
	fail(yesterday)
	s.Items[1].Date = s.Day
	s.Items[1].Margin = nil
	fail(yesterday)
	s.Items[1].Margin = s.Items[0].Margin
	d.Bars[2].Funding = nil
	if x := fail(yesterday); x.Carry[0].Contribution != nil || x.Carry[0].Adjustment == nil {
		t.Fatal(x.Carry)
	}
	f := int64(200)
	d.Bars[2].Funding = &f
	delete(d.Adjustments["EF"], yesterday)
	if x := fail(yesterday); x.Carry[0].Contribution == nil || x.Carry[0].Adjustment != nil {
		t.Fatal(x.Carry)
	}
	d.Adjustments["EF"][yesterday] = 0
	d.Bars = d.Bars[:2]
	fail(yesterday)
	// Unknown series must not be silently excluded even when flat.
	s.Items = s.Items[:2]
	fail(yesterday)
}

func TestCarryPriorQuantityAtReversalAndGap(t *testing.T) {
	r, s, d := inventoryFixture()
	r.Operations = []market.Operation{{Key: prefix + "EF", Day: "2025-04-01", Lots: 1, Price: 100}, {Key: prefix + "EF", Day: "2025-04-02", Lots: -4, Price: 100}}
	a := CurrencyCarry(r, d, "2025-04-03")
	if len(a) != 1 || *a[0].Contribution != 5 || *a[0].Adjustment != 5 {
		t.Fatal(a)
	}
	d.Bars = d.Bars[:2]
	a = CurrencyCarry(r, d, "2025-04-03")
	if a[0].Contribution != nil || a[0].Issue == "" {
		t.Fatal(a)
	}
	r.Operations = []market.Operation{{Key: prefix + "EF", Day: s.Day, Lots: -1, Price: 100}}
	a = CurrencyCarry(r, d, "2025-04-03")
	if *a[0].Contribution != 0 || *a[0].Adjustment != 0 {
		t.Fatal(a)
	}
}

func TestInventoryHalfKopeckViolation(t *testing.T) {
	r, s, d := inventoryFixture()
	r.Cash = 25
	r.Operations = []market.Operation{{Key: prefix + "EX", Day: s.Day, Lots: 1, Price: 110}}
	v, err := MarkLedger(r, s.Day, s)
	if err != nil {
		t.Fatal(err)
	}
	EnrichInventory(&v, r, d, "2025-04-03", s)
	if v.NPR2 == nil || *v.NPR2 != -.005 || *v.NPR1 != -25.01 || len(v.Carry) != 0 {
		t.Fatal(v)
	}
}

func TestInventoryRejectsTradesOutsideSeriesLifetime(t *testing.T) {
	r, s, d := inventoryFixture()
	r.Operations = []market.Operation{
		{Key: prefix + "EX", Day: "2025-04-01", Lots: 1, Price: 100},
		{Key: prefix + "EX", Day: "2025-04-03", Lots: -1, Price: 102},
	}
	for _, bounds := range [][2]string{{"2025-04-02", "2025-05-01"}, {"2025-03-01", "2025-04-02"}} {
		s.Items[1].FirstDay, s.Items[1].Expiry = bounds[0], bounds[1]
		v, err := MarkLedger(r, s.Day, s)
		if err != nil {
			t.Fatal(err)
		}
		EnrichInventory(&v, r, d, "2025-04-03", s)
		if v.Equity != nil || v.Issue == "" {
			t.Errorf("reused or expired series %v produced an account: %+v", bounds, v)
		}
	}
}
