package iss

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
)

const shareDividendArchive = `{"dividends":{"columns":["secid","registryclosedate","value","currencyid"],"data":[["SBER","2024-07-01",1.5,"SUR"],["SBER","2025-07-02",2.25,"RUB"]]}}`

func TestDividendsShares(t *testing.T) {
	for code, asset := range map[string]string{"SBERF": "SBER", "GAZPF": "GAZP"} {
		c := fake(func(r *http.Request) string {
			q := r.URL.Query()
			if r.URL.Scheme != "https" || r.URL.Host != "iss.moex.com" || r.URL.Path != "/iss/securities/"+asset+"/dividends.json" || q.Has("from") || q.Has("till") {
				t.Fatal(r.URL)
			}
			return strings.ReplaceAll(shareDividendArchive, "SBER", asset)
		})
		got, err := c.Dividends(t.Context(), code, "2025-07-02", "2025-07-02")
		if err != nil || !maps.Equal(got, map[string]float64{"2025-07-02": 2.25}) {
			t.Fatal(code, got, err)
		}
		got, err = c.Dividends(t.Context(), code, "2024-07-02", "2025-07-01")
		if err != nil || got == nil || len(got) != 0 {
			t.Fatal(code, got, err)
		}
	}
}

func TestDividendsSharesCursor(t *testing.T) {
	c := fake(func(r *http.Request) string {
		offset := r.URL.Query().Get("start")
		if offset != "0" && offset != "1" {
			t.Fatal(r.URL)
		}
		return fmt.Sprintf(`{"dividends":{"columns":["SECID","VALUE","CURRENCYID","REGISTRYCLOSEDATE"],"data":[["GAZP",1.1,"RUB","2025-06-1%s"]]},"dividends.cursor":{"columns":["INDEX","TOTAL"],"data":[[%s,2]]}}`, offset, offset)
	})
	got, err := c.Dividends(t.Context(), "GAZPF", "2025-06-01", "2025-06-30")
	if err != nil || !maps.Equal(got, map[string]float64{"2025-06-10": 1.1, "2025-06-11": 1.1}) {
		t.Fatal(got, err)
	}
}

const indexDividendPage = `{"history":{"columns":["TRADEDATE","SECID","CLOSE"],"data":[["2025-06-%s","IMOEXDIV",%s]]},"history.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[%s,2,1]]}}`

func TestDividendsIndex(t *testing.T) {
	c := fake(func(r *http.Request) string {
		q := r.URL.Query()
		if r.URL.Path != "/iss/history/engines/stock/markets/index/securities/IMOEXDIV.json" || q.Get("from") != "2025-06-06" || q.Get("till") != "2025-06-09" {
			t.Fatal(r.URL)
		}
		if q.Get("start") == "0" {
			return fmt.Sprintf(indexDividendPage, "06", "0", "0")
		}
		return fmt.Sprintf(indexDividendPage, "09", "1.2345", "1")
	})
	got, err := c.Dividends(t.Context(), "IMOEXF", "2025-06-06", "2025-06-09")
	if err != nil || !maps.Equal(got, map[string]float64{"2025-06-06": 0, "2025-06-09": 1.2345}) {
		t.Fatal(got, err)
	}
}

func TestDividendsRejectBrokenShares(t *testing.T) {
	for _, raw := range []string{
		"{}", `{"dividends":{"columns":["secid","registryclosedate","value","currencyid"],"data":[]}}`,
		strings.Replace(shareDividendArchive, "RUB", "USD", 1),
		strings.Replace(shareDividendArchive, "SUR", "", 1),
		strings.Replace(shareDividendArchive, "SBER", "GAZP", 1),
		strings.Replace(shareDividendArchive, "2024-07-01", "2025-07-02", 1),
		strings.Replace(shareDividendArchive, "2024-07-01", "2024-02-30", 1),
		strings.Replace(shareDividendArchive, "1.5", "null", 1),
		strings.Replace(shareDividendArchive, "2.25", "-1", 1),
		strings.Replace(shareDividendArchive, "currencyid", "currency", 1),
		strings.Replace(shareDividendArchive, "value", "another", 1),
		strings.Replace(shareDividendArchive, `"dividends":`, `"dividends.cursor":{"columns":["INDEX","TOTAL"],"data":[[0,3]]},"dividends":`, 1),
	} {
		c := fake(func(*http.Request) string { return raw })
		got, err := c.Dividends(t.Context(), "SBERF", "2025-07-01", "2025-07-03")
		if err == nil || got != nil {
			t.Fatal("accepted incomplete archive", raw)
		}
	}
}

func TestDividendsRejectBrokenIndex(t *testing.T) {
	good := fmt.Sprintf(indexDividendPage, "09", "1.2", "1")
	for _, raw := range []string{
		"{}", `{"history":{"columns":["TRADEDATE","SECID","CLOSE"],"data":[]},"history.cursor":{"columns":["INDEX","TOTAL"],"data":[[1,2]]}}`,
		strings.Replace(good, "IMOEXDIV", "IMOEX", 1),
		strings.Replace(good, "CLOSE", "OPEN", 1),
		strings.Replace(good, "1.2", "null", 1),
		strings.Replace(good, "1.2", "-1", 1),
		strings.Replace(good, "2025-06-09", "2025-06-06", 1),
		strings.Replace(good, "2025-06-09", "2025-06-10", 1),
		strings.Replace(good, "2025-06-09", "2025-06-31", 1),
		fmt.Sprintf(indexDividendPage, "09", "1", "0"),
	} {
		c := fake(func(r *http.Request) string {
			if r.URL.Query().Get("start") == "0" {
				return fmt.Sprintf(indexDividendPage, "06", "0", "0")
			}
			return raw
		})
		got, err := c.Dividends(t.Context(), "IMOEXF", "2025-06-06", "2025-06-09")
		if err == nil || got != nil {
			t.Fatal("accepted incomplete history", raw)
		}
	}
}

func TestDividendsValidationBeforeRequest(t *testing.T) {
	c := fake(func(r *http.Request) string { t.Fatal(r.URL); return "" })
	for _, in := range [][3]string{
		{"USDRUBF", "2025-01-01", "2025-01-02"},
		{"../SBERF", "2025-01-01", "2025-01-02"},
		{"IMOEXF", "2025-02-30", "2025-03-01"},
		{"SBERF", "2025-07-02", "2025-07-01"},
	} {
		if _, err := c.Dividends(t.Context(), in[0], in[1], in[2]); err == nil {
			t.Fatal(in)
		}
	}
}
