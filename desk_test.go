package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type deskMock struct {
	simulated
	data   market.Snapshot
	series []market.Observation
}

func (m deskMock) Screen(context.Context, string) (market.Snapshot, error) {
	if m.fail {
		return market.Snapshot{}, errors.New("offline")
	}
	return m.data, nil
}
func (m deskMock) Series(context.Context, market.Instrument, string, string) ([]market.Observation, error) {
	if m.fail {
		return nil, errors.New("offline")
	}
	return m.series, nil
}
func TestMarketRefreshAndRestart(t *testing.T) {
	dir := t.TempDir()
	a, e := openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	const k = "forts/RFUD/TEST"
	m := deskMock{data: market.Snapshot{Day: "2025-03-02", Items: []market.Instrument{{Code: "TEST", Board: "RFUD", Key: k, Date: "2025-03-02"}}}}
	a.source = m
	if _, e = a.PollMarket(); e != nil {
		t.Fatal(e)
	}
	r := market.Register{Operations: []market.Operation{{Key: k, Day: "2025-03-02", Lots: 5, Price: 95}}, Stars: []string{k}}
	if _, e = a.SaveRegister(r); e != nil {
		t.Fatal(e)
	}
	if _, e = a.SaveRegister(r); e == nil {
		t.Fatal("stale revision accepted")
	}
	m.data.Day = "2025-03-01"
	a.source = m
	if _, e = a.PollMarket(); e == nil {
		t.Fatal("regression")
	}
	m.fail = true
	a.source = m
	if _, e = a.PollMarket(); e == nil {
		t.Fatal("offline")
	}
	a.db.Close()
	a, e = openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	if a.Catalogue().Day != "2025-03-02" {
		t.Fatal("lost cache")
	}
	r, e = a.Register()
	if e != nil || len(r.Stars) != 1 || len(r.Operations) != 1 || r.Operations[0].Lots != 5 {
		t.Fatal(r, e)
	}
	v, e := a.Holdings()
	if e != nil || v.OpenCount != 1 || v.Move != nil {
		t.Fatal(v, e)
	}
}
func TestRejectIntradayRegression(t *testing.T) {
	a, e := openApp(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	m := deskMock{data: market.Snapshot{Day: "2025-03-02", Items: []market.Instrument{{Date: "2025-03-02", Stamp: "2025-03-02 12:00:00"}}}}
	a.source = m
	if _, e = a.PollMarket(); e != nil {
		t.Fatal(e)
	}
	m.data.Items = []market.Instrument{{Date: "2025-03-02", Stamp: "2025-03-02 11:55:00"}}
	a.source = m
	if _, e = a.PollMarket(); e == nil {
		t.Fatal("older update replaced snapshot")
	}
}

func sampleBoard(n int, day string, archive bool) market.Snapshot {
	s := market.Snapshot{Day: day, Segment: "forts", Archive: archive}
	for i := 0; i < n; i++ {
		code := fmt.Sprintf("T%04d", i)
		v := float64(10 + i)
		item := market.Instrument{Code: code, Board: "RFUD", Key: "forts/RFUD/" + code, Date: day, Price: &v}
		if !archive {
			item.Tick = &v
			item.Step = &v
			item.Margin = &v
			item.Stamp = day + " 10:00:00"
		}
		s.Items = append(s.Items, item)
	}
	return s
}

func TestMarketReplacesLargerHistoricalArchive(t *testing.T) {
	dir := t.TempDir()
	a, e := openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	old := sampleBoard(1085, "2025-03-03", true)
	if e = a.db.Put("rfud", old); e != nil {
		t.Fatal(e)
	}
	if e = a.restoreDesk(""); e != nil {
		t.Fatal(e)
	}
	// Preserve a held instrument, and keep an absent series in favourites.
	r := market.Register{Operations: []market.Operation{{Key: old.Items[0].Key, Day: old.Day, Lots: 2, Price: 8}}, Stars: []string{old.Items[900].Key}, Cash: 1000}
	if _, e = a.SaveRegister(r); e != nil {
		t.Fatal(e)
	}
	m := deskMock{data: sampleBoard(521, "2025-03-04", false)}
	a.source = m
	fresh, e := a.PollMarket()
	if e != nil {
		t.Fatal(e)
	}
	if fresh.Archive || len(fresh.Items) != 521 || fresh.Items[0].Margin == nil {
		t.Fatal("did not accept current session")
	}
	m.data = sampleBoard(10, fresh.Day, false)
	a.source = m
	if _, e = a.PollMarket(); e == nil {
		t.Fatal("unexpected collapse of comparable data accepted")
	}
	if e = a.db.Close(); e != nil {
		t.Fatal(e)
	}
	a, e = openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	if s := a.Catalogue(); s.Archive || s.Day != fresh.Day || len(s.Items) != 521 {
		t.Fatal("lost verified session on restart")
	}
	reg, e := a.Register()
	if e != nil || len(reg.Stars) != 1 || reg.Stars[0] != r.Stars[0] || reg.Cash != 1000 {
		t.Fatal(reg, e)
	}
	v, e := a.Holdings()
	if e != nil || v.OpenCount != 1 || *v.Move != 4 || *v.Margin != 20 {
		t.Fatal(v, e)
	}
}

func TestMaturedSeriesKeepsClosedEstimateOnly(t *testing.T) {
	dir := t.TempDir()
	a, e := openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	k := "forts/RFUD/XZ5"
	closing := market.Instrument{Segment: "forts", Code: "XZ5", Key: k, Asset: "X", Board: "RFUD", FirstDay: "2025-09-01", Date: "2025-12-17", Expiry: "2025-12-18", Step: val64(.5), Tick: val64(2), Price: val64(100)}
	a.source = deskMock{data: market.Snapshot{Day: closing.Date, Items: []market.Instrument{closing}}}
	if _, err := a.PollMarket(); err != nil {
		t.Fatal(err)
	}
	r, e := a.SaveRegister(market.Register{Cash: 1000, Operations: []market.Operation{{Key: k, Lots: 2, Price: 110, Day: "2025-12-10"}, {Key: k, Lots: -2, Price: 100, Day: "2025-12-16"}}})
	if e != nil {
		t.Fatal(e)
	}
	a.source = deskMock{data: market.Snapshot{Day: "2025-12-19", Items: []market.Instrument{{Key: "forts/RFUD/XH6", Code: "XH6"}}}}
	if _, err := a.PollMarket(); err != nil {
		t.Fatal(err)
	}
	a.db.Close()
	a, e = openApp(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	v, err := a.Holdings()
	if err != nil || v.Closed == nil || *v.Closed != -80 || v.Equity == nil || *v.Equity != 920 || len(a.Catalogue().Items) != 1 {
		t.Fatal(err, v)
	}
	r.Operations = r.Operations[:1]
	if _, err := a.SaveRegister(r); err != nil {
		t.Fatal(err)
	}
	v, err = a.Holdings()
	if err != nil || v.Move != nil || v.Equity != nil || v.OpenCount != 1 {
		t.Fatal(err, v)
	}
}
