package iss

import (
	"context"
	"fmt"
	"net/url"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Dividends returns the gross adjustment per unit before applying the lot
// and position sign. Stock dates are registry dates. IMOEXDIV dates are
// publication dates, with the index provider's calendar already applied.
func (c *Client) Dividends(ctx context.Context, code, from, to string) (map[string]float64, error) {
	if !market.Date(from) || !market.Date(to) || from > to {
		return nil, fmt.Errorf("некорректный период дивидендных поправок")
	}
	switch code {
	case "IMOEXF":
		return c.indexDividends(ctx, from, to)
	case "SBERF", "GAZPF":
		return c.shareDividends(ctx, code[:len(code)-1], from, to)
	default:
		return nil, fmt.Errorf("неизвестный контракт для дивидендной поправки")
	}
}

func (c *Client) indexDividends(ctx context.Context, from, to string) (map[string]float64, error) {
	const path = "history/engines/stock/markets/index/securities/IMOEXDIV.json"
	rows, err := c.pages(ctx, path, "history", url.Values{
		"from": {from}, "till": {to}, "history.columns": {"TRADEDATE,SECID,CLOSE"},
	})
	if err != nil {
		return nil, fmt.Errorf("история IMOEXDIV: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("нет значений IMOEXDIV за период")
	}

	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		d, amount := r.str("TRADEDATE"), num(r, "CLOSE")
		_, duplicate := out[d]
		if r.str("SECID") != "IMOEXDIV" || !market.Date(d) || d < from || d > to || duplicate || amount == nil || *amount < 0 {
			return nil, fmt.Errorf("некорректная или повторная строка IMOEXDIV за %s", d)
		}
		// Missing days stay absent. An explicit zero is a valid observation.
		out[d] = *amount
	}
	return out, nil
}

func (c *Client) shareDividends(ctx context.Context, asset, from, to string) (map[string]float64, error) {
	// The stock endpoint supplies an event archive, usually without a cursor.
	// Validate the whole archive before interpreting an empty date range.
	path := "securities/" + asset + "/dividends.json"
	q := url.Values{"iss.meta": {"off"}, "start": {"0"}, "dividends.columns": {"secid,registryclosedate,value,currencyid"}}
	first, err := c.get(ctx, path, q)
	if err != nil {
		return nil, fmt.Errorf("дивиденды %s: %w", asset, err)
	}
	rows, err := c.fullScreenTable(ctx, path, "dividends", q, first)
	if err != nil {
		return nil, fmt.Errorf("архив дивидендов %s: %w", asset, err)
	}

	out := make(map[string]float64)
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		d, amount, currency := r.str("REGISTRYCLOSEDATE"), num(r, "VALUE"), r.str("CURRENCYID")
		if r.str("SECID") != asset || !market.Date(d) || seen[d] || amount == nil || *amount <= 0 {
			return nil, fmt.Errorf("некорректная или повторная запись дивидендов %s за %s", asset, d)
		}
		if currency != "RUB" && currency != "SUR" {
			return nil, fmt.Errorf("нет подтверждения рублёвых дивидендов %s за %s", asset, d)
		}
		seen[d] = true
		if d >= from && d <= to {
			out[d] = *amount
		}
	}
	return out, nil
}
