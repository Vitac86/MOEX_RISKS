package main

import (
	"context"
	"errors"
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
