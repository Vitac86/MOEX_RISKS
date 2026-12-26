package main

import (
	"context"
	"fmt"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"math"
	"strings"
	"time"
)

type WatchLine struct {
	Code, Asset, Day, Basis, QuoteTime, Stamp, IMTime, VMThrough, VMNote string
	RateStamp, RateDay, RateObserved, FundedUntil, Issue                 string
	Rate, Margin                                                         *float64
	Lots                                                                 int
	Stale                                                                bool
}
type WatchView struct {
	Lines                  []WatchLine
	Severity               int
	Stale                  bool
	Message                string
	NPR1, NPR2, ReservePct *float64
}
type RiskRow struct {
	market.RiskEvent
	Impact *float64
}
type RiskQuery struct {
	Kind, Level, Search            string
	Portfolio, ChangesOnly, Latest bool
	Before                         int64
}
type RiskPage struct {
	Items []RiskRow
	More  bool
}

func portfolioFilter(s market.Snapshot, reg market.Register, level string) (market.RiskFilter, map[string]int) {
	byCode := map[string]string{}
	for _, l := range s.Items {
		byCode[l.Code] = l.Asset
	}
	lots := map[string]int{}
	for _, op := range reg.Operations {
		lots[strings.TrimPrefix(op.Key, "forts/RFUD/")] += op.Lots
	}
	f := market.RiskFilter{Codes: []string{}, Assets: []string{}, Level: level, Limit: 5000}
	seen := map[string]bool{}
	for code, n := range lots {
		if n == 0 {
			continue
		}
		f.Codes = append(f.Codes, code)
		if asset := byCode[code]; asset != "" && !seen[asset] {
			seen[asset] = true
			f.Assets = append(f.Assets, asset)
		}
	}
	return f, lots
}
func (a *App) RiskLog(q RiskQuery) (RiskPage, error) {
	var page RiskPage
	r, err := a.Register()
	if err != nil {
		return page, err
	}
	s := a.Catalogue()
	f, lots := portfolioFilter(s, r, q.Level)
	if !q.Portfolio {
		f.Codes = nil
		f.Assets = nil
	}
	f.Kind = q.Kind
	f.Search = strings.TrimSpace(q.Search)
	f.Before = q.Before
	f.Latest = q.Latest
	f.ChangesOnly = q.ChangesOnly
	f.Limit = 51
	rows, err := a.db.RiskHistory(f)
	if err != nil {
		return page, err
	}
	if len(rows) > 50 {
		page.More = true
		rows = rows[:50]
	}
	for _, v := range rows {
		row := RiskRow{RiskEvent: v}
		// Isolate the change in per-contract IM at today's absolute position.
		// Concentration tiers are not reconstructed from MR1.
		if v.Kind == "margin" && v.Previous != nil && v.Previous.Margin != nil && v.Current.Margin != nil && lots[v.Code] != 0 {
			for _, l := range s.Items {
				if l.Code == v.Code && v.Expiry == l.Expiry && l.Asset == v.Asset {
					amount := math.Round((*v.Current.Margin-*v.Previous.Margin)*math.Abs(float64(lots[v.Code]))*100) / 100
					row.Impact = &amount
					break
				}
			}
		}
		page.Items = append(page.Items, row)
	}
	return page, nil
}

func lagged(l market.Instrument, now time.Time, minutes int) bool {
	if l.Price == nil || l.Basis != "LAST" || !market.Date(l.Date) {
		return true
	}
	snapshot, err := time.ParseInLocation(time.DateTime, l.Stamp, msk)
	if err != nil || snapshot.After(now.Add(time.Minute)) || now.Sub(snapshot) > time.Duration(minutes)*time.Minute {
		return true
	}
	// TIME has no date. Associate it with SYSTIME, including an overnight tick.
	t, err := time.ParseInLocation(time.DateTime, l.Stamp[:10]+" "+l.Clock, msk)
	if err != nil {
		return true
	}
	if t.After(snapshot) {
		t = t.AddDate(0, 0, -1)
	}
	return now.Sub(t) > time.Duration(minutes)*time.Minute || l.Date < now.In(msk).Format(time.DateOnly)
}
func evaluateWatch(in engine.Inventory, s market.Snapshot, levels []market.RiskEvent, opt WatchOptions, now time.Time) WatchView {
	w := WatchView{NPR1: in.NPR1, NPR2: in.NPR2}
	rates := map[string]market.RiskEvent{}
	for _, event := range levels {
		if event.Level == opt.Level {
			rates[event.Asset] = event
		}
	}
	m := map[string]market.Instrument{}
	for _, l := range s.Items {
		m[l.Key] = l
	}
	accrual := map[string]engine.Accrual{}
	for _, v := range in.Carry {
		accrual[v.Code] = v
	}
	for _, h := range in.Rows {
		// A stale valuation of a closed leg can still affect equity. A
		// verified weekend cutoff in the general notes is informational.
		w.Stale = w.Stale || h.VMNote != ""
		if h.Lots == 0 {
			continue
		}
		l := m[h.Key]
		rate := rates[l.Asset]
		line := WatchLine{Code: h.Code, Asset: l.Asset, Lots: h.Lots, Day: l.Date, Basis: l.Basis, QuoteTime: l.Clock, Stamp: l.Stamp, IMTime: l.IMTime, Margin: l.Margin,
			Rate: rate.Current.MR1, RateDay: rate.Date, RateStamp: rate.Stamp, RateObserved: rate.Observed,
			VMThrough: h.VMThrough, VMNote: h.VMNote, FundedUntil: accrual[h.Code].Until}
		var why []string
		if h.Issue != "" {
			why = append(why, h.Issue)
		}
		if s.Archive || l.Date != s.Day || lagged(l, now, opt.MaxAge) {
			why = append(why, "нет свежего LAST")
		}
		if !market.AvailableMargin(l.Margin) {
			why = append(why, "нет ГО")
		}
		if h.VMNote != "" && h.VMNote != h.Issue {
			why = append(why, h.VMNote)
		}
		if note := accrual[h.Code].Issue; note != "" {
			why = append(why, note)
		}
		line.Stale = len(why) > 0
		line.Issue = strings.Join(why, " · ")
		w.Stale = w.Stale || line.Stale
		w.Lines = append(w.Lines, line)
	}
	if len(w.Lines) == 0 {
		w.Message = "Нет открытых позиций"
		return w
	}
	if in.NPR1 == nil || in.NPR2 == nil || in.Margin == nil || *in.Margin <= 0 {
		w.Message = in.Issue
		if w.Message == "" {
			w.Message = "Недостаточно данных для оценки"
		}
		if w.Message != "Укажите внесённую сумму" {
			w.Stale = true
		}
		return w
	}
	pct := *in.NPR1 * 100 / *in.Margin
	w.ReservePct = &pct
	switch {
	case *in.NPR2 < 0:
		w.Severity = 2
		w.Message = "НПР2 ниже нуля"
	case *in.NPR1 < 0:
		w.Severity = 1
		w.Message = "НПР1 ниже нуля"
	case opt.Percent > 0 && pct <= opt.Percent || opt.Rubles > 0 && *in.NPR1 <= opt.Rubles:
		w.Severity = 3
		w.Message = "Запас до НПР1 ниже заданного порога или равен ему"
	default:
		w.Message = "Запас выше порогов"
	}
	return w
}

type signalState struct {
	severity int
	lost     bool
}

func (p *signalState) advance(v WatchView, notifyLoss bool) int {
	if len(v.Lines) == 0 && v.Message == "Нет открытых позиций" {
		*p = signalState{}
		return 0
	}
	if v.Stale {
		first := !p.lost
		p.lost = true
		if first && notifyLoss {
			return 4
		}
		return 0
	}
	old, lost := p.severity, p.lost
	p.severity = v.Severity
	p.lost = false
	if v.Severity != 0 && (old != v.Severity || lost) {
		return v.Severity
	}
	if v.Severity == 0 && v.NPR1 != nil && (old > 0 || lost && notifyLoss) {
		return 6
	}
	return 0
}
func (a *App) watchEvent(level int, label string) {
	opt := a.Monitor().Options
	issue := ""
	if opt.Notify {
		issue = errorText(a.Alert(level))
	}
	var events []WatchEvent
	a.editWatch(func(s *WatchState) {
		events = append([]WatchEvent{{nowStamp(), label, level}}, s.Events...)
		if len(events) > 100 {
			events = events[:100]
		}
		s.Events = events
		s.AlertIssue = issue
	})
	if e := a.db.Put("watch/events", events); e != nil {
		a.editWatch(func(s *WatchState) { s.AlertIssue = e.Error() })
	}
}
func (a *App) assessWorker(ctx context.Context, cursor int64) {
	m := &a.monitor
	var old signalState
	var previous WatchOptions
	trigger(m.assess)
	for pause(ctx, m.assess, time.Minute) {
		state := a.Monitor()
		o := state.Options
		if o != previous {
			previous = o
			old = signalState{}
		}
		r, e := a.Register()
		if e != nil {
			a.editWatch(func(s *WatchState) { s.AlertIssue = e.Error() })
			continue
		}
		snap := a.Catalogue()
		f, _ := portfolioFilter(snap, r, o.Level)
		tail, err := a.db.RiskCursor()
		var events, latest []market.RiskEvent
		if len(f.Codes) > 0 {
			if tail > cursor && o.Changes {
				f.ChangesOnly = true
				f.After = cursor
				events, err = a.db.RiskHistory(f)
			}
			f.After = 0
			f.ChangesOnly = false
			f.Latest = true
			f.Kind = "rates"
			if err == nil {
				latest, err = a.db.RiskHistory(f)
			}
		}
		var inv engine.Inventory
		if len(f.Codes) > 0 {
			inv, e = a.Holdings()
		}
		if ctx.Err() != nil {
			return
		}
		if check, ex := a.Register(); ex != nil || check.Version != r.Version || snap.Received != a.Catalogue().Received {
			trigger(m.assess)
			continue
		}
		view := evaluateWatch(inv, snap, latest, o, time.Now())
		if e != nil {
			view.Stale = true
			view.Message = e.Error()
		}
		if len(f.Codes) > 0 && (state.MarketIssue != "" || snap.Archive) {
			view.Stale = true
		}
		a.editWatch(func(s *WatchState) {
			s.View = view
			s.Evaluated = nowStamp()
			if !view.Stale && view.NPR1 != nil {
				s.LastGood = s.Evaluated
			}
			if err != nil {
				s.AlertIssue = err.Error()
			} else {
				s.Cursor = tail
			}
		})
		if err == nil {
			if len(events) > 0 {
				n := 0
				var labels []string
				for _, ev := range events {
					if ev.ID <= tail {
						n++
						if len(labels) < 3 {
							name := ev.Code
							if ev.Kind == "rates" {
								name = ev.Asset + " (" + ev.Level + ")"
							}
							labels = append(labels, name+" · "+ev.Reason)
						}
					}
				}
				if n > 0 {
					msg := strings.Join(labels, " / ")
					if n > len(labels) {
						msg += fmt.Sprintf(" и ещё %d", n-len(labels))
					}
					a.watchEvent(5, msg)
				}
			}
			cursor = tail
		}
		if level := old.advance(view, o.DataLoss); level != 0 {
			msg := view.Message
			if level == 4 {
				msg = "Оценка устарела или недоступна. Проверьте данные позиций."
			}
			if level == 6 {
				msg = "Данные доступны, запас выше порогов"
			}
			a.watchEvent(level, msg)
		}
	}
}
