package main

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func TestDailyVariationDesk(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	ins := market.Instrument{Key: "forts/RFUD/ZZF6", Code: "ZZF6", Asset: "ZZ", Segment: "forts", Board: "RFUD", Step: val64(1), Tick: val64(850), FirstDay: "2025-10-01", Expiry: "2026-01-12", Date: "2025-12-23"}
	sp, err := market.Contract(ins)
	if err != nil {
		t.Fatal(err)
	}
	obs := []market.Observation{{Day: "2025-12-21", Price: val64(80), DailyStep: val64(1), DailyTick: val64(800)}, {Day: "2025-12-22", Price: val64(81), DailyStep: val64(1), DailyTick: val64(800)}, {Day: "2025-12-23", Price: val64(80), DailyStep: val64(1), DailyTick: val64(850)}}
	a.screen.current = market.Snapshot{Day: ins.Date, Items: []market.Instrument{ins}}
	if err := a.db.Put(keyFor(sp), dailySeries{Instrument: ins, Rows: obs, Checked: ins.Date}); err != nil {
		t.Fatal(err)
	}
	_, err = a.SaveRegister(market.Register{Cash: 500, Operations: []market.Operation{{Key: ins.Key, Day: obs[0].Day, Lots: 1, Price: 80}, {Key: ins.Key, Day: obs[2].Day, Lots: -1, Price: 80}}})
	if err != nil {
		t.Fatal(err)
	}
	z, err := a.Holdings()
	if err != nil {
		t.Fatal(err)
	}
	if z.Closed == nil || *z.Closed != -50 || z.Equity == nil || *z.Equity != 450 {
		t.Fatalf("daily estimate should be -50, got %+v", z)
	}
}
func TestDailyVariationDeskHistoryOnly(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	ins := market.Instrument{Key: "forts/RFUD/ZZF5", Code: "ZZF5", Asset: "ZZ", Segment: "forts", Board: "RFUD", Step: val64(1), Tick: val64(850), FirstDay: "2025-09-01", Expiry: "2025-10-20", Date: "2025-10-06"}
	sp, err := market.Contract(ins)
	if err != nil {
		t.Fatal(err)
	}
	obs := []market.Observation{{Day: "2025-10-06", Price: val64(80), DailyStep: val64(1), DailyTick: val64(800)}, {Day: "2025-10-07", Price: val64(81), DailyStep: val64(1), DailyTick: val64(800)}, {Day: "2025-10-08", Price: val64(80), DailyStep: val64(1), DailyTick: val64(850)}}
	a.screen.current = market.Snapshot{Day: obs[2].Day, Items: []market.Instrument{ins}}
	if err := a.db.Put(keyFor(sp), dailySeries{Instrument: ins, Rows: obs, Checked: ins.Expiry}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Put("risk/known", knownSet{ins.Code: ins}); err != nil {
		t.Fatal(err)
	}
	_, err = a.SaveRegister(market.Register{Cash: 500, Operations: []market.Operation{{Key: ins.Key, Day: obs[0].Day, Lots: 1, Price: 80}, {Key: ins.Key, Day: obs[2].Day, Lots: -1, Price: 80}}})
	if err != nil {
		t.Fatal(err)
	}
	a.screen.current = market.Snapshot{Day: "2025-10-21", Items: []market.Instrument{{Key: "forts/RFUD/XYZ", Code: "XYZ"}}}
	z, err := a.Holdings()
	if err != nil {
		t.Fatal(err)
	}
	if z.Closed == nil || *z.Closed != -50 || z.Equity == nil || *z.Equity != 450 || !z.Rows[0].VMDaily || len(a.Catalogue().Items) != 1 {
		t.Fatalf("daily estimate should be -50, got %v", z)
	}
}
