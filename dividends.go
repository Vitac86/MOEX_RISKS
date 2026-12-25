package main

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type dividendFeed interface {
	Dividends(context.Context, string, string, string) (map[string]float64, error)
}

func (a *App) loadDividends(ctx context.Context, s market.Spec, h *dailySeries) error {
	source, ok := a.source.(dividendFeed)
	if !ok {
		return errors.New("нет источника дивидендных поправок")
	}
	if len(h.Rows) == 0 {
		return errors.New("нет сессий RFUD для дивидендных поправок")
	}
	index := s.Code == "IMOEXF"
	from, to := h.Rows[0].Day, h.Rows[len(h.Rows)-1].Day
	if !index {
		// A register can close after the last completed RFUD session.
		to = max(to, h.Checked)
	}
	raw, err := source.Dividends(ctx, s.Code, from, to)
	if err != nil {
		return err
	}
	if raw == nil || index && len(raw) == 0 {
		return errors.New("нет данных о дивидендных поправках")
	}

	// Stocks have a verified sparse event archive. For IMOEXDIV, a zero
	// must be published explicitly on the corresponding trading day.
	div := make(map[string]float64, len(h.Rows))
	for _, row := range h.Rows {
		if v, published := raw[row.Day]; published || !index {
			div[row.Day] = v
		}
	}

	// Do not shift an unmatched register date to an assumed clearing.
	// Drop both adjacent sessions, including any previously cached zeros.
	var firstUnmatched string
	if !index {
		for day := range raw {
			i := sort.Search(len(h.Rows), func(i int) bool { return h.Rows[i].Day >= day })
			if i < len(h.Rows) && h.Rows[i].Day == day {
				continue
			}
			if firstUnmatched == "" || day < firstUnmatched {
				firstUnmatched = day
			}
			for _, j := range []int{i - 1, i} {
				if j >= 0 && j < len(h.Rows) {
					delete(div, h.Rows[j].Day)
					delete(h.Dividends, h.Rows[j].Day)
				}
			}
		}
	}
	for day, x := range h.Dividends {
		if x > 0 && div[day] == 0 {
			return fmt.Errorf("неполная выгрузка дивидендов за %s", day)
		}
	}
	h.Dividends = div
	if firstUnmatched != "" {
		return fmt.Errorf("дата реестра %s вне сессий RFUD. Исключены поправки за смежные сессии (%d)", firstUnmatched, len(h.Rows)-len(div))
	}
	if len(div) < len(h.Rows) {
		return fmt.Errorf("есть пропуски индекса дивидендов за %s — %s", from, to)
	}
	return nil
}
