package iss

import (
	"context"
	"fmt"
	"net/url"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// RiskLevels returns one latest published revision per asset and category.
// Polling the live table can miss intermediate changes. Do not seed observed
// intraday history from the archive or interpret the next day's revisions as
// already effective for the requested day.
func (c *Client) RiskLevels(ctx context.Context, day string) ([]market.RiskLevel, error) {
	if !market.Date(day) || day < market.CategoryStart {
		return nil, fmt.Errorf("неверная дата параметров rclimits")
	}
	rows, err := c.pages(ctx, "rms/engines/futures/objects/rclimits.json", "rclimits", url.Values{
		"date": {day}, "iss.only": {"rclimits,rclimits.cursor"},
		"rclimits.columns": {"tradedate,assetcode,level,mr1,mr2,mr3,lk1,lk2,updatetime"},
	})
	if err != nil {
		return nil, err
	}
	out := make([]market.RiskLevel, 0, len(rows))
	seen := map[[3]string]bool{}
	latest := map[[2]string]int{}
	fields := []string{"MR1", "MR2", "MR3", "LK1", "LK2"}
	for _, r := range rows {
		item := market.RiskLevel{Asset: r.str("ASSETCODE"), Level: r.str("LEVEL"), Date: r.str("TRADEDATE"), Stamp: r.str("UPDATETIME")}
		if item.Date != day {
			return nil, fmt.Errorf("ISS вернула параметры за другую дату")
		}
		key := [3]string{item.Asset, item.Level, item.Stamp}
		if seen[key] {
			return nil, fmt.Errorf("повтор параметров %s %s за %s", item.Asset, item.Level, day)
		}
		seen[key] = true
		for i, dst := range []**float64{&item.MR1, &item.MR2, &item.MR3, &item.LK1, &item.LK2} {
			name := fields[i]
			if string(r[name]) == "null" {
				continue
			}
			if i < 3 {
				ppm, e := r.scaled(name, 1_000_000)
				if e != nil || ppm == nil {
					return nil, fmt.Errorf("нет корректного %s у %s %s", name, item.Asset, item.Level)
				}
				v := float64(*ppm) / 1_000_000
				*dst = &v
			} else {
				*dst = num(r, name)
				if *dst == nil {
					return nil, fmt.Errorf("нет корректного %s у %s %s", name, item.Asset, item.Level)
				}
			}
		}
		if !item.Valid() {
			return nil, fmt.Errorf("неверные параметры rclimits у %s %s", item.Asset, item.Level)
		}
		if item.Stamp > day+" 23:59:59" {
			continue
		}
		pair := [2]string{item.Asset, item.Level}
		if idx, ok := latest[pair]; ok {
			if out[idx].Stamp < item.Stamp {
				out[idx] = item
			}
		} else {
			latest[pair] = len(out)
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w за %s", ErrNoRates, day)
	}
	return out, nil
}
