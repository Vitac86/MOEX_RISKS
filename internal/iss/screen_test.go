package iss

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

const synthetic = `{"securities":{"columns":["SECID","BOARDID","MINSTEP","STEPPRICE","INITIALMARGIN","PREVPRICE","LASTTRADEDATE"],"data":[["A","RFUD",0.5,10,200,100,"2028-03-10"],["B","RFUD",1,1,null,90,"2028-03-11"]]},
 "marketdata":{"columns":["BOARDID","SECID","LAST","TRADEDATE","SETTLEPRICE","SWAPRATE","TIME"],"data":[["RFUD","B",null,"2025-03-10",94,null,"12:00:00"],["RFUD","A",105,"2025-03-10",106,0,"12:01:00"]]}}`

func TestJoinByCodeAndBoard(t *testing.T) {
	c := fake(func(r *http.Request) string {
		if r.URL.Host != "iss.moex.com" || r.URL.Scheme != "https" || r.URL.Path != "/iss/engines/futures/markets/forts/securities.json" {
			t.Fatal(r.URL)
		}
		return synthetic
	})
	s, err := c.Screen(t.Context(), "forts")
	if err != nil || len(s.Items) != 2 || s.Day != "2025-03-10" {
		t.Fatal(s, err)
	}
	a, b := s.Items[0], s.Items[1]
	if *a.Price != 105 || a.Basis != "LAST" || *a.Tick != 10 || *a.Margin != 200 || *a.Funding != 0 || *b.Price != 94 || b.Basis != "SETTLEPRICE" || b.Margin != nil || b.Funding != nil {
		t.Fatal(a, b)
	}
	if _, err = c.Screen(t.Context(), "../anything"); err == nil {
		t.Fatal("route")
	}
}
func TestScreenRejectsDuplicateAndTruncated(t *testing.T) {
	for _, v := range []string{strings.ReplaceAll(synthetic, `"B"`, `"A"`), strings.ReplaceAll(synthetic, "2025-03-10", ""), strings.Replace(synthetic, `"securities":`, `"securities.cursor":{"columns":["INDEX","TOTAL"],"data":[[0,8]]},"securities":`, 1)} {
		c := fake(func(*http.Request) string { return v })
		if _, err := c.Screen(t.Context(), "forts"); err == nil {
			t.Fatal(v)
		}
	}
}
func TestSeriesPaginates(t *testing.T) {
	c := fake(func(r *http.Request) string {
		i := 0
		if r.URL.Query().Get("start") == "1" {
			i = 1
		}
		return fmt.Sprintf(`{"history":{"columns":["TRADEDATE","SECID","BOARDID","SETTLEPRICE","SWAPRATE"],"data":[["2025-03-0%d","A","RFUD",103,null]]},"history.cursor":{"columns":["INDEX","TOTAL"],"data":[[%d,2]]}}`, i+1, i)
	})
	l := market.Instrument{Code: "A", Board: "RFUD", Segment: "forts"}
	r, err := c.Series(t.Context(), l, "2025-03-01", "2025-03-02")
	if err != nil || len(r) != 2 || r[1].Funding != nil || *r[0].Price != 103 {
		t.Fatal(r, err)
	}
	l.Code = "../A"
	if _, err = c.Series(t.Context(), l, "2025-03-01", "2025-03-02"); err == nil {
		t.Fatal("unsafe security code")
	}
}

func TestRejectTruncatedMarketdataCursor(t *testing.T) {
	raw := strings.Replace(synthetic, `"marketdata":`, `"marketdata.cursor":{"columns":["INDEX","TOTAL"],"data":[[0,3]]},"marketdata":`, 1)
	c := fake(func(*http.Request) string { return raw })
	if _, err := c.Screen(t.Context(), "forts"); err == nil {
		t.Fatal("marketdata cursor announced three rows, received only two")
	}
}
func TestJoinAcrossRFUDPages(t *testing.T) {
	c := fake(func(r *http.Request) string {
		i := r.URL.Query().Get("start")
		if i != "0" && i != "1" {
			t.Fatal(i)
		}
		code, tick := "A", "B"
		if i == "1" {
			code, tick = tick, code
		}
		return fmt.Sprintf(`{"securities":{"columns":["SECID","BOARDID","MINSTEP","STEPPRICE","INITIALMARGIN"],"data":[["%s","RFUD",1,2,null]]},"securities.cursor":{"columns":["INDEX","TOTAL"],"data":[[%s,2]]},"marketdata":{"columns":["BOARDID","SECID","TRADEDATE","LAST"],"data":[["RFUD","%s","2025-03-10",100]]},"marketdata.cursor":{"columns":["INDEX","TOTAL"],"data":[[%s,2]]}}`, code, i, tick, i)
	})
	s, err := c.Screen(t.Context(), "forts")
	if err != nil || len(s.Items) != 2 || s.Items[0].Price == nil || s.Items[1].Price == nil || s.Items[1].Margin != nil {
		t.Fatal(err)
	}
}
