package cache

import (
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"path/filepath"
	"testing"
)

func TestCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tmp.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const first = "2025-04-02"
	const last = "2025-04-03"
	const usd = "USDRUBF"
	price, zero := int64(10000), int64(0)
	bars := []market.Bar{{Date: first, Code: usd, Price: &price, Funding: &zero}, {Date: last, Code: usd, Price: &price, Funding: &zero}}
	for i := 0; i < 2; i++ {
		if err = db.SaveBars(usd, first, last, bars); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.SaveBars(usd, first, last, bars[:1]); err == nil {
		t.Fatal("dropped date accepted")
	}
	bars[0].Funding = nil
	if err = db.SaveBars(usd, first, last, bars); err == nil {
		t.Fatal("lost existing zero funding")
	}
	rates := []market.Rate{}
	for _, a := range market.Assets {
		for _, l := range "LMHE" {
			rates = append(rates, market.Rate{Date: last, Asset: a, Level: string(l), Stamp: last + " 15:10:00", PPM: 100000})
		}
	}
	if err = db.SaveRates(last, rates); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveRates(last, append(rates, rates[0])); err == nil {
		t.Fatal("duplicate not rolled back")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	d, err := db.Read()
	if err != nil || len(d.Bars) != 2 || len(d.Rates) != 12 || d.Bars[0].Funding == nil || *d.Bars[0].Funding != 0 {
		t.Fatal(d, err)
	}
	if n := Needed(d, first, last); len(n) != 1 || n[0] != first {
		t.Fatal(n)
	}
}

func TestBaseRatesUpgradeAndPartialRefresh(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	day := "2025-03-31"
	for _, code := range []string{"USDRUBF", "CNYRUBF"} {
		if err = db.SaveBars(code, day, day, []market.Bar{{Date: day, Code: code}}); err != nil {
			t.Fatal(err)
		}
		r := market.Rate{Date: day, Asset: market.Assets[code], Level: "BASE", PPM: 120000, Stamp: day + " 08:00:00"}
		if err = db.SaveRates(day, []market.Rate{r}); err != nil {
			t.Fatal(err)
		}
		r.Level = "H"
		if err = db.SaveRates(day, []market.Rate{r}); err == nil {
			t.Fatal("pre-category H accepted")
		}
	}
	d, err := db.Read()
	if err != nil || len(d.Rates) != 2 || len(Needed(d, "", "")) != 0 {
		t.Fatal(err, d)
	}
	d.Rates[0].Stamp = "2025-04-01 00:01:00"
	if n := Needed(d, "", ""); len(n) != 1 || n[0] != day {
		t.Fatal(n)
	}
}
