package iss

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const rcBlock = `{"rclimits":{"columns":["TRADEDATE","ASSETCODE","LEVEL","MR1","MR2","MR3","LK1","LK2","UPDATETIME"],"data":[%s]},"rclimits.cursor":{"columns":["INDEX","TOTAL"],"data":[[%d,%d]]}}`
const rcRow = `["2026-12-18","Si","H",0.12,0.16,0.28,1000,3000,"2026-12-18 12:00:00"]`

func TestRiskLevelsLivePages(t *testing.T) {
	rows := []string{rcRow,
		strings.NewReplacer("0.12", "0.135001", "12:00:00", "12:12:00").Replace(rcRow),
		strings.Replace(rcRow, "2026-12-18 12:00:00", "2026-12-19 00:01:00", 1),
		strings.Replace(rcRow, `"H"`, `"L"`, 1),
		strings.Replace(rcRow, `"H"`, `"M"`, 1),
		strings.NewReplacer(`"H"`, `"E"`, "0.16", "null", "1000", "0", "3000", "null").Replace(rcRow),
	}
	c := fake(func(req *http.Request) string {
		q := req.URL.Query()
		if req.URL.Host != "iss.moex.com" || req.URL.Path != "/iss/rms/engines/futures/objects/rclimits.json" ||
			q.Get("date") != "2026-12-18" || !strings.Contains(strings.ToUpper(q.Get("rclimits.columns")), "LK2") {
			t.Fatal(req.URL)
		}
		offset := 0
		if q.Get("start") == "3" {
			offset = 3
		} else if q.Get("start") != "0" {
			t.Fatal(q)
		}
		return fmt.Sprintf(rcBlock, strings.Join(rows[offset:offset+3], ","), offset, len(rows))
	})
	out, err := c.RiskLevels(t.Context(), "2026-12-18")
	if err != nil || len(out) != 4 {
		t.Fatal(out, err)
	}
	got := map[string]bool{}
	for _, r := range out {
		if r.Asset != "Si" || r.Date != "2026-12-18" || r.MR3 == nil || *r.MR3 != 0.28 {
			t.Fatal(r)
		}
		if r.Level == "H" && (r.Stamp != "2026-12-18 12:12:00" || r.MR1 == nil || *r.MR1 != 0.135001) {
			t.Fatal(r)
		}
		if r.Level == "E" && (r.MR2 != nil || r.LK2 != nil || r.LK1 == nil || *r.LK1 != 0) {
			t.Fatal(r)
		}
		got[r.Level] = true
	}
	if !got["E"] || !got["L"] || !got["M"] || !got["H"] {
		t.Fatal(got)
	}
}
func TestRiskLevelsIgnoreBrokenResponses(t *testing.T) {
	data := fmt.Sprintf(rcBlock, rcRow, 0, 1)
	for _, bad := range []string{
		strings.Replace(data, "LK2", "OTHER", 1),
		strings.Replace(data, "1000", "-1", 1),
		strings.Replace(data, "0.16", `"x"`, 1),
		strings.Replace(data, "0.12", "0.1234567", 1),
		strings.Replace(data, "12:00:00", "37:12:56", 1),
		strings.Replace(data, "12-18", "12-17", 1),
		strings.Replace(data, `"H"`, `"U"`, 1),
		fmt.Sprintf(rcBlock, rcRow+","+rcRow, 0, 2),
		fmt.Sprintf(rcBlock, rcRow, 0, 2),
		fmt.Sprintf(rcBlock, "", 0, 0),
	} {
		c := fake(func(*http.Request) string { return bad })
		if _, err := c.RiskLevels(t.Context(), "2026-12-18"); err == nil {
			t.Errorf("принят неполный ответ %s", bad)
		}
	}
}
