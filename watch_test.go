package main

import (
	"context"
	"github.com/Vitac86/MOEX_RISKS/internal/cache"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReserveAndLossAlerts(t *testing.T) {
	now := time.Date(2026, 12, 22, 11, 10, 0, 0, msk)
	l := market.Instrument{Key: "forts/RFUD/X", Code: "X", Asset: "A", Date: "2026-12-22", Stamp: "2026-12-22 11:00:00", Clock: "10:55:00", Basis: "LAST", Price: val64(80), Margin: val64(100)}
	s := market.Snapshot{Day: l.Date, Items: []market.Instrument{l}}
	v := engine.Inventory{Rows: []engine.Holding{{Code: l.Code, Key: l.Key, Lots: 1}}, Margin: val64(100), NPR1: val64(10), NPR2: val64(60)}
	opt := defaultWatch()
	var signals signalState
	check := func(expected int) {
		t.Helper()
		x := evaluateWatch(v, s, nil, opt, now)
		if got := signals.advance(x, true); got != expected {
			t.Fatalf("alert %d want %d. %+v", got, expected, x)
		}
	}
	check(3)
	check(0)
	v.NPR1 = val64(-1)
	check(1)
	check(0)
	v.NPR2 = val64(-.005)
	check(2)
	s.Items[0].Clock = "09:50:00"
	check(4)
	check(0)
	s.Items[0].Clock = l.Clock
	check(2)
	check(0)
	v.NPR1 = val64(11)
	v.NPR2 = val64(61)
	check(6)
	v.NPR1 = val64(0)
	opt.Percent = 0
	check(0)
	opt.Rubles = 20
	check(3)
	v.Rows = nil
	check(0)
}
func TestRollingBackupsAreUsable(t *testing.T) {
	a, e := openApp(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	r, e := a.SaveRegister(market.Register{Cash: 40000, Operations: []market.Operation{{Key: "forts/RFUD/USDRUBF", Day: "2025-01-10", Price: 80, Lots: 1}}})
	if e != nil {
		t.Fatal(e)
	}
	if e = a.SaveWorkspace(`{"test":true}`); e != nil {
		t.Fatal(e)
	}
	m, e := a.BackupNow()
	if e != nil {
		t.Fatal(e)
	}
	fixed := time.Date(2026, 11, 20, 10, 17, 0, 0, msk)
	for i := 0; i < 10; i++ {
		if _, e := a.makeBackup(true, fixed.AddDate(0, 0, i)); e != nil {
			t.Fatal(e)
		}
	}
	if st, e := a.makeBackup(true, fixed.AddDate(0, 0, 9)); e != nil || st.Count != 8 {
		t.Fatal(st, e)
	}
	if _, err := os.Stat(filepath.Join(m.Directory, m.Name)); err != nil {
		t.Fatal(err)
	}
	copyDB, e := cache.Open(filepath.Join(m.Directory, "auto-2026-11-29.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer copyDB.Close()
	reopened := &App{db: copyDB}
	got, e := reopened.Register()
	if e != nil || got.Version != r.Version || got.Cash != r.Cash || len(got.Operations) != 1 {
		t.Fatal(e, got)
	}
	if v, e := reopened.Workspace(); e != nil || v != `{"test":true}` {
		t.Fatal(e, v)
	}
}
func TestPortfolioFilterNetsPartialTrades(t *testing.T) {
	s := market.Snapshot{Items: []market.Instrument{{Code: "X", Asset: "GG"}, {Code: "Y", Asset: "DG"}}}
	r := market.Register{Operations: []market.Operation{{Key: "forts/RFUD/X", Lots: 10}, {Key: "forts/RFUD/X", Lots: -4}, {Key: "forts/RFUD/Y", Lots: 1}, {Key: "forts/RFUD/Y", Lots: -1}}}
	f, l := portfolioFilter(s, r, "H")
	if len(f.Codes) != 1 || f.Codes[0] != "X" || len(f.Assets) != 1 || f.Assets[0] != "GG" || l["X"] != 6 {
		t.Fatal(f, l)
	}
}

type signalSource struct{ deskMock }

func (x signalSource) RiskLevels(ctx context.Context, d string) ([]market.RiskLevel, error) {
	return []market.RiskLevel{{Date: d, Asset: "TEST", Level: "H", Stamp: d + " 10:00:00", MR1: val64(.15)}}, nil
}
func TestBackgroundWhileResearchBusy(t *testing.T) {
	a, e := openApp(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer a.db.Close()
	day := today()
	l := market.Instrument{Key: "forts/RFUD/TEST", Segment: "forts", Board: "RFUD", Code: "TEST", Asset: "TEST", Date: day, Expiry: "2090-12-01", Step: val64(1), Tick: val64(1), Price: val64(100), Margin: val64(15), IMTime: day + " 08:00:00"}
	a.source = signalSource{deskMock{data: market.Snapshot{Day: day, Received: nowStamp(), Items: []market.Instrument{l}}}}
	_, a.stop = context.WithCancel(context.Background())
	a.startMonitor()
	defer a.stopMonitor()
	timeout := time.Now().Add(3 * time.Second)
	for time.Now().Before(timeout) {
		s := a.Monitor()
		if s.RatesDay == day && s.Evaluated != "" && s.Cursor >= 2 {
			if s.MarketIssue != "" || s.LevelsIssue != "" {
				t.Fatal(s)
			}
			page, err := a.RiskLog(RiskQuery{Kind: "rates", Latest: true})
			if err != nil || len(page.Items) != 1 {
				t.Fatal(page, err)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("monitor failed to progress independently: %+v", a.Monitor())
}

func TestFreshQuotesWithConfirmedWeekend(t *testing.T) {
	now := time.Date(2026, 12, 21, 11, 8, 0, 0, msk)
	l := market.Instrument{Key: "forts/RFUD/X", Code: "X", Asset: "X", Date: "2026-12-21", Stamp: "2026-12-21 11:06:00", Clock: "11:05:00", Basis: "LAST", Price: val64(80), Margin: val64(100)}
	inv := engine.Inventory{Rows: []engine.Holding{{Key: l.Key, Code: l.Code, Lots: 1, VMDaily: true}}, Margin: val64(100), NPR1: val64(5), NPR2: val64(55), VMNotes: []string{"Выходные проверены"}}
	snap := market.Snapshot{Day: l.Date, Items: []market.Instrument{l}}
	if w := evaluateWatch(inv, snap, nil, defaultWatch(), now); w.Stale || w.Severity != 3 {
		t.Fatalf("confirmed calendar should not suppress alerts: %+v", w)
	}
	inv.Rows = append(inv.Rows, engine.Holding{Code: "OLD", VMNote: "архивная оценка"})
	if w := evaluateWatch(inv, snap, nil, defaultWatch(), now); !w.Stale {
		t.Error("unconfirmed closed P&L must suppress signals")
	}
}

func TestRiskImpactFollowsRemainingNetAndExpiry(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	d := "2025-12-18"
	ins := market.Instrument{Key: "forts/RFUD/ZX", Board: "RFUD", Code: "ZX", Asset: "ZZ", Date: d, Expiry: "2026-02-20", Margin: val64(200)}
	snap := market.Snapshot{Day: d, Received: d + "T12:00:00Z", Items: []market.Instrument{ins}}
	if _, err = a.db.RecordMarket(snap); err != nil {
		t.Fatal(err)
	}
	snap.Received = d + "T14:00:00Z"
	snap.Items[0].Margin = val64(300)
	if _, err = a.db.RecordMarket(snap); err != nil {
		t.Fatal(err)
	}
	a.screen.current = snap
	ops := []market.Operation{{Day: d, Key: ins.Key, Price: 40, Lots: -8}, {Day: d, Key: ins.Key, Price: 42, Lots: 2}}
	if _, err = a.SaveRegister(market.Register{Operations: ops}); err != nil {
		t.Fatal(err)
	}
	q := RiskQuery{Portfolio: true, Kind: "margin", ChangesOnly: true}
	page, err := a.RiskLog(q)
	if err != nil || len(page.Items) != 1 || page.Items[0].Impact == nil || *page.Items[0].Impact != 600 {
		t.Fatalf("wrong impact: %+v %v", page, err)
	}
	a.screen.current.Items[0].Expiry = "2027-02-19"
	page, err = a.RiskLog(q)
	if err != nil || len(page.Items) != 1 || page.Items[0].Impact != nil {
		t.Fatal("impact shown on a different expiry")
	}
}
