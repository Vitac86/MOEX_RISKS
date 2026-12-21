package engine

import (
	"sort"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

func calendarDays(from, to string) int {
	a, _ := time.Parse(time.DateOnly, from)
	b, _ := time.Parse(time.DateOnly, to)
	return max(1, int(b.Sub(a).Hours()/24))
}

type Fill struct {
	Code                            string
	Lots                            int
	Open, Close, Funding, Move, PnL int64
	BreakEven                       float64 // kopecks per contract
}

func fills(data market.Data, positions []Position, e Entry) []Fill {
	out := make([]Fill, 0, len(positions))
	for _, p := range positions {
		f := Fill{Code: p.Code, Lots: p.Lots}
		for _, b := range data.Bars {
			if b.Code != p.Code || b.Date < e.Date || b.Date > e.Exit {
				continue
			}
			if b.Date == e.Date {
				f.Open = *b.Price
				continue
			}
			if b.Date == e.Exit {
				f.Close = *b.Price
			}
			f.Funding += *b.Funding * int64(p.Lots)
		}
		f.Move = (f.Close - f.Open) * int64(p.Lots)
		f.PnL = f.Move - f.Funding
		f.BreakEven = float64(f.Open) + float64(f.Funding)/float64(p.Lots)
		out = append(out, f)
	}
	return out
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
