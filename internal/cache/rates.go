package cache

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Match market.Rate.Usable. An update from the next calendar day can be
// retained for audit, but cannot make the earlier trading session usable.
const usableSQL = `ppm BETWEEN 1 AND 5000000 AND updated<>'' AND updated<=session||' 23:59:59'
 AND ((session<? AND level='BASE') OR (session>=? AND level IN ('H','M','L','E')))`

// Pre-upgrade rows cover only the original assets. They are still useful
// for those assets but prove nothing about coverage of the rest of RFUD.
func migrateRates(db *sql.DB) error {
	var populated bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM rate_sessions)").Scan(&populated); err != nil || populated {
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO rate_sessions(session,checked,usable)
 SELECT session,0,MAX(`+usableSQL+`) FROM rates GROUP BY session`, market.CategoryStart, market.CategoryStart)
	return err
}

// RateCounts reads one small record per date, regardless of the size of RFUD.
func (d *DB) RateCounts() (base, category int, err error) {
	err = d.db.QueryRow(`SELECT COUNT(*) FILTER (WHERE session<?), COUNT(*) FILTER (WHERE session>=?)
 FROM rate_sessions WHERE usable=1`, market.CategoryStart, market.CategoryStart).Scan(&base, &category)
	return
}

// SaveRates is the legacy sparse update. It must never be used as proof of
// a complete ISS download, even if all original currencies are present.
func (d *DB) SaveRates(day string, rates []market.Rate) error {
	if len(rates) == 0 {
		return errors.New("пустой список ставок")
	}
	return d.saveRates(day, rates, false)
}

// SaveRateDay publishes one validated, fully paged limits/rclimits response.
// Nil denotes a confirmed empty day, never a transport or parsing error.
// The session marker and rows are committed in the same transaction.
func (d *DB) SaveRateDay(day string, rates []market.Rate) error {
	return d.saveRates(day, rates, true)
}

func (d *DB) saveRates(day string, rates []market.Rate, full bool) error {
	if !market.Date(day) {
		return errors.New("неверная дата ставки")
	}
	pairs := make(map[[2]string]struct{}, len(rates))
	for _, r := range rates {
		if r.Date != day || (day < market.CategoryStart && r.Level != market.BaseLevel) ||
			(day >= market.CategoryStart && !market.Category(r.Level)) ||
			r.Asset == "" || r.PPM <= 0 || r.PPM > 5_000_000 {
			return fmt.Errorf("неверные параметры ставки за %s", day)
		}
		if _, err := time.Parse(time.DateTime, r.Stamp); err != nil {
			return fmt.Errorf("неверная дата обновления ставки за %s", day)
		}
		pairs[[2]string{r.Asset, r.Level}] = struct{}{}
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var checked int64
	if full {
		// A cursor can itself be stale. Preserve a previously sound session
		// on a suspicious collapse of the set of published asset/level pairs.
		var previous int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM (SELECT DISTINCT asset,level FROM rates WHERE session=?)`, day).Scan(&previous); err != nil {
			return err
		}
		if previous > 0 && len(pairs)*2 <= previous {
			return fmt.Errorf("неполное обновление ставок за %s, сохранён предыдущий снимок", day)
		}
		if _, err = tx.Exec("DELETE FROM rates WHERE session=?", day); err != nil {
			return err
		}
		checked = time.Now().Unix()
	} else {
		for key := range pairs {
			if _, err = tx.Exec("DELETE FROM rates WHERE session=? AND asset=? AND level=?", day, key[0], key[1]); err != nil {
				return err
			}
		}
	}
	st, err := tx.Prepare("INSERT INTO rates(session,asset,level,updated,ppm) VALUES(?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range rates {
		if _, err = st.Exec(day, r.Asset, r.Level, r.Stamp, r.PPM); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO rate_sessions(session,checked,usable)
 VALUES (?,?,EXISTS (SELECT 1 FROM rates WHERE session=? AND `+usableSQL+`))`, day, checked, day, market.CategoryStart, market.CategoryStart)
	if err != nil {
		return err
	}
	return tx.Commit()
}

type rateReader interface {
	Query(string, ...any) (*sql.Rows, error)
}

// ReadRates returns only the requested assets, with all revisions for
// engine-side cutoff selection. The asset code is case sensitive (e.g. Si).
func (d *DB) ReadRates(assets []string, from, to string) ([]market.Rate, error) {
	return readRates(d.db, assets, from, to)
}

func readRates(db rateReader, assets []string, from, to string) ([]market.Rate, error) {
	if len(assets) == 0 {
		return nil, nil
	}
	if from != "" && !market.Date(from) || to != "" && (!market.Date(to) || from > to) {
		return nil, errors.New("неверный период ставок")
	}
	if to == "" {
		to = "9999-12-31"
	}
	args := make([]any, 0, len(assets)+2)
	for _, asset := range assets {
		args = append(args, asset)
	}
	args = append(args, from, to)
	q := `SELECT session,asset,level,updated,ppm FROM rates
 WHERE asset IN (?` + strings.Repeat(",?", len(assets)-1) + `) AND session BETWEEN ? AND ?
 ORDER BY asset,session,level,updated`
	rs, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []market.Rate
	for rs.Next() {
		var r market.Rate
		if err = rs.Scan(&r.Date, &r.Asset, &r.Level, &r.Stamp, &r.PPM); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rs.Err()
}

// Missing pairs after a successful full fetch usually mean the instrument
// was not listed yet. Recheck recent gaps more frequently than old archives.
func retryAfter(day string, now time.Time) time.Duration {
	date, _ := time.Parse(time.DateOnly, day)
	switch age := now.Sub(date); {
	case age < 7*24*time.Hour:
		return 6 * time.Hour
	case age < 30*24*time.Hour:
		return 7 * 24 * time.Hour
	default:
		return 30 * 24 * time.Hour
	}
}

// NeededRateDays orders unique missing dates newest first. A fresh marker
// avoids repeated archive requests for absent assets. An expired marker alone
// never forces a refetch if all requested pairs are already present.
func (d *DB) NeededRateDays(days, assets []string, level string) ([]string, error) {
	if level == "FIX" || len(days) == 0 || len(assets) == 0 {
		return nil, nil
	}
	if !market.Category(level) && level != market.FullHistory && level != market.BaseLevel {
		return nil, errors.New("неизвестный режим ставок")
	}
	want := make(map[string]bool, len(assets))
	for _, asset := range assets {
		if asset != "" {
			want[asset] = true
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	levels := make(map[string]string, len(days))
	from, to := "9999-12-31", ""
	for _, day := range days {
		if !market.Date(day) {
			return nil, errors.New("неверная дата сессии")
		}
		if day < market.First {
			continue
		}
		l := market.RateLevel(level, day)
		if level == market.BaseLevel && day < market.CategoryStart {
			l = market.BaseLevel
		}
		if l == "" {
			continue
		}
		levels[day] = l
		from, to = min(from, day), max(to, day)
	}
	if len(levels) == 0 {
		return nil, nil
	}
	now := time.Now()
	rs, err := d.db.Query("SELECT session,checked FROM rate_sessions WHERE session BETWEEN ? AND ? AND checked>0", from, to)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var day string
		var stamp int64
		if err = rs.Scan(&day, &stamp); err != nil {
			return nil, err
		}
		if elapsed := now.Sub(time.Unix(stamp, 0)); elapsed >= 0 && elapsed < retryAfter(day, now) {
			delete(levels, day)
		}
	}
	if err = rs.Err(); err != nil {
		return nil, err
	}
	if len(levels) == 0 {
		return nil, nil
	}
	// A pre-upgrade or expired snapshot may already cover the selection.
	// Restrict the indexed read to the still-unchecked date range.
	from, to = "9999-12-31", ""
	for day := range levels {
		from, to = min(from, day), max(to, day)
	}
	saved, err := d.ReadRates(assets, from, to)
	if err != nil {
		return nil, err
	}
	found := make(map[string]map[string]bool, len(levels))
	for _, r := range saved {
		if r.Level != levels[r.Date] || !want[r.Asset] || !r.Usable() {
			continue
		}
		if found[r.Date] == nil {
			found[r.Date] = map[string]bool{}
		}
		found[r.Date][r.Asset] = true
	}
	var pending []string
	for day := range levels {
		if len(found[day]) < len(want) {
			pending = append(pending, day)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(pending)))
	return pending, nil
}
