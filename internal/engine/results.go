package engine

import (
	"math"
	"sort"
	"time"
)

func calendarDays(from, to string) int {
	a, _ := time.Parse(time.DateOnly, from)
	b, _ := time.Parse(time.DateOnly, to)
	return max(1, int(b.Sub(a).Hours()/24))
}

type Fill struct {
	Scale                                       float64 // reference kopecks per quoted point
	Code                                        string
	Lots                                        int
	Open, Close, Funding, Adjustment, Move, PnL int64
	BreakEven                                   float64 // kopecks per contract
}

// Open, Close and BreakEven use the series reference scale for the UI.
// Actual P&L always uses the individual daily increments, never a difference
// of notionals converted at two different exchange rates.
func (r replay) fills(positions []Position, start, exit int) ([]Fill, error) {
	out := make([]Fill, len(positions))
	for j, p := range positions {
		a, b := r[start].legs[j], r[exit].legs[j]
		f := Fill{Scale: a.scale, Code: p.Code, Lots: p.Lots, Open: int64(math.Round(float64(a.notional) * a.display)), Close: int64(math.Round(float64(b.notional) * b.display))}
		q := int64(p.Lots)
		for _, day := range r[start+1 : exit+1] {
			unit := day.legs[j]
			f.Move += unit.move * q
			f.Funding += unit.funding * q
			f.Adjustment += unit.adjustment * q
			if !within(f.Move) || !within(f.Funding) || !within(f.Adjustment) {
				return nil, errRange
			}
		}
		f.PnL = f.Move - f.Funding
		if !within(f.PnL) {
			return nil, errRange
		}
		f.BreakEven = (float64(b.notional) - float64(f.PnL)/float64(q)) * b.display
		if math.Abs(f.BreakEven) > exact {
			return nil, errRange
		}
		out[j] = f
	}
	return out, nil
}

type CountDate struct {
	Date  string
	Count int
}
type Duration struct{ From, To, Count int }
type Summary struct {
	Wins, Eroded, Events, Unique, Fastest                     int
	Worst                                                     int64
	Mean, Median, MeanReturn, MeanEvent, MeanDays, MedianDays float64
	AvgFunding, AvgMove, AvgCarryPct, AvgAnnual, AvgBreakEven float64
	Distribution                                              []Duration
	Clusters                                                  []CountDate
}

func median(v []int64) float64 {
	if len(v) == 0 {
		return 0
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return (float64(v[len(v)/2]) + float64(v[(len(v)-1)/2])) / 2
}

func summarize(entries []Entry, horizon int) Summary {
	var s Summary
	if len(entries) == 0 {
		return s
	}
	s.Worst = entries[0].PnL
	var pnls, days []int64
	dates := map[string]int{}
	step := (horizon + 11) / 12
	for i := 1; i <= horizon; i += step {
		s.Distribution = append(s.Distribution, Duration{i, min(horizon, i+step-1), 0})
	}
	n := float64(len(entries))
	for _, e := range entries {
		pnls = append(pnls, e.PnL)
		s.Mean += float64(e.PnL) / n
		s.MeanReturn += e.Return / n
		s.AvgFunding += float64(e.Funding) / n
		s.AvgMove += float64(e.Move) / n
		s.AvgAnnual += e.AnnualCarry / n
		s.AvgCarryPct += e.CarryPct / n
		s.AvgBreakEven += e.BreakEvenPct / n
		s.Worst = min(s.Worst, e.PnL)
		if e.PnL > 0 {
			s.Wins++
		}
		if e.Move > 0 && e.PnL < 0 {
			s.Eroded++
		}
		if e.Hit2 == "" {
			continue
		}
		days = append(days, int64(e.ExitDay))
		dates[e.Hit2]++
		s.MeanEvent += float64(e.PnL)
		s.MeanDays += float64(e.ExitDay)
		s.Distribution[(e.ExitDay-1)/step].Count++
	}
	s.Median = median(pnls)
	s.Unique = len(dates)
	s.Events = len(days)
	if s.Events > 0 {
		s.MedianDays = median(days)
		s.Fastest = int(days[0])
		s.MeanDays /= float64(s.Events)
		s.MeanEvent /= float64(s.Events)
	}
	for d, k := range dates {
		s.Clusters = append(s.Clusters, CountDate{d, k})
	}
	sort.Slice(s.Clusters, func(i, j int) bool {
		a, b := s.Clusters[i], s.Clusters[j]
		if a.Count == b.Count {
			return a.Date < b.Date
		}
		return a.Count > b.Count
	})
	return s
}
