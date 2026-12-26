package main

import (
	"context"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"sort"
	"time"
)

type historyReceipt struct {
	Through, Checked, Series string
}

func (a *App) historyReceipt(code string) historyReceipt {
	var marker historyReceipt
	_ = a.db.Load("risk/checked/"+code, &marker)
	return marker
}
func (a *App) historyChecked(code string) string { return a.historyReceipt(code).Through }
func (a *App) calendarChecked() string           { return a.historyChecked("USDRUBF") }

// Only actual RFUD dates prove that a session occurred. No weekday inference.
func (a *App) calendarDays() []string {
	if a.db == nil {
		return nil
	}
	dates, _ := a.db.TradedDates()
	days := map[string]bool{}
	_ = a.db.Load("risk/days", &days)
	for _, d := range dates {
		days[d] = true
	}
	until := yesterday()
	dates = nil
	for d := range days {
		if d <= until && market.Date(d) {
			dates = append(dates, d)
		}
	}
	sort.Strings(dates)
	return dates
}
func (a *App) refreshSeries(ctx context.Context, s market.Spec, l market.Instrument, until string) error {
	// Keep the map of known contracts consistent when both screens and the
	// background worker need a previously unseen series at the same time.
	a.seriesMu.Lock()
	defer a.seriesMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	through := min(s.Expiry, until)
	if a.running() {
		marker := a.historyReceipt(s.Code)
		when, e := time.Parse(time.RFC3339, marker.Checked)
		if marker.Series == keyFor(s) && marker.Through == through && e == nil && time.Since(when) >= 0 && time.Since(when) < 2*time.Minute {
			return nil
		}
	}
	if err := a.updateSeries(ctx, s, l, until); err != nil {
		return err
	}
	if market.Assets[s.Code] == "" {
		h, err := a.series(s)
		if err != nil {
			return err
		}
		dates := map[string]bool{}
		if err = a.db.Load("risk/days", &dates); err != nil {
			return err
		}
		old := len(dates)
		for _, r := range h.Rows {
			dates[r.Day] = true
		}
		if len(dates) > old {
			if err = a.db.Put("risk/days", dates); err != nil {
				return err
			}
		}
	}
	return a.db.Put("risk/checked/"+s.Code, historyReceipt{through, nowStamp(), keyFor(s)})
}
