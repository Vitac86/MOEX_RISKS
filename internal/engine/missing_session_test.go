package engine

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func TestConfirmedRFUDSessionBreaksGap(t *testing.T) {
	price, zero := int64(8300000), int64(0)
	d := market.Data{Calendar: []string{"2026-12-18", "2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24", "2026-12-25"}}
	for _, i := range []int{1, 3, 4} {
		d.Bars = append(d.Bars, market.Bar{Date: d.Calendar[i], Code: "USDRUBF", Price: &price, Funding: &zero})
	}
	c := Config{Positions: []Position{{Code: "USDRUBF", Lots: 1, PPM: 150000}}, Level: "FIX", DepositBP: 2000, Horizon: 1, Max: 2}
	result, e := Run(d, c, "")
	if e != nil || result.Sessions != 4 || result.Curve[0].Base != 1 || result.Curve[0].Missing != 2 || result.Curve[1].Base != 0 || result.Entries[0].Date != "2026-12-23" {
		t.Fatalf("gap was bridged: %+v, %v", result.Curve, e)
	}
}
