package main

import "github.com/Vitac86/MOEX_RISKS/internal/market"

// Keep the last observed ruble tick for a series that disappeared from RFUD.
// Never use these records for an open position, a quote or a risk rate.
func (a *App) rememberTerms(before, after market.Snapshot) error {
	if before.Archive || before.Day == "" || before.Day == after.Day {
		return nil
	}
	listed := map[string]bool{}
	for _, l := range after.Items {
		listed[l.Key] = true
	}
	var terms map[string]market.Instrument
	for _, l := range before.Items {
		if listed[l.Key] || l.FirstDay == "" || l.Date == "" || l.Date > l.Expiry || l.Expiry >= after.Day {
			continue
		}
		if sp, e := market.Contract(l); e != nil || sp.Perpetual {
			continue
		}
		if terms == nil {
			terms = map[string]market.Instrument{}
			if e := a.db.Load("risk/matured", &terms); e != nil {
				return e
			}
		}
		terms[l.Key] = market.Instrument{Segment: l.Segment, Board: l.Board, Code: l.Code, Key: l.Key, Asset: l.Asset, Date: l.Date, FirstDay: l.FirstDay, Expiry: l.Expiry, Step: l.Step, Tick: l.Tick}
	}
	if len(terms) > 0 {
		return a.db.Put("risk/matured", terms)
	}
	return nil
}

func (a *App) closedTerms(s market.Snapshot, r market.Register) (market.Snapshot, []string, error) {
	if s.Archive || len(r.Operations) == 0 {
		return s, nil, nil
	}
	listed := map[string]bool{}
	for _, l := range s.Items {
		listed[l.Key] = true
	}
	lots := map[string]int{}
	last := map[string]string{}
	for _, o := range r.Operations {
		if !listed[o.Key] {
			lots[o.Key] += o.Lots
			last[o.Key] = max(last[o.Key], o.Day)
		}
	}
	if len(lots) == 0 {
		return s, nil, nil
	}
	terms := map[string]market.Instrument{}
	if e := a.db.Load("risk/matured", &terms); e != nil {
		return s, nil, e
	}
	var used []string
	for k, n := range lots {
		v, ok := terms[k]
		if n != 0 || !ok || v.Key != k || v.Date < last[k] || v.Expiry >= s.Day {
			continue
		}
		// The catalogue's backing array is shared by independent readers.
		if len(used) == 0 {
			s.Items = s.Items[:len(s.Items):len(s.Items)]
		}
		s.Items = append(s.Items, v)
		used = append(used, v.Code+" · "+v.Date)
	}
	return s, used, nil
}
