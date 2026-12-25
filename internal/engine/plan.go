package engine

import (
	"errors"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type LevelPoint struct {
	Cash int64
	Hits int
}
type Sizing struct {
	Base, Missing, Hits, Allowed int
	Floor, Capital, Budget       int64
	MaxPositions                 []Position
	Levels                       []LevelPoint
}

// Include ALL full paths, even those unaffordable with the starting cash.
// The cash threshold to avoid an event is ceil(margin/2) - accrued P&L.
// Equality is safe. Never reduce risk by removing hard-to-fund dates.
func thresholds(days []session, c Config, indices []int, targetBP int) (Sizing, error) {
	p := Sizing{Base: len(indices), Allowed: len(indices) * targetBP / 10000, Floor: 1}
	required := make([]int64, 0, p.Base)
	for _, i := range indices {
		s := days[i]
		p.Floor = max(p.Floor, s.margin)
		var cost, move, need int64
		for _, d := range days[i+1 : i+c.Horizon+1] {
			cost += d.cost
			move += d.move
			need = max(need, (d.margin+1)/2-move+cost)
			if !within(cost) || !within(move) || !within(move-cost) || !within(need) {
				return Sizing{}, errRange
			}
		}
		required = append(required, need)
	}
	sort.Slice(required, func(i, j int) bool { return required[i] < required[j] })
	p.Capital = p.Floor
	if p.Allowed < p.Base {
		p.Capital = max(p.Floor, required[p.Base-1-p.Allowed])
	}
	add := func(cash int64) {
		hits := p.Base - sort.Search(p.Base, func(i int) bool { return required[i] > cash })
		p.Levels = append(p.Levels, LevelPoint{cash, hits})
		if cash == p.Capital {
			p.Hits = hits
		}
	}
	add(p.Floor)
	for _, k := range required {
		if k > p.Levels[len(p.Levels)-1].Cash {
			add(k)
		}
	}
	return p, nil
}
func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
func Plan(data market.Data, c Config, targetBP int, budget int64) (Sizing, error) {
	if err := c.validate(); err != nil {
		return Sizing{}, err
	}
	if targetBP < 0 || targetBP > 10000 || budget < 1 || budget > MaxCash {
		return Sizing{}, errors.New("проверьте бюджет и частоту от 0 до 100%")
	}
	history, err := prepare(data, c)
	if err != nil {
		return Sizing{}, err
	}
	days, err := history.price(c.Positions)
	if err != nil {
		return Sizing{}, err
	}
	span := c.Horizon
	if c.Common {
		span = c.Max
	}
	var ids []int
	valid := 0
	for i := len(days) - 1; i >= 0; i-- {
		if valid >= span && days[i].priced {
			ids = append(ids, i)
		}
		if days[i].priced && days[i].funded {
			valid++
		} else {
			valid = 0
		}
	}
	if len(ids) == 0 {
		return Sizing{}, errors.New("нет полных периодов для подбора капитала")
	}
	p, err := thresholds(days, c, ids, targetBP)
	if err != nil {
		return Sizing{}, err
	}
	p.Missing = len(days) - span - p.Base
	p.Budget = budget
	// Reduce the basket to its smallest integral ratio. Re-price every trial
	// size to respect per-position kopeck rounding.
	unit := append([]Position(nil), c.Positions...)
	g, capLots := 0, MaxLots
	for _, leg := range unit {
		g = gcd(g, max(leg.Lots, -leg.Lots))
	}
	for i := range unit {
		unit[i].Lots /= g
		capLots = min(capLots, MaxLots/max(unit[i].Lots, -unit[i].Lots))
	}
	basket := func(k int) []Position {
		b := append([]Position(nil), unit...)
		for i := range b {
			b[i].Lots *= k
		}
		return b
	}
	lo, hi := 0, capLots+1
	for hi-lo > 1 {
		k := (lo + hi) / 2
		trial, err := history.price(basket(k))
		if err != nil {
			hi = k
			continue
		}
		estimate, err := thresholds(trial, c, ids, targetBP)
		if err == nil && estimate.Capital <= budget {
			lo = k
		} else {
			hi = k
		}
	}
	p.MaxPositions = basket(lo)
	return p, nil
}
