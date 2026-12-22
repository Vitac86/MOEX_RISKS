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
