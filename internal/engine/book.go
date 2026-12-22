package engine

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// An empty Open list means a hypothetical entry at the last daily fixing.
type Book struct {
	Config Config
	Open   []Trade
}
type Trade struct {
	Code, Date string
	Price      int64
}
type Shock struct {
	Code                        string
	PriceBP, RatePPM, FundingBP int64
	Days                        int
}
type Mark struct {
	Code, Date, TradeTime, Stamp                                string
	Lots                                                        int
	Entry, Price, Rate, LastFunding, Funding, Move, Margin, PnL int64
	BreakEven, Critical                                         float64
	CriticalUp                                                  bool
	ShockPrice, ShockMargin, ShockPnL                           int64
}
type Account struct {
	Gross, Cash, Move, Funding, PnL, Equity, Margin, NPR1, NPR2, ToInitial, ToMinimum int64
	Return                                                                            float64
}
type Assessment struct {
	Date, FundedUntil string
	Live              bool
	Legs              []Mark
	Now, Then         Account
}

func (a *Account) finish(cash int64) error {
	a.Cash = cash
	a.PnL = a.Move - a.Funding
	a.Equity = a.Cash + a.PnL
	a.NPR1 = a.Equity - a.Margin
	a.NPR2 = a.Equity - (a.Margin+1)/2
	a.ToInitial = max(0, -a.NPR1)
	a.ToMinimum = max(0, -a.NPR2)
	if cash < 1 || max(a.Gross, a.Margin, a.Equity, a.PnL, a.Funding, -a.Funding, -a.PnL, -a.NPR1) > 1<<52-1 {
		return errors.New("сумма вне точного диапазона расчёта")
	}
	a.Return = float64(a.PnL) * 100 / float64(cash)
	return nil
}

func (m *Mark) stress(x Shock, then *Account) error {
	if x.Code != m.Code || x.PriceBP <= -10000 || x.PriceBP > 100000 || x.RatePPM < 0 || x.RatePPM > 5_000_000 || x.FundingBP < 0 || x.FundingBP > 100000 || x.Days < 0 || x.Days > 250 {
		return errors.New("проверьте параметры стресс-теста")
	}
	rate := x.RatePPM
	if rate == 0 {
		rate = m.Rate
	}
	m.ShockPrice = roundedShare(m.Price, 10000+x.PriceBP, 10000)
	if m.ShockPrice <= 0 {
		return errors.New("цена после шока слишком мала")
	}
	qty := int64(m.Lots)
	gross := max(qty, -qty) * m.ShockPrice
	m.ShockMargin = roundedShare(gross, rate, 1_000_000)
	move := (m.ShockPrice - m.Entry) * qty
	f := m.LastFunding
	extra := roundedShare(max(f, -f), x.FundingBP, 10000)
	if f < 0 {
		extra = -extra
	}
	cost := m.Funding + extra*qty*int64(x.Days)
	m.ShockPnL = move - cost
	then.Gross += gross
	then.Margin += m.ShockMargin
	then.Move += move
	then.Funding += cost
	return nil
}

// Assess marks an open book. Intraday LAST is never substituted for a
// settlement in backtests or used as an extra funding observation.
func Assess(data market.Data, b Book, quotes []market.Quote, shocks []Shock) (Assessment, error) {
	var z Assessment
	c := b.Config
	if err := c.validate(); err != nil {
		return z, err
	}
	actual := len(b.Open) > 0
	n := len(c.Positions)
	z.Live = len(quotes) > 0
	if actual && (len(b.Open) != n || c.Cash < 1 || c.DepositBP != 0) || z.Live && (!actual || len(quotes) != n) || len(shocks) > 0 && len(shocks) != n {
		return z, errors.New("несогласованный состав портфеля")
	}
	daily := map[string]map[string]market.Bar{}
	var dates []string
	for _, bar := range data.Bars {
		if !actual && (bar.Date < c.From || c.To != "" && bar.Date > c.To) {
			continue
		}
		if daily[bar.Date] == nil {
			daily[bar.Date] = map[string]market.Bar{}
			dates = append(dates, bar.Date)
		}
		daily[bar.Date][bar.Code] = bar
	}
	sort.Strings(dates)
	if len(dates) > 0 {
		z.FundedUntil = dates[len(dates)-1]
	}
	z.Date = z.FundedUntil
	if z.Live {
		z.Date = quotes[0].Date
	}
	if !market.Date(z.Date) || z.Date < z.FundedUntil {
		return z, errors.New("нет актуальной общей даты оценки")
	}
	if market.Category(c.Level) && z.Date < market.CategoryStart {
		return z, errors.New("категории доступны с 01.04.2025")
	}
	for i, p := range c.Positions {
		m := Mark{Code: p.Code, Lots: p.Lots, Rate: p.PPM}
		d := daily[z.FundedUntil][p.Code]
		if z.Live {
			q := quotes[i]
			if q.Date != z.Date || q.Code != p.Code {
				return z, errors.New("разные торговые даты или коды котировок")
			}
			m.Price = q.Price
			m.TradeTime = q.TradeTime
			m.Stamp = q.Stamp
			if c.Level != "FIX" {
				m.Rate = q.PPM
			}
		} else {
			if d.Price == nil {
				return z, fmt.Errorf("нет расчётной цены %s за %s", p.Code, z.Date)
			}
			m.Price = *d.Price
			if c.Level != "FIX" {
				m.Rate = RateAt(data.Rates, p.Code, c.Level, z.Date, z.Date+" 23:59:59")
			}
		}
		if m.Price < 1 || m.Price > 100_000_000 || m.Rate < 1 || m.Rate > 5_000_000 {
			return z, fmt.Errorf("нет цены или ставки %s за %s, обновите данные", p.Code, z.Date)
		}
		m.Date = z.Date
		m.Entry = m.Price
		qty := int64(p.Lots)
		if actual {
			t := b.Open[i]
			if t.Code != p.Code || !market.Date(t.Date) || t.Date < market.First || t.Date > z.Date || t.Price <= 0 || t.Price > 100_000_000 {
				return z, fmt.Errorf("проверьте вход %s и дату оценки %s", p.Code, z.Date)
			}
			if t.Date != z.Date || !z.Live {
				if daily[t.Date][p.Code].Price == nil {
					return z, fmt.Errorf("%s · нет торговой сессии входа %s", p.Code, t.Date)
				}
			}
			m.Entry = t.Price
			m.Date = t.Date
			for _, day := range dates {
				if day <= t.Date {
					continue
				}
				f := daily[day][p.Code].Funding
				if f == nil || *f > 100_000_000 || *f < -100_000_000 {
					return z, fmt.Errorf("%s · пропуск фандинга %s", p.Code, day)
				}
				m.Funding += qty * *f
			}
		}
		if d.Funding != nil {
			m.LastFunding = *d.Funding
		}
		m.Move = qty * (m.Price - m.Entry)
		m.PnL = m.Move - m.Funding
		m.BreakEven = float64(m.Entry) + float64(m.Funding)/float64(qty)
		gross := m.Price * max(qty, -qty)
		m.Margin = roundedShare(gross, m.Rate, 1_000_000)
		z.Now.Gross += gross
		z.Now.Margin += m.Margin
		z.Now.Move += m.Move
		z.Now.Funding += m.Funding
		if len(shocks) > 0 {
			if d.Funding == nil && shocks[i].Days > 0 {
				return z, fmt.Errorf("%s · нет последнего фандинга", p.Code)
			}
			if err := m.stress(shocks[i], &z.Then); err != nil {
				return z, err
			}
		}
		z.Legs = append(z.Legs, m)
	}
	cash := c.Cash
	if c.DepositBP != 0 {
		cash = roundedShare(z.Now.Gross, c.DepositBP, 10000)
	}
	if err := z.Now.finish(cash); err != nil {
		return z, err
	}
	if len(shocks) > 0 {
		if err := z.Then.finish(cash); err != nil {
			return z, err
		}
	}
	// One-factor zero of NPR2 with frozen rates, funding and other legs.
	for i := range z.Legs {
		m := &z.Legs[i]
		q := float64(m.Lots)
		slope := q - math.Abs(q)*float64(m.Rate)/2_000_000
		m.CriticalUp = slope < 0
		if slope != 0 {
			m.Critical = max(0, (q*float64(m.Price)+float64(z.Now.Margin-m.Margin)/2-float64(z.Now.Equity))/slope)
		}
	}
	return z, nil
}

// RateAt caps the day's rates at the timestamp of the market snapshot.
func RateAt(rates []market.Rate, code, level, day, stamp string) int64 {
	level = market.RateLevel(level, day)
	cutoff := min(stamp, day+" 23:59:59")
	var chosen market.Rate
	for _, r := range rates {
		if r.Date == day && r.Asset == market.Assets[code] && r.Level == level && r.Usable() && r.Stamp <= cutoff && r.Stamp > chosen.Stamp {
			chosen = r
		}
	}
	return chosen.PPM
}
