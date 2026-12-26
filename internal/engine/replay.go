package engine

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Keep kopecks exact all the way to the desktop WebView. An intermediate sum of
// two bounded amounts or a 500% margin still fits comfortably in int64.
const exact = 1<<52 - 1

var errRange = errors.New("сумма вне диапазона точного расчёта в копейках, уменьшите позицию или срок")

func within(x int64) bool { return x >= -exact && x <= exact }
func fitsProduct(unit, lots int64) bool {
	if lots == 0 {
		return true
	}
	bound := exact / max(lots, -lots)
	return unit >= -bound && unit <= bound
}

// Resolve only selected series. The three original currencies may be used
// offline from a v1 cache even before the first catalogue has arrived.
func (c Config) contracts(d market.Data) (map[string]market.Spec, error) {
	specs := make(map[string]market.Spec, len(c.Positions))
	for _, p := range c.Positions {
		s, ok := d.Specs[p.Code]
		if !ok && market.Assets[p.Code] != "" {
			s = market.CurrencySpec(p.Code)
		}
		if p.Code == "" || s.Code != p.Code || !(s.Scale > 0) || math.IsInf(s.Scale, 0) || !s.Perpetual && !market.Date(s.Expiry) {
			return nil, fmt.Errorf("%s · нет корректной спецификации фьючерса", p.Code)
		}
		if s.FirstDay != "" && (!market.Date(s.FirstDay) || !s.Perpetual && s.FirstDay > s.Expiry) {
			return nil, fmt.Errorf("%s · неверная дата начала обращения", p.Code)
		}
		if s.Asset == "" && c.Level != "FIX" {
			return nil, fmt.Errorf("%s · в ISS нет кода базового актива для MR1, выберите ручную ставку", p.Code)
		}
		specs[p.Code] = s
	}
	return specs, nil
}

type byDate map[string]map[string]market.Bar

// A replay starts when all selected series have appeared and ends at their
// first expiry. Within that interval use the UNION of selected dates. In
// particular, a late feed must leave a gap, not shorten the calendar.
// Live positions can have different entry dates, so keep their earlier rows.
func calendar(d market.Data, specs map[string]market.Spec, from, to string, actual bool) (byDate, []string, error) {
	if !actual {
		from = max(from, market.First)
		for _, s := range specs {
			from = max(from, s.FirstDay)
			if !s.Perpetual && (to == "" || to > s.Expiry) {
				to = s.Expiry
			}
		}
	}
	quotes := byDate{}
	first := map[string]string{}
	for _, b := range d.Bars {
		if _, ok := specs[b.Code]; !ok {
			continue
		}
		if !market.Date(b.Date) {
			return nil, nil, fmt.Errorf("%s · неверная дата сессии", b.Code)
		}
		if !actual {
			if to != "" && b.Date > to {
				continue
			}
			if first[b.Code] == "" || first[b.Code] > b.Date {
				first[b.Code] = b.Date
			}
			if b.Date < from {
				continue
			}
		}
		if quotes[b.Date] == nil {
			quotes[b.Date] = map[string]market.Bar{}
		}
		if _, ok := quotes[b.Date][b.Code]; ok {
			return nil, nil, fmt.Errorf("%s · повтор сессии %s", b.Code, b.Date)
		}
		quotes[b.Date][b.Code] = b
	}
	for code, date := range first {
		// With no explicit listing date only the observed history is known.
		// A published FRSTTRADE keeps missing leading dates in the exclusion counts.
		if specs[code].FirstDay <= market.First {
			from = max(from, date)
		}
	}
	// A common hole is invisible when only the selected series are inspected.
	// Do not extend the beginning or end beyond the selected observations.
	lo, hi := "9999-12-31", ""
	for day := range quotes {
		lo = min(lo, day)
		hi = max(hi, day)
	}
	for _, day := range d.Calendar {
		if day >= lo && day <= hi && quotes[day] == nil && market.Date(day) {
			quotes[day] = map[string]market.Bar{}
		}
	}
	dates := make([]string, 0, len(quotes))
	for date := range quotes {
		if actual || date >= from {
			dates = append(dates, date)
		}
	}
	sort.Strings(dates)
	return quotes, dates, nil
}

type rateKey struct{ date, asset string }

// A unit carries two different monetary amounts. For FX-linked ticks,
// notional is valued at this session's conversion, while move is the
// settlement-price difference converted at this session's rate.
type unit struct {
	scale                                     float64
	notional, move, funding, adjustment, rate int64
	display                                   float64 // today's kopecks -> reference quote units in Fill
}
type observation struct {
	date, missingRate string
	priced, funded    bool
	legs              []unit
}
type replay []observation

func prepare(data market.Data, c Config) (replay, error) {
	specs, err := c.contracts(data)
	if err != nil {
		return nil, err
	}
	if market.Category(c.Level) {
		c.From = max(c.From, market.CategoryStart)
	}
	quotes, dates, err := calendar(data, specs, c.From, c.To, false)
	if err != nil {
		return nil, err
	}
	rates := map[rateKey]market.Rate{}
	if c.Level != "FIX" {
		assets := map[string]bool{}
		for _, s := range specs {
			assets[s.Asset] = true
		}
		for _, r := range data.Rates {
			// End-of-date proxy. Never attach tomorrow's update to today's observation.
			if !assets[r.Asset] || quotes[r.Date] == nil || !r.Usable() || r.Level != market.RateLevel(c.Level, r.Date) {
				continue
			}
			key := rateKey{r.Date, r.Asset}
			if r.Stamp > rates[key].Stamp {
				rates[key] = r
			}
		}
	}
	history := make(replay, len(dates))
	for i, date := range dates {
		day := observation{date: date, priced: true, funded: true, legs: make([]unit, len(c.Positions))}
		for j, p := range c.Positions {
			b := quotes[date][p.Code]
			spec := specs[p.Code]
			u := &day.legs[j]
			u.rate = p.PPM
			if c.Level != "FIX" {
				u.rate = rates[rateKey{date, spec.Asset}].PPM
				if u.rate == 0 && day.missingRate == "" {
					day.missingRate = p.Code
				}
			}
			if b.Price == nil || *b.Price <= 0 || u.rate <= 0 {
				day.priced = false
				continue
			}
			u.notional = *b.Price
			if !within(u.notional) {
				return nil, errRange
			}
			u.scale = spec.Scale
			u.display = 1
			if moves, variable := data.Moves[p.Code]; variable {
				factor := data.Factors[p.Code][date]
				if !(factor > 0) || math.IsInf(factor, 0) {
					day.priced = false
					continue
				}
				u.display = spec.Scale / factor
				if !(u.display > 0) || float64(u.notional)*u.display > exact {
					return nil, errRange
				}
				move, ok := moves[date]
				if !ok {
					day.funded = false
				}
				u.move = move
			} else if i > 0 {
				u.move = u.notional - history[i-1].legs[j].notional
			}
			if adjustments := data.Adjustments[p.Code]; adjustments != nil {
				v, ok := adjustments[date]
				if !ok {
					day.funded = false
				}
				if !within(v) || !within(u.move) {
					return nil, errRange
				}
				u.adjustment = v
				u.move += v
			}
			if b.Funding == nil {
				day.funded = false
			} else {
				u.funding = *b.Funding
			}
		}
		history[i] = day
	}
	return history, nil
}

type session struct {
	missingRate, date         string
	gross, move, margin, cost int64
	priced, funded            bool
}

// Reprice without reparsing the complete rate history on each sizing trial.
// Daily sums are bounded independently. A change in contract quantity must
// never silently turn an unaffordable date into a missing observation.
func (r replay) price(positions []Position) ([]session, error) {
	days := make([]session, len(r))
	for i, d := range r {
		s := session{date: d.date, missingRate: d.missingRate, priced: d.priced, funded: d.funded}
		if d.priced {
			for j, p := range positions {
				u := d.legs[j]
				q := int64(p.Lots)
				if !fitsProduct(u.notional, q) {
					return nil, errRange
				}
				v := max(q, -q) * u.notional
				s.gross += v
				s.margin += roundedShare(v, u.rate, 1_000_000)
				if !within(s.gross) || !within(s.margin) {
					return nil, errRange
				}
				if !d.funded {
					continue
				}
				if !fitsProduct(u.move, q) || !fitsProduct(u.funding, q) || !fitsProduct(u.adjustment, q) {
					return nil, errRange
				}
				s.move += q * u.move
				s.cost += q * u.funding
				if !within(s.move) || !within(s.cost) {
					return nil, errRange
				}
			}
		}
		days[i] = s
	}
	return days, nil
}
