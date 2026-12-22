package main

import (
	"context"
	"errors"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/iss"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"strings"
	"testing"
	"time"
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

type controlledFeed struct {
	simulated
	started chan string
	release chan error
}

func (s *controlledFeed) Rates(ctx context.Context, day string) ([]market.Rate, error) {
	select {
	case s.started <- day:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-s.release:
		if err != nil {
			return nil, err
		}
	}
	var out []market.Rate
	for _, asset := range market.Assets {
		for _, level := range "LMHE" {
			out = append(out, market.Rate{Date: day, Asset: asset, Level: string(level), PPM: 90000, Stamp: day + " 11:00:00"})
		}
	}
	return out, nil
}

func rateApp(t *testing.T) (*App, *controlledFeed) {
	t.Helper()
	app, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Cancel(); app.db.Close() })
	var bars []market.Bar
	for _, day := range []string{"2025-04-02", "2025-04-03", "2025-04-04", "2025-04-07", "2025-04-08"} {
		bars = append(bars, market.Bar{Date: day, Code: "USDRUBF"})
	}
	if err := app.db.SaveBars("USDRUBF", "2025-04-02", "2025-04-08", bars); err != nil {
		t.Fatal(err)
	}
	s := &controlledFeed{started: make(chan string, 10), release: make(chan error, 10)}
	app.source = s
	return app, s
}
func (s *controlledFeed) startedDay(t *testing.T) string {
	t.Helper()
	select {
	case d := <-s.started:
		return d
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a request")
		return ""
	}
}
func syncAsync(a *App) <-chan error {
	done := make(chan error, 1)
	go func() { _, err := a.Sync("rates", "", ""); done <- err }()
	return done
}
func waitSync(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case e := <-done:
		return e
	case <-time.After(2 * time.Second):
		t.Fatal("sync did not stop")
		return nil
	}
}
func TestRateConcurrencyCancelAndResume(t *testing.T) {
	app, s := rateApp(t)
	done := syncAsync(app)
	for range 3 {
		s.startedDay(t)
	}
	if _, err := app.Sync("rates", "", ""); err == nil {
		t.Fatal("duplicate refresh accepted")
	}
	s.release <- nil
	s.startedDay(t)
	app.Cancel()
	if err := waitSync(t, done); err != nil {
		t.Fatal(err)
	}
	st, err := app.Status()
	if err != nil || st.Rates != 1 || app.Progress() != "" {
		t.Fatal(st, err)
	}
	for range 4 {
		s.release <- nil
	}
	if err := waitSync(t, syncAsync(app)); err != nil {
		t.Fatal(err)
	}
	if len(s.started) != 4 {
		t.Fatalf("retried completed date: %d", len(s.started))
	}
	if err := waitSync(t, syncAsync(app)); err != nil {
		t.Fatal(err)
	}
	st, err = app.Status()
	if err != nil || st.Rates != 5 || len(s.started) != 4 {
		t.Fatal(st, err)
	}
}
func TestRateLimitStopsPendingDates(t *testing.T) {
	app, s := rateApp(t)
	done := syncAsync(app)
	for range 3 {
		s.startedDay(t)
	}
	s.release <- errors.New("HTTP 429")
	err := waitSync(t, done)
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") || len(s.started) != 0 {
		t.Fatal(err)
	}
}

type quotedFeed struct{ simulated }

func (s quotedFeed) Quote(_ context.Context, code string) (market.Quote, error) {
	day := "2025-05-06"
	if code == "EURRUBF" {
		day = "2025-05-07"
	}
	return market.Quote{Code: code, Date: day, Price: 7000000, Stamp: day + " 12:05:00", TradeTime: "12:04:59"}, nil
}
func (s quotedFeed) Rates(ctx context.Context, day string) ([]market.Rate, error) {
	r, _ := s.simulated.Rates(ctx, day)
	later := r[0]
	later.Stamp = day + " 12:05:01"
	later.PPM = 200000
	return append(r, later), nil
}
func TestLatestUsesOnlyPublishedRates(t *testing.T) {
	a := App{source: quotedFeed{}}
	q, err := a.Latest([]string{"USDRUBF"}, "H")
	if err != nil || len(q) != 1 || q[0].PPM != 150000 {
		t.Fatal(q, err)
	}
	if _, err := a.Latest([]string{"CNYRUBF"}, "H"); err == nil {
		t.Fatal("missing rate")
	}
	if _, err := a.Latest([]string{"USDRUBF", "EURRUBF"}, "FIX"); err == nil {
		t.Fatal("different dates")
	}
	if _, err := a.Latest([]string{"USDRUBF", "USDRUBF"}, "FIX"); err == nil {
		t.Fatal("duplicated leg")
	}
}

type archiveFeed struct {
	simulated
	requests chan string
}

func (s archiveFeed) Rates(_ context.Context, day string) ([]market.Rate, error) {
	s.requests <- day
	if day == "2025-03-28" {
		return nil, iss.ErrNoRates
	}
	levels := []string{"H", "M", "L", "E"}
	if day < "2025-04-01" {
		levels = []string{"BASE"}
	}
	var out []market.Rate
	for _, asset := range market.Assets {
		for _, level := range levels {
			out = append(out, market.Rate{Date: day, Asset: asset, Level: level, Stamp: day + " 10:00:00", PPM: 150000})
		}
	}
	return out, nil
}

func TestFullSyncResumesAcrossGap(t *testing.T) {
	a, err := openApp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	f := archiveFeed{requests: make(chan string, 20)}
	a.source = f
	const code = "USDRUBF"
	price, zero := int64(8300000), int64(0)
	var bars []market.Bar
	for _, day := range []string{"2025-03-26", "2025-03-27", "2025-03-28", "2025-03-31", "2025-04-01", "2025-04-02"} {
		bars = append(bars, market.Bar{Date: day, Code: code, Price: &price, Funding: &zero})
	}
	if err = a.db.SaveBars(code, "2025-03-26", "2025-04-02", bars); err != nil {
		t.Fatal(err)
	}
	syncDates := func(kind, from, to string, n int) {
		t.Helper()
		if _, err := a.Sync(kind, from, to); err != nil || len(f.requests) != n {
			t.Fatal(kind, err, len(f.requests))
		}
		for range n {
			<-f.requests
		}
	}
	syncDates("rates", "", "", 2)
	syncDates("fullRates", "2025-03-31", "2025-04-01", 1)
	syncDates("fullRates", "", "", 3)
	syncDates("fullRates", "", "", 1) // retry just the missing date
	syncDates("rates", "", "", 0)
	st, err := a.Status()
	if err != nil || st.BaseRates != 3 || st.Rates != 2 {
		t.Fatal(st, err)
	}
	c := engine.Config{Level: "FULL", Positions: []engine.Position{{Code: code, Lots: 1}}, DepositBP: 2000, Max: 2, Horizon: 1}
	r, err := a.Calculate(c, "")
	if err != nil || r.Rates.BaseReady != 3 || r.Rates.CategoryReady != 2 || r.Rates.FirstGap != "2025-03-28" || r.Rates.GapCode != code || r.Curve[0].Missing != 2 || r.Curve[0].Base != 3 || r.Curve[1].Base != 1 {
		t.Fatal(r, err)
	}
}
