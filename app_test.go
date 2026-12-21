package main

import (
	"context"
	"errors"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

type simulated struct{ fail bool }

func (s simulated) History(_ context.Context, code, from, to string) ([]market.Bar, error) {
	if s.fail {
		return nil, errors.New("mock offline")
	}
	p, f := int64(7000000), int64(700)
	return []market.Bar{{Code: code, Date: "2025-05-06", Price: &p, Funding: &f}}, nil
}
func (s simulated) Rates(_ context.Context, day string) ([]market.Rate, error) {
	return []market.Rate{{Asset: "USDRUBTOM", Level: "H", Date: day, Stamp: day + " 12:00:00", PPM: 150000}}, nil
}
func TestSyncAndRecovery(t *testing.T) {
	app, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer app.db.Close()
	app.source = simulated{}
	if _, err = app.Sync("quotes", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = app.Sync("rates", "", ""); err != nil {
		t.Fatal(err)
	}
	app.source = simulated{true}
	if _, err = app.Sync("quotes", "", ""); err == nil {
		t.Fatal("expected network error")
	}
	status, err := app.Status()
	if err != nil || status.Rates != 1 || len(status.Quotes) != 3 {
		t.Fatal(status, err)
	}
	for _, x := range status.Quotes {
		if x.Count != 1 || x.Last != "2025-05-06" {
			t.Fatal(x)
		}
	}
}
