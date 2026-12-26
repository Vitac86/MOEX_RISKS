package engine

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// MarkLedger establishes quantities, contract checks and a snapshot estimate.
// RepriceLedger replaces estimated P&L using daily marks before account valuation.
type Holding struct {
	Key, Code, LastDay, Issue  string
	Lots                       int
	Average, ClosedPoints      float64
	OpenRub, ClosedRub, Margin *float64
	VMThrough, VMNote          string
	VMDaily                    bool
	VMPrice                    *float64
	hasClose                   bool
}
type Inventory struct {
	ArchivedTicks, VMNotes        []string
	Carry                         []Accrual
	Rows                          []Holding
	OpenCount, Marked, WithMargin int
	Move, Closed, Margin          *float64
	Equity, NPR1, NPR2            *float64
	Issue                         string
}

const prefix = "forts/RFUD/"

func goodKey(key string) bool {
	return strings.HasPrefix(key, prefix) && len(key) > len(prefix) && len(key) < 150 && !strings.ContainsAny(key[len(prefix):], "/\r\n\x00")
}
func Apply(r market.Register, day string) ([]Holding, error) {
	if !market.Date(day) || math.IsNaN(r.Cash) || math.IsInf(r.Cash, 0) || r.Cash < 0 || r.Cash > float64(MaxCash)/100 || len(r.Operations) > 100000 {
		return nil, errors.New("проверьте капитал и число операций")
	}
	stars := map[string]bool{}
	for _, k := range r.Stars {
		if !goodKey(k) || stars[k] {
			return nil, errors.New("проверьте избранное")
		}
		stars[k] = true
	}
	ops := append([]market.Operation(nil), r.Operations...)
	// Preserve entry order within the same trading day.
	sort.SliceStable(ops, func(i, j int) bool { return ops[i].Day < ops[j].Day })
	var out []Holding
	ix := map[string]int{}
	for _, o := range ops {
		if !goodKey(o.Key) || !market.Date(o.Day) || o.Day > day || o.Lots == 0 || o.Lots > MaxLots || o.Lots < -MaxLots || math.Abs(o.Price) > 1e12 || math.IsNaN(o.Price) {
			return nil, errors.New("проверьте код, цену, торговую дату и количество контрактов")
		}
		i, ok := ix[o.Key]
		if !ok {
			i = len(out)
			ix[o.Key] = i
			out = append(out, Holding{Key: o.Key, Code: strings.TrimPrefix(o.Key, prefix)})
		}
		h := &out[i]
		n := h.Lots + o.Lots
		if n > MaxLots || n < -MaxLots {
			return nil, fmt.Errorf("%s · превышен лимит позиции %d", h.Code, MaxLots)
		}
		switch {
		case h.Lots == 0:
			h.Average = o.Price
		case (h.Lots > 0) == (o.Lots > 0):
			h.Average += (o.Price - h.Average) * float64(o.Lots) / float64(n)
		default:
			h.hasClose = true
			reduced := h.Lots
			if n != 0 && (n > 0) == (h.Lots > 0) {
				reduced = -o.Lots
			}
			h.ClosedPoints += float64(reduced) * (o.Price - h.Average)
			if n == 0 {
				h.Average = 0
			} else if (n > 0) != (h.Lots > 0) {
				h.Average = o.Price
			}
		}
		h.LastDay = o.Day
		h.Lots = n
	}
	return out, nil
}
func amount(x float64) *float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 9e13 {
		return nil
	}
	v := math.Round(x*100) / 100
	return &v
}
func MarkLedger(r market.Register, day string, s market.Snapshot) (Inventory, error) {
	rows, err := Apply(r, day)
	if err != nil {
		return Inventory{}, err
	}
	out := Inventory{Rows: rows}
	lookup := map[string]market.Instrument{}
	for _, ins := range s.Items {
		lookup[ins.Key] = ins
	}
	firstTrade := map[string]string{}
	for _, o := range r.Operations {
		if d := firstTrade[o.Key]; d == "" || o.Day < d {
			firstTrade[o.Key] = o.Day
		}
	}
	var open, closed, margin float64
	closedOK := true
	for i := range rows {
		h := &rows[i]
		l, found := lookup[h.Key]
		// An exchange code can be reused by a later series. Never translate
		// old closed points using the new contract's tick.
		if found && (firstTrade[h.Key] < l.FirstDay || l.Expiry != "" && h.LastDay > l.Expiry) {
			h.Issue = "Дата сделки за пределами срока обращения серии"
			closedOK = false
			if h.Lots != 0 {
				out.OpenCount++
			}
			continue
		}
		tickOK := found && l.Step != nil && *l.Step > 0 && l.Tick != nil && *l.Tick > 0
		if h.ClosedPoints == 0 {
			h.ClosedRub = amount(0)
		} else if tickOK {
			h.ClosedRub = amount(h.ClosedPoints * *l.Tick / *l.Step)
		}
		if h.ClosedRub != nil {
			closed += *h.ClosedRub
		} else {
			closedOK = false
		}
		if h.Lots == 0 {
			continue
		}
		out.OpenCount++
		switch {
		case !found:
			h.Issue = "Нет серии в текущем списке ISS"
		case l.Expiry != "" && l.Expiry < day:
			h.Issue = "Торги завершены. Проверьте исполнение"
		case l.Date < h.LastDay:
			h.Issue = "Данные старше сделки"
		default:
			if l.Margin != nil && *l.Margin > 0 {
				h.Margin = amount(*l.Margin * math.Abs(float64(h.Lots)))
				if h.Margin != nil {
					margin += *h.Margin
					out.WithMargin++
				}
			}
			switch {
			case l.Price == nil:
				h.Issue = "Нет цены"
			case !tickOK:
				h.Issue = "Нет шага или стоимости шага"
			default:
				h.OpenRub = amount((*l.Price - h.Average) * float64(h.Lots) * *l.Tick / *l.Step)
				if h.OpenRub != nil {
					open += *h.OpenRub
					out.Marked++
				} else {
					h.Issue = "За пределом точности"
				}
			}
		}
	}
	if out.OpenCount == out.Marked {
		out.Move = amount(open)
	}
	if out.OpenCount == out.WithMargin {
		out.Margin = amount(margin)
	}
	if closedOK {
		out.Closed = amount(closed)
	}
	return out, nil
}

// Accrual shows amounts in rubles with the sign of their contribution to
// equity. A nil pointer means unavailable, independently for each component.
type Accrual struct {
	Code, Until, Issue       string
	Contribution, Adjustment *float64
}

// CurrencyCarry retains the historic API, now for every identified perpetual.
// Apply today's charges before changing lots, including the day of a close.
// No extra quantity multiplier is needed: dataset amounts are per contract.
func CurrencyCarry(r market.Register, d market.Data, asOf string) []Accrual {
	changes := map[string]map[string]int64{}
	var codes []string
	for _, o := range r.Operations {
		code := strings.TrimPrefix(o.Key, prefix)
		if !d.Specs[code].Perpetual && market.Assets[code] == "" {
			continue
		}
		if changes[code] == nil {
			codes = append(codes, code)
			changes[code] = map[string]int64{}
		}
		if o.Day <= asOf {
			changes[code][o.Day] += int64(o.Lots)
		}
	}
	bars := byDate{}
	var dates []string
	// A missing day in every selected series still matters when another
	// RFUD contract confirms that a settlement session existed.
	for _, day := range d.Calendar {
		if day <= asOf && bars[day] == nil && market.Date(day) {
			bars[day] = map[string]market.Bar{}
			dates = append(dates, day)
		}
	}
	for _, b := range d.Bars {
		if changes[b.Code] == nil || b.Date > asOf {
			continue
		}
		if bars[b.Date] == nil {
			bars[b.Date] = map[string]market.Bar{}
			dates = append(dates, b.Date)
		}
		if _, dup := bars[b.Date][b.Code]; dup {
			bars[b.Date][b.Code] = market.Bar{} // a duplicate is not a usable observation
		} else {
			bars[b.Date][b.Code] = b
		}
	}
	sort.Strings(dates)
	result := make([]Accrual, 0, len(codes))
	for _, code := range codes {
		result = append(result, accrue(code, asOf, dates, bars, changes[code], d.Adjustments[code]))
	}
	return result
}

func accrue(code, asOf string, dates []string, bars byDate, changes, adjustments map[string]int64) Accrual {
	a := Accrual{Code: code}
	if !market.Date(asOf) {
		a.Issue = "Нет даты расчёта начислений"
		return a
	}
	if len(dates) > 0 {
		a.Until = dates[len(dates)-1]
	}
	var absent string
	for day := range changes {
		if bars[day][code].Price == nil && (absent == "" || day < absent) {
			absent = day
		}
	}
	if absent != "" {
		a.Issue = "Нет сессии сделки " + absent
		return a
	}
	var lots, charge, dividend int64
	costOK, adjOK := true, true
	for _, day := range dates {
		if lots != 0 {
			f := bars[day][code].Funding
			if f == nil || !fitsProduct(*f, lots) {
				costOK = false
			} else if costOK {
				charge -= *f * lots
				costOK = within(charge)
			}
			if adjustments != nil && adjOK {
				v, ok := adjustments[day]
				if !ok || !fitsProduct(v, lots) {
					adjOK = false
				} else {
					dividend += v * lots
					adjOK = within(dividend)
				}
			}
			if a.Issue == "" {
				if !costOK {
					a.Issue = "Нет корректного фандинга за " + day
				} else if !adjOK {
					a.Issue = "Нет дивидендной поправки за " + day
				}
			}
		}
		lots += changes[day]
		if lots < -MaxLots || lots > MaxLots {
			a.Issue = "Недопустимый объём"
			return a
		}
	}
	if lots != 0 && a.Until < asOf {
		a.Issue = "История начислений не доведена до " + asOf
		return a
	}
	if costOK {
		a.Contribution = amount(float64(charge) / 100)
	}
	if adjOK {
		a.Adjustment = amount(float64(dividend) / 100)
	}
	return a
}

// EnrichInventory adds an indicative account to a freshly marked ledger.
// It cannot infer missing carry, an expired contract or the broker's margin
// offsets. Prices for all active legs must refer to the same trading day.
func EnrichInventory(out *Inventory, r market.Register, d market.Data, asOf string, snap market.Snapshot) {
	out.Equity, out.NPR1, out.NPR2, out.Issue = nil, nil, nil, ""
	out.Carry = CurrencyCarry(r, d, min(asOf, snap.Day))
	if len(out.Rows) == 0 {
		return
	}
	if !(r.Cash > 0) {
		out.Issue = "Укажите внесённую сумму"
		return
	}
	if snap.Archive || !market.Date(snap.Day) {
		out.Issue = "Для оценки нужен текущий снимок ISS"
		return
	}
	byKey := map[string]market.Instrument{}
	for _, l := range snap.Items {
		if _, ok := byKey[l.Key]; ok {
			out.Issue = "Повтор серии в снимке ISS"
			return
		}
		byKey[l.Key] = l
	}
	for _, h := range out.Rows {
		l, ok := byKey[h.Key]
		if !ok || l.Code != h.Code {
			out.Issue = h.Code + " · нет серии в каталоге ISS"
			return
		}
		s, err := market.Contract(l)
		if err != nil {
			out.Issue = h.Code + " · " + err.Error()
			return
		}
		if s.Perpetual && !d.Specs[h.Code].Perpetual && market.Assets[h.Code] == "" {
			out.Issue = h.Code + " · нет данных для начислений"
			return
		}
		if h.LastDay > snap.Day || h.Lots != 0 && l.Date != snap.Day {
			out.Issue = h.Code + " · даты сделок и котировок не согласованы"
			return
		}
		if h.Issue != "" {
			out.Issue = h.Code + " · " + h.Issue
			return
		}
	}
	if out.Move == nil || out.Closed == nil || out.Margin == nil {
		out.Issue = "Недостаточно данных о ценах или ГО"
		return
	}
	if len(out.Carry) > 0 && !market.Date(asOf) {
		out.Issue = "Неизвестна дата начислений"
		return
	}
	cents := func(x float64) int64 { return int64(math.Round(x * 100)) }
	equity := cents(r.Cash) + cents(*out.Move) + cents(*out.Closed)
	for _, a := range out.Carry {
		if a.Contribution == nil || a.Adjustment == nil {
			out.Issue = a.Code + " · " + a.Issue
			return
		}
		equity += cents(*a.Contribution) + cents(*a.Adjustment)
		if !within(equity) {
			out.Issue = errRange.Error()
			return
		}
	}
	im := cents(*out.Margin)
	if !within(im) || !within(equity) || !within(equity-im) {
		out.Issue = errRange.Error()
		return
	}
	// Do not round half a kopeck to zero at the violation boundary.
	v, n1, n2 := float64(equity)/100, float64(equity-im)/100, float64(2*equity-im)/200
	out.Equity, out.NPR1, out.NPR2 = &v, &n1, &n2
}
