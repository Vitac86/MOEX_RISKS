package cache

import (
	"path/filepath"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

func liveNumber(v float64) *float64 { return &v }

const eventDate = "2026-08-31"
const eventStart = eventDate + "T09:05:00Z"
const eventMiddle = eventDate + "T09:07:00Z"
const eventEnd = eventDate + "T09:15:00Z"

func liveRates() []market.RiskLevel {
	var rows []market.RiskLevel
	for _, level := range []string{"H", "L", "M", "E"} {
		rows = append(rows, market.RiskLevel{Date: eventDate, Asset: "Si", Level: level, Stamp: eventDate + " 12:00:00", MR1: liveNumber(.15), MR2: liveNumber(.20), MR3: liveNumber(.30), LK1: liveNumber(100), LK2: liveNumber(200)})
	}
	return rows
}
func liveMarket() market.Snapshot {
	return market.Snapshot{Segment: "forts", Day: eventDate, Received: eventStart, Items: []market.Instrument{
		{Board: "RFUD", Code: "SiZ6", Asset: "Si", Expiry: "2026-12-18", Date: eventDate, IMTime: eventDate + " 11:21:00", Margin: liveNumber(12500.45)},
		{Board: "RFUD", Code: "SiH7", Asset: "Si", Expiry: "2027-03-18", Date: eventDate, Margin: liveNumber(12345.01)},
		{Board: "RFUD", Code: "XYZ", Asset: "AA", Date: eventDate},
		{Board: "TQBR", Code: "ABC", Asset: "BB", Date: eventDate, Margin: liveNumber(300)},
	}}
}
func TestRiskFirstChangeAndLatest(t *testing.T) {
	d := testRates(t)
	rates := liveRates()
	if n, err := d.RecordLevels(rates, eventStart); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	cursor, e := d.RiskCursor()
	if e != nil || cursor != 4 {
		t.Fatal(cursor, e)
	}
	rates[0].Stamp = eventDate + " 12:06:00"
	if n, err := d.RecordLevels(rates, eventMiddle); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	all, err := d.RiskHistory(market.RiskFilter{Level: "H"})
	if err != nil || len(all) != 1 || all[0].Previous != nil || all[0].Stamp != eventDate+" 12:00:00" || all[0].Observed != eventStart {
		t.Fatal(all, err)
	}
	last, err := d.RiskHistory(market.RiskFilter{Latest: true, Level: "H"})
	if err != nil || len(last) != 1 || last[0].Stamp != rates[0].Stamp || last[0].Observed != eventMiddle || last[0].FirstObserved != eventStart {
		t.Fatal(last, err)
	}
	rates[0].Stamp = eventDate + " 12:09:00"
	rates[0].MR1 = liveNumber(.18)
	rates[0].LK2 = liveNumber(400)
	if n, err := d.RecordLevels(rates, eventEnd); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	changes, err := d.RiskHistory(market.RiskFilter{After: cursor, ChangesOnly: true, Assets: []string{"Si"}})
	if err != nil || len(changes) != 1 {
		t.Fatal(changes, err)
	}
	row := changes[0]
	if row.Kind != "rates" || row.Level != "H" || row.Asset != "Si" || row.Code != "" || row.Previous == nil || *row.Previous.MR1 != .15 || *row.Current.MR1 != .18 || *row.Current.LK2 != 400 || row.Reason == "" {
		t.Fatal(row)
	}
	if _, n, err := d.RateCounts(); err != nil || n != 0 {
		t.Fatal("запись изменила исторический кэш", n, err)
	}
	if n, err := d.RecordLevels(liveRates(), eventStart); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if now, _ := d.RiskCursor(); now != row.ID {
		t.Fatal("возврат устаревшего снимка", now)
	}
}
func TestRiskPortfolioAndFilters(t *testing.T) {
	d := testRates(t)
	s := liveMarket()
	if n, err := d.RecordMarket(s); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := d.RecordLevels(liveRates(), eventStart); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	s.Items[0].Margin = liveNumber(13000.13)
	s.Items[0].IMTime = eventDate + " 12:07:00"
	s.Items[1].Margin = nil
	s.Received = eventEnd
	if n, err := d.RecordMarket(s); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r, err := d.RiskHistory(market.RiskFilter{Kind: "margin", ChangesOnly: true})
	if err != nil || len(r) != 1 || r[0].Code != "SiZ6" || r[0].Stamp != s.Items[0].IMTime || *r[0].Previous.Margin != 12500.45 || *r[0].Current.Margin != 13000.13 {
		t.Fatal(r, err)
	}
	for _, item := range []struct {
		f    market.RiskFilter
		want int
	}{
		{market.RiskFilter{}, 7},
		{market.RiskFilter{Codes: []string{}}, 0},
		{market.RiskFilter{Latest: true, Codes: []string{"SiZ6"}, Assets: []string{"Si"}, Level: "H"}, 2},
		{market.RiskFilter{Kind: "rates", Level: "E", Search: "sI"}, 1},
		{market.RiskFilter{Kind: "rates", Search: "%' OR 1=1 --"}, 0},
		{market.RiskFilter{ChangesOnly: true, Assets: []string{"Si"}}, 0},
		{market.RiskFilter{Search: "siz"}, 2},
		{market.RiskFilter{Search: "Si", Limit: 3}, 3},
		{market.RiskFilter{Before: r[0].ID, After: 2}, 4},
	} {
		if got, err := d.RiskHistory(item.f); err != nil || len(got) != item.want {
			t.Fatal(item, len(got), err)
		}
	}
	last, err := d.RiskHistory(market.RiskFilter{Latest: true, Codes: []string{"SiH7"}})
	if err != nil || len(last) != 1 || last[0].Observed != eventStart || last[0].Stamp != "" {
		t.Fatal(last, err)
	}
}
func TestRiskRejectMalformedNoPartialCommit(t *testing.T) {
	d := testRates(t)
	rows := liveRates()
	rows[1].MR1 = liveNumber(-1)
	if _, err := d.RecordLevels(rows, eventEnd); err == nil {
		t.Fatal("negative rate")
	}
	s := liveMarket()
	s.Items = append(s.Items, s.Items[0])
	if _, err := d.RecordMarket(s); err == nil {
		t.Fatal("duplicate code")
	}
	s = liveMarket()
	s.Archive = true
	if n, _ := d.RecordMarket(s); n != 0 {
		t.Fatal(n)
	}
	if _, err := d.RecordLevels(liveRates(), ""); err == nil {
		t.Fatal("no timestamp")
	}
	if cursor, err := d.RiskCursor(); cursor != 0 || err != nil {
		t.Fatal(cursor, err)
	}
	if _, err := d.RiskHistory(market.RiskFilter{Kind: "unknown"}); err == nil {
		t.Fatal("unknown filter")
	}
}
func TestRiskResumesAndSeparatesReusedCodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "observations.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := liveMarket()
	if _, err := d.RecordMarket(s); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s.Received = eventMiddle
	if n, err := d.RecordMarket(s); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	s.Items[0].Expiry = "2036-12-18"
	s.Items[0].Margin = liveNumber(12510)
	s.Received = eventEnd
	if n, err := d.RecordMarket(s); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	all, err := d.RiskHistory(market.RiskFilter{Codes: []string{"SiZ6"}})
	if err != nil || len(all) != 2 || all[0].Previous != nil || all[0].Expiry != "2036-12-18" {
		t.Fatal(all, err)
	}
	last, err := d.RiskHistory(market.RiskFilter{Latest: true, Codes: []string{"SiZ6"}})
	if err != nil || len(last) != 1 || last[0].Expiry != "2036-12-18" {
		t.Fatal(last, err)
	}
}
