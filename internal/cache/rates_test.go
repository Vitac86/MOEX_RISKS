package cache

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

func testRates(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "archive.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func dayRate(day, asset, level string) market.Rate {
	return market.Rate{Date: day, Asset: asset, Level: level, Stamp: day + " 10:00:00", PPM: 130000}
}

func TestAllAssetsSavedScopedQueriesAndCounts(t *testing.T) {
	d := testRates(t)
	const early = "2025-03-31"
	const later = "2025-04-01"
	const latest = "2025-04-02"
	nextDay := dayRate(latest, "BR", "H")
	nextDay.Stamp = "2025-04-03 00:01:00"
	us := dayRate(later, "USDRUBTOM", "L")
	revision := dayRate(later, "Si", "H")
	revision.Stamp = later + " 18:00:00"
	revision.PPM = 145000
	for day, rr := range map[string][]market.Rate{
		early:  {dayRate(early, "Si", "BASE")},
		later:  {dayRate(later, "Si", "H"), revision, us, dayRate(later, "SBRF", "L")},
		latest: {nextDay},
	} {
		if err := d.SaveRateDay(day, rr); err != nil {
			t.Fatal(err)
		}
	}
	a, b, err := d.RateCounts()
	if err != nil || a != 1 || b != 1 {
		t.Fatal(a, b, err)
	}
	data, err := d.Read()
	if err != nil || !slices.Equal(data.Rates, []market.Rate{us}) {
		t.Fatal(data, err)
	}
	rr, err := d.ReadRates([]string{"Si", "Si", "BR", "NOT_THERE"}, later, later)
	if err != nil || len(rr) != 2 || rr[0].PPM != 130000 || rr[1] != revision {
		t.Fatal(rr, err)
	}
	if rr, err := d.ReadRates([]string{"SI", "BR' OR 1=1 --"}, "", ""); err != nil || len(rr) > 0 {
		t.Fatal(rr, err)
	}
	if rr, err := d.ReadRates(nil, "", ""); err != nil || len(rr) > 0 {
		t.Fatal(rr, err)
	}
	if rr, err := d.ReadRates([]string{"Si", "SBRF"}, "", ""); err != nil || len(rr) != 4 {
		t.Fatal(rr, err)
	}
}

func TestRateCoverageTTLAndLegacyUpgrade(t *testing.T) {
	const early = "2025-03-31"
	const later = "2025-04-01"
	const latest = "2025-04-02"
	const missing = "2025-04-03"
	path := filepath.Join(t.TempDir(), "risk-v1.sqlite")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE rates(session TEXT NOT NULL,asset TEXT NOT NULL,level TEXT NOT NULL,updated TEXT NOT NULL,ppm INTEGER NOT NULL,PRIMARY KEY(session,asset,level,updated));
	INSERT INTO rates VALUES ('2025-03-31','USDRUBTOM','BASE','2025-03-31 12:00:00',150000), ('2025-04-01','USDRUBTOM','H','2025-04-01 16:50:00',140000);`)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if a, b, err := d.RateCounts(); err != nil || a != 1 || b != 1 {
		t.Fatal(a, b, err)
	}
	days := []string{early, latest, missing, later, later}
	check := func(level string, assets []string, want ...string) {
		t.Helper()
		got, err := d.NeededRateDays(days, assets, level)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s %v got %v %v, want %v", level, assets, got, err, want)
		}
	}
	check("FULL", []string{"USDRUBTOM"}, missing, latest)
	check("L", []string{"USDRUBTOM"}, missing, latest, later)
	check("FULL", []string{"SBRF", "USDRUBTOM"}, missing, latest, later, early)
	check("FIX", []string{"Si"})
	if err := d.SaveRateDay(latest, []market.Rate{dayRate(latest, "Si", "H")}); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveRateDay(missing, nil); err != nil {
		t.Fatal(err)
	}
	check("H", []string{"Si"}, later)
	check("H", []string{"SBRF"}, later)
	check("FULL", []string{"USDRUBTOM"})
	if _, err = d.db.Exec("UPDATE rate_sessions SET checked=1 WHERE checked>0"); err != nil {
		t.Fatal(err)
	}
	check("H", []string{"Si"}, missing, later)
	check("FULL", []string{"USDRUBTOM"}, missing, latest)
	check("H", []string{"SBRF"}, missing, latest, later)
}

func TestRateDayInvalidBatchRollsBack(t *testing.T) {
	d := testRates(t)
	const day = "2025-04-01"
	one := dayRate(day, "SBRF", "M")
	wrong := one
	wrong.Level = market.BaseLevel
	if err := d.SaveRateDay(day, []market.Rate{one, wrong}); err == nil {
		t.Fatal("wrong level accepted")
	}
	if v, err := d.NeededRateDays([]string{day}, []string{"SBRF"}, "M"); err != nil || len(v) != 1 {
		t.Fatal(v, err)
	}
	if err := d.SaveRateDay(day, []market.Rate{one}); err != nil {
		t.Fatal(err)
	}
	for _, rr := range [][]market.Rate{{one, one}, {one, wrong}, nil} {
		if err := d.SaveRateDay(day, rr); err == nil {
			t.Fatal("bad refresh accepted")
		}
		if got, err := d.ReadRates([]string{"SBRF"}, "", ""); err != nil || !slices.Equal(got, []market.Rate{one}) {
			t.Fatal(got, err)
		}
	}
}

func TestLegacyNeededDoesNotCountUnrelatedAssets(t *testing.T) {
	const day = "2025-04-01"
	data := market.Data{Bars: []market.Bar{{Date: day, Code: "USDRUBF"}}}
	for _, asset := range []string{"USDRUBTOM", "CNYRUBTOM", "EURRUBTOM", "SBRF"} {
		for _, level := range []string{"L", "M", "H", "E"} {
			data.Rates = append(data.Rates, dayRate(day, asset, level))
		}
	}
	if got := Needed(data, "", ""); len(got) != 0 {
		t.Fatalf("complete currency day unexpectedly retried: %v", got)
	}
	data.Rates = data.Rates[4:]
	if got := Needed(data, "", ""); !slices.Equal(got, []string{day}) {
		t.Fatalf("unrelated rates masked a missing asset: %v", got)
	}
}

func TestRateDayReplacesOnlyVerifiedSession(t *testing.T) {
	d := testRates(t)
	const day = "2025-04-01"
	const prior = "2025-03-31"
	if err := d.SaveRateDay(prior, []market.Rate{dayRate(prior, "SBRF", "BASE")}); err != nil {
		t.Fatal(err)
	}
	first := []market.Rate{dayRate(day, "SBRF", "H"), dayRate(day, "SBRF", "L"), dayRate(day, "BR", "M"), dayRate(day, "Si", "H")}
	if err := d.SaveRateDay(day, first); err != nil {
		t.Fatal(err)
	}
	// A null correction suppresses one pair in a verified new response.
	if err := d.SaveRateDay(day, first[1:]); err != nil {
		t.Fatal(err)
	}
	got, err := d.ReadRates([]string{"SBRF"}, "", "")
	if err != nil || !slices.Equal(got, []market.Rate{dayRate(prior, "SBRF", "BASE"), first[1]}) {
		t.Fatal(got, err)
	}
	if err := d.SaveRateDay(day, first[:1]); err == nil {
		t.Fatal("suspiciously truncated response accepted")
	}
	after, err := d.ReadRates([]string{"SBRF"}, "", "")
	if err != nil || !slices.Equal(got, after) {
		t.Fatal(after, err)
	}
}

func TestCheckedRatesReopenAndExpiredMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rates.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	recent := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	older := time.Now().UTC().AddDate(0, 0, -13).Format(time.DateOnly)
	for _, day := range []string{recent, older} {
		if err := d.SaveRateDay(day, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.db.Exec("UPDATE rate_sessions SET checked=?", time.Now().Add(-7*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.NeededRateDays([]string{recent, older}, []string{"SBRF"}, "FULL")
	if err != nil || !slices.Equal(got, []string{recent}) {
		t.Fatal(got, err)
	}
}
