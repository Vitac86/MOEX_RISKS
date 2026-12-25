package main

import (
	"context"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func val64(x float64) *float64 { return &x }
func TestSelectOutrightLifecycle(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	l := market.Instrument{Segment: "forts", Board: "RFUD", Code: "MXH7", Asset: "MIX", Key: "forts/RFUD/MXH7", Step: val64(25), Tick: val64(25), Lot: val64(1), FirstDay: "2025-05-01", Expiry: "2027-12-19", Date: "2025-05-10"}
	m := deskMock{data: market.Snapshot{Day: "2025-05-10", Items: []market.Instrument{l}}, series: []market.Observation{
		{Day: "2025-05-05", Price: val64(240000), Interest: val64(5), OpenValue: val64(1200000)},
		{Day: "2025-05-06", Price: val64(230000), Interest: val64(8), OpenValue: val64(1840000)},
		{Day: "2025-05-07", Price: val64(220000), Interest: val64(7), OpenValue: val64(1540000)}}}
	a.source = m
	if _, err = a.PollMarket(); err != nil {
		t.Fatal(err)
	}
	c := engine.Config{Positions: []engine.Position{{Code: l.Code, Lots: 2, PPM: 150000}}, Level: "FIX", DepositBP: 2000, Horizon: 1, Max: 3}
	if _, err = a.SyncSelection(c, nil, "FIX"); err != nil {
		t.Fatal(err)
	}
	z, err := a.Calculate(c, "2025-05-05")
	if err != nil || z.Curve[0].Base != 2 || z.Entries[0].Capital != 9600000 || z.Entries[0].PnL != -2000000 || z.Legs[0].Scale != 100 {
		t.Fatal(z, err)
	}
	if _, err = a.Size(c, 0, 10000000); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Value(engine.Book{Config: c}, nil, nil); err != nil {
		t.Fatal(err)
	}
	m.series = m.series[:1]
	a.source = m
	if _, err = a.SyncSelection(c, nil, "FIX"); err == nil {
		t.Fatal("truncated history")
	}
	a.screen.current = market.Snapshot{}
	z, err = a.Calculate(c, "")
	if err != nil || z.Curve[0].Base != 2 {
		t.Fatal(z, err)
	}
	c.Positions[0].Code = "../MXH7"
	if _, err = a.SyncSelection(c, nil, "FIX"); err == nil {
		t.Fatal("untrusted series")
	}
}

type lookupFeed struct{ deskMock }

func (f lookupFeed) Rates(ctx context.Context, day string) ([]market.Rate, error) {
	return []market.Rate{{Asset: "BR", Level: "H", Date: day, Stamp: day + " 10:00:00", PPM: 120000}}, nil
}
func TestVariablePriceAndRate(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	l := market.Instrument{Code: "BRF7", Segment: "forts", Board: "RFUD", Asset: "BR", Step: val64(.01), Tick: val64(8.5), Expiry: "2027-01-10", Date: "2025-06-20"}
	a.screen.current = market.Snapshot{Day: l.Date, Items: []market.Instrument{l}}
	a.source = lookupFeed{deskMock{series: []market.Observation{{Day: "2025-05-05", Price: val64(80), Interest: val64(10), OpenValue: val64(640000)}, {Day: "2025-05-06", Price: val64(80), Interest: val64(10), OpenValue: val64(680000)}}}}
	c := engine.Config{Positions: []engine.Position{{Code: l.Code, Lots: -1}}, Level: "H", DepositBP: 2000, Horizon: 1, Max: 1}
	if _, err = a.SyncSelection(c, nil, "FIX"); err != nil {
		t.Fatal(err)
	}
	r, err := a.Calculate(c, "2025-05-05")
	if err != nil || len(r.Entries) != 1 || r.Entries[0].PnL != 0 || r.Entries[0].Capital != 1280000 || r.Path[0].Margin != 816000 {
		t.Fatal(err, r)
	}
}

func TestChangedOrBrokenSpecDoesNotReuseSavedTerms(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	saved := market.Instrument{Code: "MXH7", Asset: "MIX", Board: "RFUD", Segment: "forts", Step: val64(25), Tick: val64(25), Expiry: "2027-03-18"}
	if err := a.db.Put("risk/known", knownSet{saved.Code: saved}); err != nil {
		t.Fatal(err)
	}
	live := saved
	live.Expiry = "2037-03-18"
	live.Tick = nil
	a.screen.current = market.Snapshot{Day: "2036-11-01", Items: []market.Instrument{live}}
	u, err := a.Universe()
	if err != nil || u[saved.Code].Issue == "" || u[saved.Code].Spec.Scale != 0 {
		t.Fatal("использована устаревшая спецификация", err, u)
	}
	a.screen.current = market.Snapshot{}
	u, err = a.Universe()
	if err != nil || u[saved.Code].Spec.Scale != 100 {
		t.Fatal("прежняя серия для исследования недоступна", err, u)
	}
}
