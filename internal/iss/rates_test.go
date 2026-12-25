package iss

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRatesAllAssetsAndVersions(t *testing.T) {
	const page = `{"rclimits":{"columns":["tradedate","assetcode","level","mr1","updatetime"],"data":[%s]},"rclimits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[%s,4,2]]}}`
	const a = `["2025-05-06","IMOEX","H",0.11,"2025-05-05 17:30:02"],["2025-05-06","Si","E",0.21,"2025-05-06 18:00:00"]`
	const b = `["2025-05-06","IMOEX","H",0.09,"2025-05-06 18:15:02"],["2025-05-06","BR","L",0.31,"2025-05-06 08:50:00"]`
	c := fake(func(req *http.Request) string {
		start := req.URL.Query().Get("start")
		switch start {
		case "0":
			return fmt.Sprintf(page, a, start)
		case "2":
			return fmt.Sprintf(page, b, start)
		default:
			t.Fatalf("bad offset %q", start)
			return ""
		}
	})
	r, err := c.Rates(t.Context(), "2025-05-06")
	if err != nil || len(r) != 4 || r[0].Asset != "IMOEX" || r[1].Asset != "Si" || r[2].PPM != 90000 || r[3].Level != "L" {
		t.Fatal(r, err)
	}
}

func TestRatesRejectDamagedPairKeepOtherSeries(t *testing.T) {
	const sample = `{"rclimits":{"columns":["tradedate","assetcode","level","mr1","updatetime"],"data":[
		["2025-05-06","IMOEX","H",0.11,"2025-05-05 17:30:02"],
		["2025-05-06","IMOEX","H",%s,"2025-05-06 12:34:00"],
		["2025-05-06","IMOEX","E",0.14,"2025-05-05 17:30:02"],
		["2025-05-06","SBRF","M",0.25,"2025-05-05 17:30:02"],
		["2025-05-06","NG","L",0.17,"bad timestamp"]
	]},"rclimits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[0,5,1000]]}}`
	for _, value := range []string{"null", "0", "-0.2", "6", "0.1234567", `"unknown"`} {
		c := fake(func(*http.Request) string { return fmt.Sprintf(sample, value) })
		r, err := c.Rates(t.Context(), "2025-05-06")
		if err != nil || len(r) != 2 || r[0].Asset != "IMOEX" || r[0].Level != "E" || r[1].Asset != "SBRF" {
			t.Fatal(r, err)
		}
	}
}

func TestRatesNoCacheOnBrokenResponse(t *testing.T) {
	const valid = `{"limits":{"columns":["TRADEDATE","ASSETCODE","MR1","UPDATETIME"],"data":[["2024-03-01","BR",0.14,"2024-03-01 00:01:02"]]},"limits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[0,1,1000]]}}`
	for _, s := range []string{
		strings.Replace(valid, "MR1", "MR2", 1),
		strings.Replace(valid, "0.14", "-100.5", 1),
		strings.Replace(valid, "0,1,1000", "0,3,1000", 1),
		strings.Replace(valid, "2024-03-01", "2024-03-02", 1),
	} {
		c := fake(func(*http.Request) string { return s })
		if _, err := c.Rates(t.Context(), "2024-03-01"); err == nil || errors.Is(err, ErrNoRates) {
			t.Fatal("bad archive classified as complete", err)
		}
	}
	const empty = `{"limits":{"columns":["TRADEDATE","ASSETCODE","MR1","UPDATETIME"],"data":[]},"limits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[0,0,1000]]}}`
	c := fake(func(*http.Request) string { return empty })
	if _, err := c.Rates(t.Context(), "2024-03-01"); !errors.Is(err, ErrNoRates) {
		t.Fatal(err)
	}
}
