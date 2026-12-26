package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type dailySeries struct {
	Instrument market.Instrument
	Rows       []market.Observation
	// Daily dividend amounts per unit. Missing keys are unknown, not zero.
	Dividends map[string]float64
	Checked   string
}
type knownSet map[string]market.Instrument
type SeriesInfo struct {
	Spec        market.Spec
	Name, Issue string
}

func (a *App) known() (knownSet, error) {
	known := knownSet{}
	if a.db == nil {
		return known, nil
	}
	err := a.db.Load("risk/known", &known)
	return known, err
}

// A cached series remains available for research after expiration, but never
// silently merge a newly listed contract that reused the trading code.
func (a *App) Universe() (map[string]SeriesInfo, error) {
	known, e := a.known()
	if e != nil {
		return nil, e
	}
	out := map[string]SeriesInfo{}
	for _, code := range market.Codes {
		out[code] = SeriesInfo{Spec: market.CurrencySpec(code), Name: code}
	}
	add := func(l market.Instrument) {
		sp, err := market.Contract(l)
		if err != nil {
			if _, ok := out[l.Code]; !ok || market.Assets[l.Code] == "" {
				out[l.Code] = SeriesInfo{Name: l.Name, Issue: err.Error()}
			} else if market.Assets[l.Code] != "" && l.Asset != "" {
				out[l.Code] = SeriesInfo{Issue: err.Error()}
			}
			return
		}
		out[l.Code] = SeriesInfo{Spec: sp, Name: l.Name}
	}
	for _, l := range known {
		add(l)
	}
	for _, l := range a.Catalogue().Items {
		add(l)
	}
	return out, nil
}
func pickSpec(universe map[string]SeriesInfo, code string) (market.Spec, error) {
	x, ok := universe[code]
	if !ok {
		return market.Spec{}, fmt.Errorf("%s · в сохранённом каталоге ISS нет такой серии", code)
	}
	if x.Issue != "" {
		return market.Spec{}, fmt.Errorf("%s · %s", code, x.Issue)
	}
	return x.Spec, nil
}
func keyFor(s market.Spec) string { return "risk/history/" + s.Code + "/" + s.Asset + "/" + s.Expiry }
func (a *App) series(s market.Spec) (dailySeries, error) {
	var h dailySeries
	err := a.db.Load(keyFor(s), &h)
	return h, err
}
func (a *App) researchData(c engine.Config, fixed bool) (market.Data, error) {
	d := market.Data{Specs: map[string]market.Spec{}}
	universe, err := a.Universe()
	if err != nil {
		return d, err
	}
	var assets []string
	var legacy market.Data
	for _, p := range c.Positions {
		s, err := pickSpec(universe, p.Code)
		if err != nil {
			return d, err
		}
		if _, ok := d.Specs[s.Code]; ok {
			return d, errors.New("повтор серии в портфеле")
		}
		assets = append(assets, s.Asset)
		if market.Assets[s.Code] != "" {
			d.Specs[s.Code] = s
			if legacy.Bars == nil {
				legacy, err = a.db.Read()
				if err != nil {
					return d, err
				}
			}
			for _, b := range legacy.Bars {
				if b.Code == s.Code {
					d.Bars = append(d.Bars, b)
				}
			}
			continue
		}
		h, err := a.series(s)
		if err != nil {
			return d, err
		}
		if len(h.Rows) == 0 {
			return d, fmt.Errorf("%s · нет сохранённой истории. Проверяем ISS автоматически", s.Code)
		}
		d.AppendSeries(s, h.Rows, fixed)
		if s.Note != "" {
			if d.Adjustments == nil {
				d.Adjustments = map[string]map[string]int64{}
			}
			adj := map[string]int64{}
			for day, v := range h.Dividends {
				if x := market.Money(&v, s.FundingScale); x != nil {
					adj[day] = *x
				}
			}
			d.Adjustments[s.Code] = adj
		}
	}
	d.Calendar = a.calendarDays()
	if c.Level != "FIX" {
		d.Rates, err = a.db.ReadRates(assets, c.From, c.To)
	}
	return d, err
}
func validSelection(d market.Data, codes map[string]bool, from, to string) ([]string, []string) {
	start, end := from, to
	var assets []string
	seen := map[string]bool{}
	for code := range codes {
		s := d.Specs[code]
		if !seen[s.Asset] {
			assets = append(assets, s.Asset)
			seen[s.Asset] = true
		}
		start = max(start, s.FirstDay)
		if end == "" || s.Expiry < end {
			end = s.Expiry
		}
	}
	counts := map[string]int{}
	for _, b := range d.Bars {
		if codes[b.Code] && b.Date >= start && b.Date <= end && b.Price != nil {
			counts[b.Date]++
		}
	}
	days := []string{}
	for day, n := range counts {
		if n == len(codes) {
			days = append(days, day)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return days, assets
}
func overlap(day, first string) string {
	t, e := time.Parse(time.DateOnly, day)
	if e != nil {
		return first
	}
	return max(first, t.AddDate(0, 0, -10).Format(time.DateOnly))
}
func mergeObservations(old, rows []market.Observation, from, to string) ([]market.Observation, error) {
	if len(rows) == 0 {
		return nil, errors.New("нет сессий RFUD")
	}
	dates := map[string]market.Observation{}
	last := ""
	for _, r := range rows {
		if !market.Date(r.Day) || r.Day < from || r.Day > to || r.Day <= last {
			return nil, errors.New("ISS вернула несовместимые даты")
		}
		dates[r.Day] = r
		last = r.Day
	}
	var merged []market.Observation
	for _, r := range old {
		if r.Day < from {
			merged = append(merged, r)
			continue
		}
		v, ok := dates[r.Day]
		if !ok || r.Price != nil && v.Price == nil || r.Funding != nil && v.Funding == nil || r.Factor() > 0 && v.Factor() == 0 {
			return nil, fmt.Errorf("неполная история за %s. Сохранена прежняя версия", r.Day)
		}
	}
	return append(merged, rows...), nil
}

func (a *App) updateSeries(ctx context.Context, s market.Spec, l market.Instrument, until string) error {
	if market.Assets[s.Code] != "" {
		legacy, err := a.db.Read()
		if err != nil {
			return err
		}
		last := ""
		for _, b := range legacy.Bars {
			if b.Code == s.Code {
				last = max(last, b.Date)
			}
		}
		start := overlap(last, market.First)
		data, err := a.source.History(ctx, s.Code, start, until)
		if err != nil {
			return err
		}
		return a.db.SaveBars(s.Code, start, until, data)
	}
	h, err := a.series(s)
	if err != nil {
		return err
	}
	if l.Code == "" {
		l = h.Instrument
	}
	src, ok := a.source.(deskSource)
	if !ok {
		return errors.New("нет соединения ISS")
	}
	to := min(s.Expiry, until)
	from := s.FirstDay
	if n := len(h.Rows); n > 0 {
		if h.Checked >= s.Expiry && s.Note == "" {
			return nil
		}
		from = overlap(h.Rows[n-1].Day, from)
	}
	if from > to {
		return errors.New("ещё нет завершённых сессий")
	}
	rows, err := src.Series(ctx, l, from, to)
	if err != nil {
		return err
	}
	h.Rows, err = mergeObservations(h.Rows, rows, from, to)
	if err != nil {
		return err
	}
	h.Instrument = l
	h.Checked = to
	var warning error
	if s.Note != "" {
		warning = a.loadDividends(ctx, s, &h)
	}
	if err = a.db.Put(keyFor(s), h); err != nil {
		return err
	}
	known, err := a.known()
	if err != nil {
		return err
	}
	known[s.Code] = l
	if err = a.db.Put("risk/known", known); err != nil {
		return err
	}
	return warning
}

// SyncSelection sends only SECIDs and calendar bounds to ISS. All portfolio
// contents, decisions and position sizes stay on this computer.
func (a *App) SyncSelection(c engine.Config, book []string, bookLevel string) (string, error) {
	if a.source == nil {
		return "", errors.New("нет подключения ISS")
	}
	if c.From != "" && !market.Date(c.From) || c.To != "" && (!market.Date(c.To) || c.From > c.To) {
		return "", errors.New("неверный период")
	}
	a.mu.Lock()
	if a.stop != nil {
		a.mu.Unlock()
		return "", errors.New("обновление уже выполняется")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stop = cancel
	a.mu.Unlock()
	defer a.wakeMonitor(false)
	defer func() { cancel(); a.mu.Lock(); a.stop = nil; a.progress = ""; a.mu.Unlock() }()
	universe, err := a.Universe()
	if err != nil {
		return "", err
	}
	catalogue := map[string]market.Instrument{}
	for _, l := range a.Catalogue().Items {
		catalogue[l.Code] = l
	}
	reg, err := a.Register()
	if err != nil {
		return "", err
	}
	var codes []string
	selected, watch, seen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(k string) {
		if !seen[k] {
			codes = append(codes, k)
			seen[k] = true
		}
	}
	for _, p := range c.Positions {
		selected[p.Code] = true
		add(p.Code)
	}
	for _, k := range book {
		watch[k] = true
		add(k)
	}
	for _, o := range reg.Operations {
		k := strings.TrimPrefix(o.Key, "forts/RFUD/")
		if sp := universe[k].Spec; sp.Code != "" && o.Day >= sp.FirstDay && o.Day <= sp.Expiry {
			add(k)
		}
	}
	var problems []string
	for i, k := range codes {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		a.note(fmt.Sprintf("История ISS · %s · %d из %d", k, i+1, len(codes)))
		s, err := pickSpec(universe, k)
		if err == nil {
			err = a.refreshSeries(ctx, s, catalogue[k], yesterday())
		}
		if err != nil {
			if strings.Contains(err.Error(), "HTTP 429") {
				return "", err
			}
			problems = append(problems, k+" · "+err.Error())
		}
	}
	need := map[string]bool{}
	for i, group := range []map[string]bool{watch, selected} {
		level, from, to := c.Level, c.From, c.To
		if i == 0 {
			level, from, to = bookLevel, "", ""
		}
		if len(group) == 0 || level == "FIX" || level == "" {
			continue
		}
		list := engine.Config{Level: "FIX"}
		for k := range group {
			list.Positions = append(list.Positions, engine.Position{Code: k})
		}
		d, err := a.researchData(list, true)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		days, assets := validSelection(d, group, from, to)
		if i == 0 && len(days) > 1 {
			days = days[:1]
		}
		dates, err := a.db.NeededRateDays(days, assets, level)
		if err != nil {
			return "", err
		}
		for _, d := range dates {
			need[d] = true
		}
	}
	dates := make([]string, 0, len(need))
	for d := range need {
		dates = append(dates, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	report := ""
	if len(dates) > 0 {
		report, err = a.loadRates(ctx, dates)
		if err != nil {
			return "", err
		}
	}
	if len(problems) > 0 {
		return "", errors.New(strings.Join(problems, " · "))
	}
	return report, nil
}
