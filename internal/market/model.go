package market

import (
	"errors"
	"math"
	"regexp"
	"strings"
)

// The three legacy perpetuals keep their audited conversion and database format.
func CurrencySpec(code string) Spec {
	return Spec{Code: code, Asset: Assets[code], Scale: 100000, FundingScale: 100000, Perpetual: true, FirstDay: First, Expiry: "2100-01-01"}
}

var outright = regexp.MustCompile("^[A-Za-z0-9._@+]{1,100}$")

func positive(n *float64) bool { return n != nil && *n > 0 && *n < 1e16 }
func Contract(l Instrument) (Spec, error) {
	var z Spec
	if l.Segment != "forts" || l.Board != "RFUD" || !outright.MatchString(l.Code) || strings.HasSuffix(l.Code, "_CLT") || l.Asset == "" || l.Code == "." || l.Code == ".." {
		return z, errors.New("для расчёта нужна отдельная серия RFUD с базовым активом")
	}
	if asset := Assets[l.Code]; asset != "" {
		if asset != l.Asset {
			return z, errors.New("изменился базовый актив")
		}
		if l.Step != nil && l.Tick != nil && (!positive(l.Step) || math.Abs(*l.Tick / *l.Step - 1000) > 1e-6) || l.Lot != nil && *l.Lot != 1000 {
			return z, errors.New("изменилась спецификация валютного контракта")
		}
		return CurrencySpec(l.Code), nil
	}
	if !Date(l.Expiry) || !positive(l.Step) || !positive(l.Tick) {
		return z, errors.New("нет срока, шага цены или его стоимости в ISS")
	}
	z = Spec{Code: l.Code, Asset: l.Asset, Expiry: l.Expiry, FirstDay: max(First, l.FirstDay), SourceDay: l.Date, Perpetual: l.Expiry >= "2099-01-01", Scale: 100 * *l.Tick / *l.Step}
	if z.Scale <= 0 || z.Scale > 1e12 || z.FirstDay > z.Expiry {
		return Spec{}, errors.New("проверьте спецификацию и даты серии")
	}
	if z.Perpetual {
		if !positive(l.Lot) {
			return Spec{}, errors.New("для фандинга нет размера лота")
		}
		z.FundingScale = 100 * *l.Lot
		if l.Code == "BTCUSDF" || l.Code == "ETHUSDF" {
			z.FundingScale = 100
		}
		switch l.Code {
		case "IMOEXF", "SBERF", "GAZPF":
			z.Note = "Требуются дивидендные поправки"
		}
	}
	if positive(l.Price) && positive(l.Margin) {
		ppm := math.Round(*l.Margin * 100 * 1e6 / (z.Scale * *l.Price))
		if ppm > 0 && ppm <= 5000000 {
			z.SuggestedPPM = int64(ppm)
		}
	}
	return z, nil
}

// Money converts a quoted per-unit amount to kopecks per contract, once.
func Money(x *float64, scale float64) *int64 {
	if x == nil || scale <= 0 {
		return nil
	}
	y := *x * scale
	if !(math.Abs(y) <= 1e14) {
		return nil
	}
	// Values close to a half kopeck can be a decimal tie in the published fields.
	if v := math.Round(y*2) / 2; math.Abs(v-y) < 1e-8 {
		y = v
	}
	k := int64(math.Round(y))
	return &k
}

// Estimate from open interest in RUB and contracts on the same date when
// historical tick values aren't disclosed. This is not a clearing statement.
func (o Observation) Factor() float64 {
	if positive(o.DailyStep) && positive(o.DailyTick) {
		return 100 * *o.DailyTick / *o.DailyStep
	}
	if positive(o.Interest) && positive(o.OpenValue) && positive(o.Price) {
		return 100 * (*o.OpenValue / *o.Interest) / *o.Price
	}
	return 0
}

func (d *Data) AppendSeries(s Spec, rows []Observation, fixed bool) {
	if d.Specs == nil {
		d.Specs = map[string]Spec{}
	}
	d.Specs[s.Code] = s
	if !fixed {
		if d.Moves == nil {
			d.Moves = map[string]map[string]int64{}
		}
		if d.Factors == nil {
			d.Factors = map[string]map[string]float64{}
		}
		d.Moves[s.Code] = map[string]int64{}
		d.Factors[s.Code] = map[string]float64{}
	}
	var previous *float64
	for _, o := range rows {
		if o.Day < s.FirstDay || o.Day > s.Expiry {
			continue
		}
		m := s.Scale
		if !fixed {
			m = o.Factor()
		}
		b := Bar{Code: s.Code, Date: o.Day}
		if positive(o.Price) && m > 0 && m <= 1e12 {
			b.Price = Money(o.Price, m)
			if !fixed && b.Price != nil {
				d.Factors[s.Code][o.Day] = m
				if positive(previous) {
					delta := *o.Price - *previous
					if v := Money(&delta, m); v != nil {
						d.Moves[s.Code][o.Day] = *v
					}
				}
			}
		}
		if s.Perpetual {
			scale := s.FundingScale
			if positive(o.DailyLot) && s.Code != "BTCUSDF" && s.Code != "ETHUSDF" {
				scale = 100 * *o.DailyLot
			}
			b.Funding = Money(o.Funding, scale)
		} else if o.Funding == nil || *o.Funding == 0 {
			zero := int64(0)
			b.Funding = &zero
		}
		d.Bars = append(d.Bars, b)
		previous = o.Price
	}
}
