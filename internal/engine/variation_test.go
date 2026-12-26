package engine

import (
	"strings"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

func vmPtr(x float64) *float64 { return &x }
func vmOp(day string, lots int, price float64) market.Operation {
	return market.Operation{Key: prefix + "ZZX7", Day: day, Lots: lots, Price: price}
}
func vmFixture() (market.Snapshot, []market.Observation) {
	const liveDay = "2025-04-04"
	s := market.Snapshot{Day: liveDay, Items: []market.Instrument{{
		Code: "ZZX7", Asset: "ZZ", Segment: "forts", Board: "RFUD", Key: prefix + "ZZX7",
		Date: liveDay, Expiry: "2027-11-15", FirstDay: "2025-03-31",
		Price: vmPtr(82), Step: vmPtr(1), Tick: vmPtr(900), Margin: vmPtr(10000),
	}}}
	rows := []market.Observation{
		{Day: "2025-04-01", Price: vmPtr(80), DailyStep: vmPtr(.01), DailyTick: vmPtr(8)},
		{Day: "2025-04-02", Price: vmPtr(81), Interest: vmPtr(100), OpenValue: vmPtr(6480000)},
		{Day: "2025-04-03", Price: vmPtr(80), DailyStep: vmPtr(1), DailyTick: vmPtr(850)},
	}
	return s, rows
}
func vmAccount(t *testing.T, s market.Snapshot, rows []market.Observation, dates []string, through string, ops ...market.Operation) Inventory {
	t.Helper()
	r := market.Register{Cash: 50000, Operations: ops}
	out, err := MarkLedger(r, s.Day, s)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := market.Contract(s.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	d := market.Data{Calendar: dates}
	d.AppendSeries(sp, rows, false)
	RepriceLedger(&out, r, s, through, dates, map[string][]market.Observation{sp.Code: rows})
	EnrichInventory(&out, r, d, through, s)
	return out
}

func TestRealizedVariationSurvivesNextTick(t *testing.T) {
	s, rows := vmFixture()
	ops := []market.Operation{vmOp(rows[0].Day, 1, 80), vmOp(rows[2].Day, -1, 80)}
	for _, tick := range []float64{850, 900, 1200} {
		s.Items[0].Tick = &tick
		v := vmAccount(t, s, rows, nil, rows[2].Day, ops...)
		if !v.Rows[0].VMDaily || v.Closed == nil || *v.Closed != -50 || v.Equity == nil || *v.Equity != 49950 || v.Issue != "" {
			t.Fatal(v)
		}
	}
	// Compare against a freshly opened historical model with a different
	// snapshot multiplier. Only the daily moves may affect the result.
	sp, _ := market.Contract(s.Items[0])
	d := market.Data{}
	d.AppendSeries(sp, rows, false)
	r, err := Run(d, Config{Positions: []Position{{Code: sp.Code, Lots: 1, PPM: 100000}}, Level: "FIX", Horizon: 2, Max: 2, DepositBP: 2000}, "")
	if err != nil || len(r.Entries) != 1 || r.Entries[0].PnL != -5000 {
		t.Fatal(r, err)
	}
}

func TestVMOpenPartialAndReversal(t *testing.T) {
	s, rows := vmFixture()
	open := vmOp(rows[0].Day, 2, 80)
	partial := vmOp(rows[1].Day, -1, 82)
	reversal := vmOp(rows[2].Day, -3, 79)
	cover := vmOp(rows[2].Day, 1, 78)
	for _, tt := range []struct {
		ops          []market.Operation
		qty          int
		open, closed float64
	}{
		{[]market.Operation{open}, 2, 3500, 0},
		{[]market.Operation{partial, open}, 1, 1750, 1600},
		{[]market.Operation{partial, open, reversal}, -2, -5300, 700},
		{[]market.Operation{partial, open, reversal, cover}, -1, -2650, 1550},
		{[]market.Operation{open, partial, vmOp(s.Day, -1, 81)}, 0, 0, 2450},
	} {
		v := vmAccount(t, s, rows, nil, rows[2].Day, tt.ops...)
		if v.Rows[0].Lots != tt.qty || v.Move == nil || v.Closed == nil || v.Equity == nil || *v.Move != tt.open || *v.Closed != tt.closed || *v.Equity != 50000+tt.open+tt.closed || *v.NPR1 != *v.Equity-*v.Margin || v.Rows[0].VMThrough != rows[2].Day {
			t.Fatal(tt, v)
		}
	}
}
func TestVMRejectMissingSessionOrStep(t *testing.T) {
	s, rows := vmFixture()
	for _, b := range [][]market.Observation{
		{rows[0], rows[2]},
		{rows[0], {Day: rows[1].Day, Price: vmPtr(81)}, rows[2]},
		{rows[0], rows[1], rows[1], rows[2]},
		{rows[0], rows[1]},
	} {
		v := vmAccount(t, s, b, []string{rows[1].Day}, rows[2].Day, vmOp(rows[0].Day, 1, 80))
		if v.Equity != nil || v.Move != nil || v.NPR2 != nil || v.Issue == "" || len(v.VMNotes) == 0 || v.Rows[0].VMDaily {
			t.Fatal(v)
		}
	}
	// A hole outside holding periods is irrelevant.
	v := vmAccount(t, s, rows[2:], []string{rows[1].Day}, rows[2].Day, vmOp(rows[2].Day, 1, 80))
	if v.Move == nil || *v.Move != 1800 {
		t.Fatal(v)
	}
}
func TestVMSameDayBeforeAndAfterSettlement(t *testing.T) {
	s, rows := vmFixture()
	v := vmAccount(t, s, nil, nil, rows[2].Day, vmOp(s.Day, 1, 80), vmOp(s.Day, -2, 83))
	if v.Closed == nil || *v.Closed != 2700 || v.Move == nil || *v.Move != 900 || v.Rows[0].VMThrough != "" {
		t.Fatal(v)
	}
	// A prior snapshot LAST must not override the final settlement.
	s.Day = rows[2].Day
	s.Items[0].Date = s.Day
	v = vmAccount(t, s, rows, nil, s.Day, vmOp(rows[0].Day, 1, 80))
	if v.Move == nil || *v.Move != -50 || v.Rows[0].VMPrice == nil || *v.Rows[0].VMPrice != 80 {
		t.Fatal(v)
	}
}
func TestVMCarryOnlyOnceAndIndependentCalendar(t *testing.T) {
	s, rows := vmFixture()
	s.Items[0].Expiry = "2100-01-01"
	s.Items[0].Lot = vmPtr(10)
	rows[1].Funding = vmPtr(.4)
	rows[2].Funding = vmPtr(-.1)
	v := vmAccount(t, s, rows, nil, rows[2].Day, vmOp(rows[0].Day, 1, 80), vmOp(rows[2].Day, -1, 80))
	if v.Closed == nil || *v.Closed != -50 || v.Equity == nil || *v.Equity != 49947 || *v.Carry[0].Contribution != -3 {
		t.Fatal(v)
	}
	v = vmAccount(t, s, []market.Observation{rows[0], rows[2]}, []string{rows[1].Day}, rows[2].Day, vmOp(rows[0].Day, 1, 80))
	if v.Equity != nil || v.Carry[0].Contribution != nil || !strings.Contains(v.Carry[0].Issue, rows[1].Day) {
		t.Fatal(v)
	}
}
func TestVMRejectUnexpectedFundingOnDatedSeries(t *testing.T) {
	s, rows := vmFixture()
	rows[1].Funding = vmPtr(.2)
	v := vmAccount(t, s, rows, nil, rows[2].Day, vmOp(rows[0].Day, 1, 80))
	if v.Move != nil || v.Equity != nil || !strings.Contains(v.Issue, rows[1].Day) {
		t.Fatal(v)
	}
}
func TestVMSeparateMissingOpenFromMissingRoundTrip(t *testing.T) {
	s, rows := vmFixture()
	purchase := vmOp(rows[0].Day, 1, 80)
	missing := []market.Observation{rows[0], rows[2]}
	gap := []string{rows[1].Day}
	open := vmAccount(t, s, missing, gap, rows[2].Day, purchase)
	if open.Move != nil || open.Closed == nil || *open.Closed != 0 || open.Equity != nil {
		t.Fatal(open)
	}
	closed := vmAccount(t, s, missing, gap, rows[2].Day, purchase, vmOp(rows[2].Day, -1, 80))
	if closed.Move == nil || *closed.Move != 0 || closed.Closed != nil || closed.Equity != nil {
		t.Fatal(closed)
	}
}
