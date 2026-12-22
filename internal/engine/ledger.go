package engine

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Price-only estimates in RUB at the latest tick value. Never merge with
// funded historical P&L or infer daily clearing cash flows from current FX.
type Holding struct {
	Key, Code, LastDay, Issue  string
	Lots                       int
	Average, ClosedPoints      float64
	OpenRub, ClosedRub, Margin *float64
}
type Inventory struct {
	Carry                         []Accrual
	Rows                          []Holding
	OpenCount, Marked, WithMargin int
	Move, Closed, Margin          *float64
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
	var open, closed, margin float64
	closedOK := true
	for i := range rows {
		h := &rows[i]
		l, found := lookup[h.Key]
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

// CurrencyCarry accrues SWAPRATE against the quantity brought into each
// session. An order on that session affects only following funding days.
func CurrencyCarry(r market.Register, d market.Data, asOf string) []Accrual {
	var result []Accrual
	bars := map[string]map[string]market.Bar{}
	var dates []string
	for _, b := range d.Bars {
		if b.Date > asOf {
			continue
		}
		if bars[b.Date] == nil {
			bars[b.Date] = map[string]market.Bar{}
			dates = append(dates, b.Date)
		}
		bars[b.Date][b.Code] = b
	}
	sort.Strings(dates)
	for _, code := range market.Codes {
		changes := map[string]int{}
		for _, o := range r.Operations {
			if o.Key == prefix+code {
				changes[o.Day] += o.Lots
			}
		}
		if len(changes) == 0 {
			continue
		}
		a := Accrual{Code: code}
		if len(dates) > 0 {
			a.Until = dates[len(dates)-1]
			ok := true
			for day := range changes {
				if day <= a.Until && bars[day][code].Price == nil {
					ok = false
				}
			}
			var lots, total int64
			for _, day := range dates {
				if lots != 0 {
					rate := bars[day][code].Funding
					if rate == nil || *rate > 100000000 || *rate < -100000000 {
						ok = false
						break
					}
					total -= lots * *rate
				}
				lots += int64(changes[day])
			}
			if ok {
				a.Contribution = amount(float64(total) / 100)
			}
		}
		result = append(result, a)
	}
	return result
}

type Accrual struct {
	Code, Until  string
	Contribution *float64
}
