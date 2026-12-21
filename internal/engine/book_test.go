package engine

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"testing"
)

func TestBookAndShock(t *testing.T) {
	c := cfg()
	c.Cash = 2000
	c.DepositBP = 0
	b := Book{Config: c, Open: []Trade{{"USDRUBF", "2025-04-01", 10000}}}
	d := series(10000, 9500, 9000)
	*d.Bars[0].Funding = 100
	*d.Bars[1].Funding = 50
	*d.Bars[2].Funding = 25
	z, err := Assess(d, b, nil, []Shock{{"USDRUBF", -1000, 250000, 20000, 1}})
	if err != nil || z.Now.Equity != 925 || z.Now.NPR2 != 250 || z.Now.PnL != -1075 || z.Legs[0].BreakEven != 10075 || z.Then.Equity != -25 || z.Then.Margin != 2025 || z.Then.NPR2 != -1038 || z.Then.ToMinimum != 1038 {
		t.Fatal(z, err)
	}
	if z.Legs[0].Critical < 8729 || z.Legs[0].Critical > 8731 {
		t.Fatal(z.Legs[0])
	}
	q := []market.Quote{{Code: "USDRUBF", Date: "2025-04-04", Price: 9300}}
	z, err = Assess(d, b, q, nil)
	if err != nil || z.Now.Equity != 1225 || z.FundedUntil != "2025-04-03" {
		t.Fatal(z, err)
	}
	d.Bars[1].Funding = nil
	if _, err := Assess(d, b, q, nil); err == nil {
		t.Fatal("ignored missing funding")
	}
}
func TestShortAndEntryOnDifferentDate(t *testing.T) {
	c := cfg()
	c.Cash = 5000
	c.DepositBP = 0
	c.Positions = append(c.Positions, Position{"CNYRUBF", -2, 100000})
	b := Book{Config: c, Open: []Trade{{"USDRUBF", "2025-04-01", 10000}, {"CNYRUBF", "2025-04-02", 5500}}}
	d := series(10000, 10000, 10000)
	for _, x := range series(5000, 5600, 4900).Bars {
		x.Code = "CNYRUBF"
		*x.Funding = 10
		d.Bars = append(d.Bars, x)
	}
	z, err := Assess(d, b, nil, nil)
	if err != nil || z.Now.Move != 1200 || z.Now.Funding != -20 || z.Now.PnL != 1220 || z.Now.Margin != 2480 || z.Legs[1].Critical <= 4900 || z.Legs[1].BreakEven != 5510 {
		t.Fatal(z, err)
	}
}
