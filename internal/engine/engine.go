// Package engine replays simultaneous entries on a single cash account.
// All amounts are integer kopecks. Rates are parts per million.
package engine

import (
	"errors"
	"fmt"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

const (
	MaxLots = 1_000_000
	MaxCash = 100_000_000_000_000 // kopecks
)

type Position struct {
	Code string
	Lots int
	PPM  int64
}
type Config struct {
	Positions    []Position
	Cash         int64  // fixed kopecks if DepositBP == 0
	DepositBP    int64  // basis points of gross notional
	Level        string // FIX, FULL or ISS client category
	From, To     string // inclusive observation period
	Horizon, Max int
	Common       bool
}
type Point struct{ Day, Base, First, Second, Missing, Unfunded int }
type Entry struct {
	Date, End, Hit1, Hit2                       string
	Capital, Min1, Min2                         int64
	Gross, Move, Funding, PnL, ExitNPR2         int64
	Exit                                        string
	ExitDay                                     int
	Return, CarryPct, AnnualCarry, BreakEvenPct float64
}
type PathDay struct {
	Date                                      string
	Day                                       int
	Equity, Margin, Funding, Move, NPR1, NPR2 int64
}
type Result struct {
	Rates                             RateCoverage
	Curve                             []Point
	Stats                             Summary
	Legs                              []Fill
	Entries                           []Entry
	Path                              []PathDay
	FirstDate, LastDate, LastComplete string
	Sessions                          int
	MinEntryMargin, MaxEntryMargin    int64 // complete candidates before capital check, selected horizon
}

// A session counts only when the selected rate exists for every portfolio leg.
type RateCoverage struct {
	BaseDays, BaseReady, CategoryDays, CategoryReady int
	FirstGap, GapCode                                string
}

func (c Config) validate() error {
	if c.Max < 1 || c.Max > 1000 || c.Horizon < 1 || c.Horizon > c.Max {
		return errors.New("срок должен быть от 1 до максимума графика (до 1000 сессий)")
	}
	if c.From != "" && (!market.Date(c.From) || c.From < market.First) || c.To != "" && (!market.Date(c.To) || c.From > c.To) {
		return errors.New("проверьте границы периода")
	}
	if c.DepositBP < 0 || c.DepositBP > 100000 || c.DepositBP == 0 && (c.Cash < 1 || c.Cash > MaxCash) {
		return errors.New("проверьте начальный капитал")
	}
	if c.Level != "FIX" && c.Level != market.FullHistory && !market.Category(c.Level) {
		return errors.New("неизвестный режим маржи")
	}
	seen := map[string]bool{}
	if len(c.Positions) == 0 {
		return errors.New("добавьте хотя бы одну позицию")
	}
	for _, p := range c.Positions {
		if market.Assets[p.Code] == "" || seen[p.Code] {
			return errors.New("по каждому фьючерсу задайте одну чистую позицию")
		}
		seen[p.Code] = true
		if p.Lots == 0 || p.Lots > MaxLots || p.Lots < -MaxLots {
			return fmt.Errorf("количество контрактов от 1 до %d на инструмент", MaxLots)
		}
		if c.Level == "FIX" && (p.PPM <= 0 || p.PPM > 1000000) {
			return errors.New("ручная ставка должна быть больше 0 и не выше 100%")
		}
	}
	return nil
}

type session struct {
	missingRate              string
	date                     string
	gross, net, margin, cost int64
	priced, funded           bool
}

type rateKey struct{ date, asset string }

// roundedShare computes round(value * factor / scale) for nonnegative
// inputs. Splitting first keeps both products within int64 for large portfolios.
func roundedShare(value, factor, scale int64) int64 {
	return value/scale*factor + (value%scale*factor+scale/2)/scale
}

func prepare(data market.Data, c Config) []session {
	if market.Category(c.Level) {
		c.From = max(c.From, market.CategoryStart)
	}
	quotes := map[string]map[string]market.Bar{}
	for _, b := range data.Bars {
		if b.Date < c.From || c.To != "" && b.Date > c.To {
			continue
		}
		if quotes[b.Date] == nil {
			quotes[b.Date] = map[string]market.Bar{}
		}
		quotes[b.Date][b.Code] = b
	}
	rates := map[rateKey]market.Rate{}
	for _, r := range data.Rates {
		// End-of-date proxy. Never attach tomorrow's update to today's observation.
		if !r.Usable() || r.Level != market.RateLevel(c.Level, r.Date) {
			continue
		}
		key := rateKey{r.Date, r.Asset}
		if r.Stamp > rates[key].Stamp {
			rates[key] = r
		}
	}
	days := make([]session, 0, len(quotes))
	for date, byCode := range quotes {
		s := session{date: date, priced: true, funded: true}
		for _, p := range c.Positions {
			b, exists := byCode[p.Code]
			qty := int64(p.Lots)
			abs := qty
			if abs < 0 {
				abs = -abs
			}
			ppm := p.PPM
			if c.Level != "FIX" {
				ppm = rates[rateKey{date, market.Assets[p.Code]}].PPM
				if ppm == 0 && s.missingRate == "" {
					s.missingRate = p.Code
				}
			}
			if !exists || b.Price == nil || *b.Price <= 0 || *b.Price > 100000000 || ppm <= 0 || ppm > 5000000 {
				s.priced = false
				continue
			}
			notional := abs * *b.Price
			s.gross += notional
			s.net += qty * *b.Price
			s.margin += roundedShare(notional, ppm, 1_000_000)
			if b.Funding == nil || *b.Funding > 100000000 || *b.Funding < -100000000 {
				s.funded = false
			} else {
				s.cost += qty * *b.Funding
			}
		}
		days = append(days, s)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].date < days[j].date })
	return days
}

// Run counts every entry at most once per threshold and horizon. detail selects
// a single path without materialising all possible daily paths.
func Run(data market.Data, c Config, detail string) (Result, error) {
	if err := c.validate(); err != nil {
		return Result{}, err
	}
	days := prepare(data, c)
	out := Result{Curve: make([]Point, c.Max), Entries: []Entry{}, Path: []PathDay{}, Sessions: len(days)}
	for i := range out.Curve {
		out.Curve[i].Day = i + 1
	}
	if len(days) == 0 {
		return out, nil
	}
	out.FirstDate = days[0].date
	out.LastDate = days[len(days)-1].date
	tail := make([]int, len(days))
	for i := len(days) - 1; i >= 0; i-- {
		if days[i].priced && days[i].funded && out.LastComplete == "" {
			out.LastComplete = days[i].date
		}
		if i+1 < len(days) && days[i+1].priced && days[i+1].funded {
			tail[i] = 1 + tail[i+1]
		}
	}
	for i, start := range days {
		if c.Level != "FIX" {
			coverage := &out.Rates
			total, ready := &coverage.CategoryDays, &coverage.CategoryReady
			if start.date < market.CategoryStart {
				total, ready = &coverage.BaseDays, &coverage.BaseReady
			}
			*total++
			if start.missingRate == "" {
				*ready++
			} else if coverage.FirstGap == "" {
				coverage.FirstGap, coverage.GapCode = start.date, start.missingRate
			}
		}
		n := min(c.Max, len(days)-1-i)
		if c.Common && n < c.Max {
			continue
		}
		money := c.Cash
		if c.DepositBP > 0 {
			money = roundedShare(start.gross, c.DepositBP, 10_000)
		}
		entry := Entry{Date: start.date, Gross: start.gross, Capital: money, Min1: 1 << 62, Min2: 1 << 62}
		var funding int64
		selected := detail == start.date && n >= c.Horizon
		// Requiring a complete trajectory even after a hit prevents selection bias.
		for h := 1; h <= n; h++ {
			pt := &out.Curve[h-1]
			if !start.priced || tail[i] < h || c.Common && tail[i] < c.Max {
				pt.Missing++
				continue
			}
			if h == c.Horizon {
				if pt.Base+pt.Unfunded == 0 || start.margin < out.MinEntryMargin {
					out.MinEntryMargin = start.margin
				}
				out.MaxEntryMargin = max(out.MaxEntryMargin, start.margin)
			}
			if money < start.margin || money <= 0 {
				pt.Unfunded++
				continue
			}
			pt.Base++
			today := days[i+h]
			funding += today.cost
			move := today.net - start.net
			eq := money + move - funding
			// Exact half-margin comparison, including odd kopecks.
			n1 := eq - today.margin
			twice := 2*eq - today.margin
			n2 := twice / 2
			if twice < 0 && twice%2 != 0 {
				n2--
			}
			// Very large cumulative funding can exceed the exact monetary
			// range of the WebView even though the engine still fits int64.
			const safe = 1<<52 - 1
			if min(funding, eq, n1, n2) < -safe || max(funding, eq, n1, n2) > safe {
				return Result{}, errors.New("сумма превышает точность отображения в копейках, уменьшите позицию или срок")
			}
			entry.Min1 = min(entry.Min1, n1)
			entry.Min2 = min(entry.Min2, n2)
			if n1 < 0 && entry.Hit1 == "" {
				entry.Hit1 = today.date
			}
			if twice < 0 && entry.Hit2 == "" {
				entry.Hit2 = today.date
			}
			if entry.Hit1 != "" {
				pt.First++
			}
			if entry.Hit2 != "" {
				pt.Second++
			}
			// Freeze the trade once. The remaining path is only a counterfactual.
			if entry.Exit == "" && (twice < 0 || h == c.Horizon) {
				entry.Exit = today.date
				entry.ExitDay = h
				entry.Move = move
				entry.Funding = funding
				entry.PnL = move - funding
				entry.ExitNPR2 = n2
				entry.Return = 100 * float64(entry.PnL) / float64(money)
				entry.CarryPct = 100 * float64(funding) / float64(money)
				entry.BreakEvenPct = 100 * float64(funding) / float64(start.gross)
				entry.AnnualCarry = entry.CarryPct * 365 / float64(calendarDays(start.date, today.date))
			}
			if h == c.Horizon {
				if selected {
					out.Legs = fills(data, c.Positions, entry)
				}
				entry.End = today.date
				out.Entries = append(out.Entries, entry)
			}
			if selected && h <= c.Horizon {
				out.Path = append(out.Path, PathDay{today.date, h, eq, today.margin, funding, move, n1, n2})
			}
		}
	}
	out.Stats = summarize(out.Entries, c.Horizon)
	if detail != "" && len(out.Path) != c.Horizon {
		return Result{}, errors.New("для входа нет полного периода")
	}
	return out, nil
}
