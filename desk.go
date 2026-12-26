package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/iss"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type deskSource interface {
	Screen(context.Context, string) (market.Snapshot, error)
	Series(context.Context, market.Instrument, string, string) ([]market.Observation, error)
}
type overviewCache struct {
	sync.RWMutex
	current    market.Snapshot
	refreshing bool
}

func (a *App) restoreDesk(seed string) error {
	if err := a.db.Load("rfud", &a.screen.current); err != nil {
		return err
	}
	if len(a.screen.current.Items) > 0 || seed == "" {
		return nil
	}
	path := filepath.Join(filepath.Dir(seed), "RFUD.history.json")
	if st, err := os.Stat(path); err != nil || st.Size() > 16<<20 {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data, err := iss.Archive(raw)
	if err != nil {
		return err
	}
	if err = a.db.Put("rfud", data); err != nil {
		return err
	}
	a.screen.current = data
	return nil
}
func (a *App) Catalogue() market.Snapshot {
	a.screen.RLock()
	defer a.screen.RUnlock()
	return a.screen.current
}
func latestStamp(s market.Snapshot) string {
	var stamp string
	for _, l := range s.Items {
		if l.Date == s.Day {
			stamp = max(stamp, l.Stamp)
		}
	}
	return stamp
}

func (a *App) PollMarket() (market.Snapshot, error) {
	return a.pollMarket(context.Background())
}
func (a *App) pollMarket(parent context.Context) (market.Snapshot, error) {
	var empty market.Snapshot
	source, ok := a.source.(deskSource)
	if !ok {
		return empty, errors.New("нет соединения ISS")
	}
	a.screen.Lock()
	if a.screen.refreshing {
		a.screen.Unlock()
		return empty, errors.New("справочник уже обновляется")
	}
	a.screen.refreshing = true
	previous := a.screen.current
	a.screen.Unlock()
	defer func() { a.screen.Lock(); a.screen.refreshing = false; a.screen.Unlock() }()
	ctx, cancel := context.WithTimeout(parent, 55*time.Second)
	defer cancel()
	data, err := source.Screen(ctx, "forts")
	if err != nil {
		return empty, err
	}
	if data.Archive || !market.Date(data.Day) || data.Day < previous.Day || data.Day == previous.Day && latestStamp(data) < latestStamp(previous) || len(data.Items) == 0 {
		return empty, errors.New("ISS вернула более ранний или пустой снимок")
	}
	// End-of-day history can include spreads, clearing codes and expired
	// contracts. Only two current snapshots of one session are comparable.
	sameSession := !previous.Archive && previous.Day == data.Day
	if sameSession && len(previous.Items) > 50 && len(data.Items)*2 < len(previous.Items) {
		return empty, fmt.Errorf("в течение одной торговой даты ISS вернула только %d из прежних %d кодов RFUD. Сохранён предыдущий снимок", len(data.Items), len(previous.Items))
	}
	if err = a.rememberTerms(previous, data); err != nil {
		return empty, err
	}
	if err = a.db.Put("rfud", data); err != nil {
		return empty, err
	}
	a.screen.Lock()
	a.screen.current = data
	a.screen.Unlock()
	return data, nil
}
func today() string { return time.Now().In(time.FixedZone("MSK", 3*3600)).Format(time.DateOnly) }
func (a *App) Register() (market.Register, error) {
	var r market.Register
	err := a.db.Load("positions", &r)
	return r, err
}
func (a *App) SaveRegister(r market.Register) (market.Register, error) {
	current, err := a.Register()
	if err != nil {
		return market.Register{}, err
	}
	if r.Version != current.Version {
		return market.Register{}, errors.New("портфель изменился. Откройте приложение заново")
	}
	snap := a.Catalogue()
	if _, err = engine.Apply(r, max(today(), snap.Day)); err != nil {
		return market.Register{}, err
	}
	allowed := map[string]bool{}
	for _, l := range snap.Items {
		allowed[l.Key] = true
	}
	for _, o := range current.Operations {
		allowed[o.Key] = true
	}
	for _, k := range current.Stars {
		allowed[k] = true
	}
	for k := range market.Assets {
		allowed["forts/RFUD/"+k] = true
	}
	for _, o := range r.Operations {
		if !allowed[o.Key] {
			return market.Register{}, errors.New("нет такой серии в ISS")
		}
	}
	for _, k := range r.Stars {
		if !allowed[k] {
			return market.Register{}, errors.New("серия не найдена в ISS")
		}
	}
	saved, err := a.db.Record(r)
	if err == nil {
		a.wakeMonitor(true)
	}
	return saved, err
}
func (a *App) Holdings() (engine.Inventory, error) {
	reg, err := a.Register()
	if err != nil {
		return engine.Inventory{}, err
	}
	s, archived, err := a.closedTerms(a.Catalogue(), reg)
	if err != nil {
		return engine.Inventory{}, err
	}
	v, err := engine.MarkLedger(reg, max(today(), s.Day), s)
	if err != nil || len(v.Rows) == 0 {
		return v, err
	}
	data, err := a.db.Read()
	if err != nil {
		return v, err
	}
	data.Calendar = a.calendarDays()
	data.Specs = map[string]market.Spec{}
	data.Adjustments = map[string]map[string]int64{}
	live := map[string]market.Instrument{}
	for _, l := range s.Items {
		live[l.Key] = l
	}

	// Reconstruct the initial trio's unscaled quotes from their exact 1,000
	// RUB-per-point storage. All other contracts use their original raw rows.
	history := map[string][]market.Observation{}
	for _, b := range data.Bars {
		row := market.Observation{Day: b.Date}
		if b.Price != nil {
			p := float64(*b.Price) / market.CurrencySpec(b.Code).Scale
			row.Price = &p
		}
		history[b.Code] = append(history[b.Code], row)
	}
	cutoff := yesterday()
	asOf := min(cutoff, s.Day)
	// A Friday balance may be current on Monday. Only shorten an otherwise
	// missing weekend tail after the anchor and portfolio feeds were checked.
	weekend := false
	if s.Day > cutoff && len(data.Calendar) > 0 {
		last := data.Calendar[len(data.Calendar)-1]
		if t, e := time.Parse(time.DateOnly, cutoff); e == nil && last < cutoff && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday) {
			days := 1
			if t.Weekday() == time.Sunday {
				days = 2
			}
			friday := t.AddDate(0, 0, -days).Format(time.DateOnly)
			weekend = last >= friday && a.calendarChecked() >= cutoff
		}
	}
	var known knownSet
	recovered := false
	for _, leg := range v.Rows {
		l, listed := live[leg.Key]
		if !listed && leg.Lots == 0 && !s.Archive {
			// The app may have been offline at expiry. Restore a closed series
			// only from its own identified, dated history, never as a live quote.
			if known == nil {
				known, err = a.known()
				if err != nil {
					return v, err
				}
			}
			l = known[leg.Code]
			if l.Key != leg.Key || l.FirstDay == "" || l.Expiry >= s.Day || l.Expiry < leg.LastDay {
				continue
			}
		}
		sp, e := market.Contract(l)
		if e != nil {
			continue
		}
		if weekend && (leg.Lots != 0 || leg.LastDay > data.Calendar[len(data.Calendar)-1]) && a.historyChecked(leg.Code) < cutoff {
			weekend = false
		}
		data.Specs[leg.Code] = sp
		if market.Assets[leg.Code] != "" {
			continue
		}
		h, err := a.series(sp)
		if err != nil {
			return v, err
		}
		if !listed && len(h.Rows) > 0 && !sp.Perpetual {
			if !recovered {
				s.Items = s.Items[:len(s.Items):len(s.Items)]
			}
			s.Items = append(s.Items, l)
			recovered = true
		}
		history[leg.Code] = h.Rows
		if !sp.Perpetual {
			continue
		}
		// This copy is only used for funding and dividends. Daily VM gets raw
		// prices above and never borrows today's point multiplier for older dates.
		data.AppendSeries(sp, h.Rows, true)
		if sp.Note != "" {
			adj := map[string]int64{}
			for day, div := range h.Dividends {
				if x := market.Money(&div, sp.FundingScale); x != nil {
					adj[day] = *x
				}
			}
			data.Adjustments[leg.Code] = adj
		}
	}
	if recovered {
		v, err = engine.MarkLedger(reg, max(today(), s.Day), s)
		if err != nil {
			return v, err
		}
	}
	if weekend {
		asOf = data.Calendar[len(data.Calendar)-1]
	}
	engine.RepriceLedger(&v, reg, s, asOf, data.Calendar, history)
	engine.EnrichInventory(&v, reg, data, asOf, s)
	if weekend {
		v.VMNotes = append(v.VMNotes, "Выходные проверены. Последняя известная сессия RFUD — "+asOf)
	}
	// A cached reference identifies a delisted code. When its daily history
	// exists it is used for VM, and the archived tick estimate does not apply.
	for _, item := range archived {
		for _, leg := range v.Rows {
			if !leg.VMDaily && leg.Issue == "" && leg.ClosedRub != nil && strings.HasPrefix(item, leg.Code+" · ") {
				v.ArchivedTicks = append(v.ArchivedTicks, item)
				break
			}
		}
	}
	return v, nil
}

type Trend struct {
	Rows             []market.Observation
	Through, Warning string
}

func (a *App) Chart(key string, online bool) (Trend, error) {
	var z Trend
	var item market.Instrument
	for _, l := range a.Catalogue().Items {
		if l.Key == key {
			item = l
			break
		}
	}
	if item.Code == "" || strings.Contains(item.Code, "/") {
		return z, errors.New("серия не найдена")
	}
	id := "trend:" + key
	if err := a.db.Load(id, &z); err != nil {
		return z, err
	}
	if sp, e := market.Contract(item); e == nil && market.Assets[item.Code] == "" {
		if h, e := a.series(sp); e == nil && len(h.Rows) > 0 && h.Rows[len(h.Rows)-1].Day >= z.Through {
			z = Trend{Rows: h.Rows, Through: h.Rows[len(h.Rows)-1].Day}
			if h.Checked >= yesterday() {
				return z, nil
			}
		}
	}
	// Use the already verified daily data, even when ISS is offline.
	if market.Assets[item.Code] != "" {
		d, err := a.db.Read()
		if err != nil {
			return z, err
		}
		var local []market.Observation
		decimal := func(v *int64) *float64 {
			if v == nil {
				return nil
			}
			p := float64(*v) / 100000
			return &p
		}
		for _, b := range d.Bars {
			if b.Code == item.Code {
				local = append(local, market.Observation{Day: b.Date, Price: decimal(b.Price), Funding: decimal(b.Funding)})
			}
		}
		if len(local) > 0 && local[len(local)-1].Day > z.Through {
			z = Trend{Rows: local, Through: local[len(local)-1].Day}
		}
	}
	if !online || z.Through >= yesterday() && len(z.Rows) > 0 && z.Rows[len(z.Rows)-1].Volume != nil {
		return z, nil
	}
	source, ok := a.source.(deskSource)
	if !ok {
		z.Warning = "Нет соединения ISS"
		return z, nil
	}
	to := yesterday()
	end, _ := time.Parse(time.DateOnly, to)
	from := max(item.FirstDay, end.AddDate(-1, 0, 0).Format(time.DateOnly))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	rows, err := source.Series(ctx, item, from, to)
	if err != nil {
		z.Warning = err.Error()
		return z, nil
	}
	if len(rows) == 0 {
		z.Warning = "Нет истории в ISS"
		return z, nil
	}
	seen := map[string]market.Observation{}
	for _, b := range rows {
		seen[b.Day] = b
	}
	for _, b := range z.Rows {
		if b.Day < from {
			continue
		}
		x, ok := seen[b.Day]
		if !ok || b.Price != nil && x.Price == nil || b.Funding != nil && x.Funding == nil {
			z.Warning = "Ответ ISS неполный, показана сохранённая история"
			return z, nil
		}
	}
	z = Trend{Rows: rows, Through: rows[len(rows)-1].Day}
	return z, a.db.Put(id, z)
}
