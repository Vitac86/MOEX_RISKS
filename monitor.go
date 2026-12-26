package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

var msk = time.FixedZone("MSK", 3*60*60)

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func nowStamp() string         { return stamp(time.Now()) }

type WatchOptions struct {
	Notify, Changes, DataLoss bool
	Level                     string
	Percent, Rubles           float64
	MaxAge                    int
}

func defaultWatch() WatchOptions {
	return WatchOptions{Changes: true, DataLoss: true, Level: "H", Percent: 10, MaxAge: 30}
}

type WatchState struct {
	Options                                                                                              WatchOptions
	Running, Polling                                                                                     bool
	Received, Checked, Next, MarketIssue, ArchiveIssue, LevelsIssue, StoreIssue, BackupIssue, AlertIssue string
	RatesAt, RatesDay, ArchiveAt, BackupAt, Evaluated, LastGood                                          string
	RatesCount                                                                                           int
	Cursor                                                                                               int64
	View                                                                                                 WatchView
	Events                                                                                               []WatchEvent
}
type WatchEvent struct {
	When, Text string
	Level      int
}
type monitorCore struct {
	mu                      sync.Mutex
	state                   WatchState
	cancel                  context.CancelFunc
	wg                      sync.WaitGroup
	assess, history, levels chan struct{}
}

func (a *App) running() bool {
	a.monitor.mu.Lock()
	defer a.monitor.mu.Unlock()
	return a.monitor.cancel != nil
}
func (a *App) Monitor() WatchState {
	a.monitor.mu.Lock()
	defer a.monitor.mu.Unlock()
	return a.monitor.state
}
func (a *App) editWatch(f func(*WatchState)) {
	m := &a.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	f(&m.state)
}
func (a *App) SetWatch(o WatchOptions) error {
	if !market.Category(o.Level) || o.MaxAge < 5 || o.MaxAge > 1440 || !(o.Percent >= 0 && o.Percent <= 500 && o.Rubles >= 0 && o.Rubles <= 1e12) || math.Abs(math.Round(o.Rubles*100)-o.Rubles*100) > 0.01 {
		return errors.New("проверьте пороги и категорию")
	}
	if err := a.db.Put("watch/preferences", o); err != nil {
		return err
	}
	a.editWatch(func(s *WatchState) { s.Options = o; s.AlertIssue = "" })
	a.wakeMonitor(false)
	return nil
}
func trigger(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (a *App) wakeMonitor(history bool) {
	m := &a.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	trigger(m.assess)
	if history {
		trigger(m.history)
	}
}
func (a *App) startMonitor() {
	m := &a.monitor
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.assess = make(chan struct{}, 1)
	m.history = make(chan struct{}, 1)
	m.levels = make(chan struct{}, 1)
	state := WatchState{Running: true, Options: defaultWatch(), Received: a.Catalogue().Received}
	if err := a.db.Load("watch/preferences", &state.Options); err != nil {
		state.Options = defaultWatch()
		state.AlertIssue = err.Error()
	}
	_ = a.db.Load("watch/events", &state.Events)
	state.Cursor, _ = a.db.RiskCursor()
	m.state = state
	m.mu.Unlock()
	// Timers live in the native process. Neither a hidden webview nor a lengthy
	// rate archive download should suppress portfolio checks.
	m.wg.Go(func() { a.marketWorker(ctx) })
	m.wg.Go(func() { a.levelWorker(ctx) })
	m.wg.Go(func() { a.journalWorker(ctx) })
	m.wg.Go(func() { a.assessWorker(ctx, state.Cursor) })
	m.wg.Go(func() { a.backupWorker(ctx) })
}
func (a *App) stopMonitor() {
	m := &a.monitor
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	a.Cancel()
	m.wg.Wait()
	m.mu.Lock()
	m.cancel = nil
	m.state.Running = false
	m.mu.Unlock()
}
func pause(ctx context.Context, wake <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
	case <-timer.C:
	}
	return ctx.Err() == nil
}
func errorText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
func (a *App) marketWorker(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		before := a.Catalogue()
		a.editWatch(func(s *WatchState) { s.Polling = true })
		snap, err := a.pollMarket(ctx)
		if ctx.Err() != nil {
			return
		}
		delay := time.Minute
		var saveErr error
		if err == nil {
			failures = 0
			_, saveErr = a.db.RecordMarket(snap)
		} else {
			delay *= time.Duration(min(15, 1<<min(failures, 4)))
			failures++
		}
		a.editWatch(func(s *WatchState) {
			s.Polling = false
			s.Checked = nowStamp()
			s.Next = stamp(time.Now().Add(delay))
			s.MarketIssue = errorText(err)
			if err == nil {
				s.StoreIssue = errorText(saveErr)
				s.Received = snap.Received
				if s.RatesDay != snap.Day {
					trigger(a.monitor.levels)
				}
			}
		})
		a.wakeMonitor(err == nil && (before.Day != snap.Day || before.Archive))
		if !pause(ctx, nil, delay) {
			return
		}
	}
}

type levelsFeed interface {
	RiskLevels(context.Context, string) ([]market.RiskLevel, error)
}

func (a *App) levelWorker(ctx context.Context) {
	src, ok := a.source.(levelsFeed)
	if !ok {
		a.editWatch(func(s *WatchState) { s.LevelsIssue = "Нет соединения со ставками ISS" })
		return
	}
	next := time.Minute
	for pause(ctx, a.monitor.levels, next) {
		snap := a.Catalogue()
		if !market.Date(snap.Day) || snap.Archive {
			continue
		}
		child, cancel := context.WithTimeout(ctx, 75*time.Second)
		rows, e := src.RiskLevels(child, snap.Day)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if a.Catalogue().Day != snap.Day {
			continue
		}
		observed := nowStamp()
		if e == nil {
			_, e = a.db.RecordLevels(rows, observed)
		}
		a.editWatch(func(s *WatchState) {
			s.LevelsIssue = errorText(e)
			if e == nil {
				s.RatesAt = observed
				s.RatesDay = snap.Day
				s.RatesCount = len(rows)
			}
		})
		next = 5 * time.Minute
		a.wakeMonitor(false)
		if e != nil && !pause(ctx, nil, time.Minute) {
			return
		}
	}
}
func (a *App) journalWorker(ctx context.Context) {
	// Refresh closed as well as open legs independently of the research tab.
	// Use a real RFUD series as a second source of observed trading dates.
	for pause(ctx, a.monitor.history, 3*time.Second) {
		if !pause(ctx, nil, 650*time.Millisecond) {
			return
		}
		select {
		case <-a.monitor.history:
		default:
		}
		err := a.updateJournal(ctx)
		if ctx.Err() != nil {
			return
		}
		a.editWatch(func(s *WatchState) {
			s.ArchiveIssue = errorText(err)
			if err == nil {
				s.ArchiveAt = nowStamp()
			}
		})
		a.wakeMonitor(false)
		delay := 30 * time.Minute
		if err != nil {
			delay = 5 * time.Minute
		}
		if !pause(ctx, a.monitor.history, delay) {
			return
		}
		trigger(a.monitor.history)
	}
}
func (a *App) updateJournal(ctx context.Context) error {
	if a.source == nil {
		return errors.New("нет соединения с ISS")
	}
	reg, e := a.Register()
	if e != nil {
		return e
	}
	u, e := a.Universe()
	if e != nil {
		return e
	}
	listed := map[string]market.Instrument{}
	for _, l := range a.Catalogue().Items {
		listed[l.Code] = l
	}
	seen := map[string]bool{}
	var issues []string
	codes := []string{"USDRUBF"}
	for _, o := range reg.Operations {
		codes = append(codes, strings.TrimPrefix(o.Key, "forts/RFUD/"))
	}
	until := yesterday()
	for _, k := range codes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		spec, err := pickSpec(u, k)
		if err == nil {
			err = a.refreshSeries(ctx, spec, listed[k], until)
		}
		if err != nil {
			issues = append(issues, fmt.Sprintf("%s · %s", k, err))
			if strings.Contains(err.Error(), "HTTP 429") {
				break
			}
		}
	}
	if len(issues) > 0 {
		return errors.New(strings.Join(issues, " · "))
	}
	return nil
}
func (a *App) backupWorker(ctx context.Context) {
	delay := 15 * time.Second
	for pause(ctx, nil, delay) {
		state, err := a.makeBackup(true, time.Now())
		a.editWatch(func(s *WatchState) { s.BackupIssue = errorText(err); s.BackupAt = state.Last })
		now := time.Now().In(msk)
		delay = time.Until(time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 15, 0, msk))
		if err != nil {
			delay = min(delay, 30*time.Minute)
		}
	}
}
