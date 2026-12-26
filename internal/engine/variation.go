package engine

import (
	"fmt"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// All amounts below are price-only kopecks. Funding and dividends are
// applied once, separately, in EnrichInventory.
type vmPosition struct {
	qty, open, closed int64
	last              float64
	through           string
}

func pricePnl(delta, factor float64, qty int64) (int64, error) {
	if delta == 0 || qty == 0 {
		return 0, nil
	}
	if !(factor > 0 && factor <= 1e12) {
		return 0, fmt.Errorf("нет стоимости пункта")
	}
	change := market.Money(&delta, factor)
	if change == nil || !fitsProduct(*change, qty) {
		return 0, errRange
	}
	return *change * qty, nil
}

// Each incoming lot is marked to the same price used for the carried
// position. On a reduction, transfer its pro-rata share of accumulated
// price P&L to the realized bucket; the remainder retains the rounding cent.
func (v *vmPosition) mark(price, factor float64, trades []market.Operation) error {
	moved, err := pricePnl(price-v.last, factor, v.qty)
	if err != nil {
		return err
	}
	v.open += moved
	if !within(v.open) {
		return errRange
	}
	for _, o := range trades {
		q := int64(o.Lots)
		covered := int64(0)
		if v.qty*q < 0 {
			n := max(v.qty, -v.qty)
			units := min(n, max(q, -q))
			realized := roundedShare(max(v.open, -v.open), units, n)
			if v.open < 0 {
				realized = -realized
			}
			covered = units
			if q < 0 {
				covered = -units
			}
			delta, err := pricePnl(price-o.Price, factor, covered)
			if err != nil {
				return err
			}
			v.open -= realized
			v.closed += realized + delta
		}
		delta, err := pricePnl(price-o.Price, factor, q-covered)
		if err != nil {
			return err
		}
		v.open += delta
		v.qty += q
		if !within(v.open) || !within(v.closed) || !within(v.open+v.closed) {
			return errRange
		}
	}
	v.last = price
	return nil
}

func repriceContract(ops []market.Operation, l market.Instrument, sp market.Spec, history []market.Observation, dates []string, asOf, snapDay string) (vmPosition, error) {
	var v vmPosition
	byDay := map[string][]market.Operation{}
	for _, o := range ops {
		if o.Day > asOf && o.Day != snapDay {
			return v, fmt.Errorf("не подтверждена сессия сделки %s", o.Day)
		}
		byDay[o.Day] = append(byDay[o.Day], o)
	}
	prices := map[string]market.Observation{}
	for _, r := range history {
		if r.Day > asOf {
			continue
		}
		if _, dup := prices[r.Day]; dup {
			return v, fmt.Errorf("дублируется расчётная цена за %s", r.Day)
		}
		prices[r.Day] = r
	}
	for _, day := range dates {
		trades := byDay[day]
		if v.qty == 0 && len(trades) == 0 {
			continue
		}
		r := prices[day]
		if r.Price == nil || !(*r.Price > 0) {
			return v, fmt.Errorf("нет расчётной цены за %s", day)
		}
		if !sp.Perpetual && v.qty != 0 && r.Funding != nil && *r.Funding != 0 {
			return v, fmt.Errorf("неожиданный фандинг у срочной серии за %s", day)
		}
		factor := r.Factor()
		if market.Assets[sp.Code] != "" {
			factor = sp.Scale
		}
		if err := v.mark(*r.Price, factor, trades); err != nil {
			return v, fmt.Errorf("%w за %s", err, day)
		}
		v.through = day
	}
	// Only the remaining unconfirmed session can use the current tick.
	// Once the position is flat, changes in LAST cannot revalue the closed P&L.
	if snapDay > asOf {
		trades := byDay[snapDay]
		if len(trades) > 0 {
			// Mark today's fills to the last execution before marking any remainder
			// to LAST. This keeps closed amounts independent of subsequent quotes.
			err := v.mark(trades[len(trades)-1].Price, sp.Scale, trades)
			if err != nil {
				return v, err
			}
		}
		if v.qty != 0 {
			if l.Date != snapDay || l.Price == nil {
				return v, fmt.Errorf("нет текущей цены за %s", snapDay)
			}
			if err := v.mark(*l.Price, sp.Scale, nil); err != nil {
				return v, err
			}
		}
	}
	return v, nil
}

// RepriceLedger consumes the *raw* ISS settlement prices before rounding the
// notional. Regular mode and daily VM never use a later day's tick for a gap.
// through is the last expected completed trading session.
func RepriceLedger(out *Inventory, r market.Register, s market.Snapshot, through string, calendar []string, history map[string][]market.Observation) {
	if len(out.Rows) == 0 || s.Archive || !market.Date(s.Day) || !market.Date(through) {
		return
	}
	through = min(through, s.Day)
	unique := map[string]bool{through: true}
	for _, day := range calendar {
		if day <= through && market.Date(day) {
			unique[day] = true
		}
	}
	for _, rows := range history {
		for _, p := range rows {
			if p.Day <= through {
				unique[p.Day] = true
			}
		}
	}
	ops := map[string][]market.Operation{}
	for _, o := range r.Operations {
		ops[o.Key] = append(ops[o.Key], o)
		if o.Day <= through {
			unique[o.Day] = true
		}
	}
	dates := make([]string, 0, len(unique))
	for d := range unique {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	instruments := map[string]market.Instrument{}
	for _, l := range s.Items {
		instruments[l.Key] = l
	}
	out.VMNotes = nil
	out.Marked = 0
	var open, closed float64
	valid := true
	for i := range out.Rows {
		h := &out.Rows[i]
		l := instruments[h.Key]
		sp, err := market.Contract(l)
		if err == nil && h.Issue == "" {
			rows := history[h.Code]
			if len(rows) == 0 && h.Lots == 0 && !sp.Perpetual && sp.Expiry < s.Day && l.FirstDay != "" && l.Date >= h.LastDay && l.Date <= sp.Expiry {
				// Preserve a labelled standalone fallback for 0.6 archives that
				// contain only terms. Never bridge holes inside an existing series.
				h.VMNote = "Дневной истории нет. Закрытые сделки оценены по архивному шагу за " + l.Date
			} else {
				v, e := repriceContract(ops[h.Key], l, sp, rows, dates, through, s.Day)
				h.VMThrough = v.through
				if e == nil && v.qty != int64(h.Lots) {
					e = fmt.Errorf("количество сделок не согласовано с историей")
				}
				if e != nil {
					h.Issue = "ВМ · " + e.Error()
					h.VMNote = h.Issue
					h.OpenRub, h.ClosedRub = nil, nil
				} else {
					h.VMDaily = true
					h.ClosedRub = amount(float64(v.closed) / 100)
					if h.Lots != 0 {
						h.OpenRub = amount(float64(v.open) / 100)
						if through == s.Day {
							p := v.last
							h.VMPrice = &p
						}
					}
				}
			}
		} else if h.Issue != "" || l.Key == "" {
			// A historical round trip can have zero points but non-zero VM.
			// Never present this as zero when the series cannot be verified.
			h.ClosedRub = nil
			if h.Issue == "" {
				h.Issue = "Нет серии в каталоге ISS"
			}
			h.VMNote = h.Issue
		} else {
			h.VMNote = "Нет полной спецификации. Доступна только оценка по шагу снимка"
		}
		if h.ClosedRub == nil && !h.hasClose {
			h.ClosedRub = amount(0)
		}
		if h.VMNote != "" {
			out.VMNotes = append(out.VMNotes, h.Code+" · "+h.VMNote)
		}
		if h.Lots != 0 && h.OpenRub != nil {
			out.Marked++
			open += *h.OpenRub
		}
		if h.ClosedRub != nil {
			closed += *h.ClosedRub
		} else {
			valid = false
		}
	}
	out.Move, out.Closed = nil, nil
	if out.Marked == out.OpenCount {
		out.Move = amount(open)
	}
	if valid {
		out.Closed = amount(closed)
	}
}
