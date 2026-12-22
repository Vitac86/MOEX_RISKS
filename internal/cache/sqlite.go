// Package cache owns the local, recoverable cache. No network calls in transactions.
package cache

import (
	"database/sql"
	"fmt"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	_ "modernc.org/sqlite"
	"sort"
)

type DB struct{ db *sql.DB }

func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
 PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS desk(name TEXT PRIMARY KEY, payload BLOB NOT NULL, version INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS quotes(
  code TEXT NOT NULL, session TEXT NOT NULL, price INTEGER, funding INTEGER,
  PRIMARY KEY(code,session));
 CREATE TABLE IF NOT EXISTS rates(
  session TEXT NOT NULL, asset TEXT NOT NULL, level TEXT NOT NULL,
  updated TEXT NOT NULL, ppm INTEGER NOT NULL,
  PRIMARY KEY(session,asset,level,updated));`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db}, nil
}

func (d *DB) Close() error { return d.db.Close() }

// SaveBars requires a full overlapping response, including existing dates.
// A partial or damaged refresh must not erase a valid historical session.
func (d *DB) SaveBars(code, from, to string, bars []market.Bar) error {
	if len(bars) == 0 {
		return fmt.Errorf("пустая выгрузка")
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	incoming := map[string]market.Bar{}
	for _, b := range bars {
		if b.Code != code || b.Date < from || b.Date > to || incoming[b.Date].Date != "" {
			return fmt.Errorf("нарушены границы выгрузки %s", code)
		}
		incoming[b.Date] = b
	}
	existing, err := tx.Query("SELECT session,price,funding FROM quotes WHERE code=? AND session BETWEEN ? AND ?", code, from, to)
	if err != nil {
		return err
	}
	defer existing.Close()
	for existing.Next() {
		var day string
		var p, f *int64
		if err := existing.Scan(&day, &p, &f); err != nil {
			return err
		}
		b, ok := incoming[day]
		if !ok || p != nil && b.Price == nil || f != nil && b.Funding == nil {
			return fmt.Errorf("неполное обновление %s за %s, сохранены предыдущие данные", code, day)
		}
	}
	if err = existing.Err(); err != nil {
		return err
	}
	st, err := tx.Prepare("INSERT OR REPLACE INTO quotes(code,session,price,funding) VALUES(?,?,?,?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for _, b := range bars {
		if _, err = st.Exec(code, b.Date, b.Price, b.Funding); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (d *DB) SaveRates(day string, rates []market.Rate) error {
	if len(rates) == 0 {
		return fmt.Errorf("пустой список ставок")
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A partial response for one asset must not erase the other stored series.
	replaced := map[[2]string]bool{}
	for _, r := range rates {
		if r.Date != day || (day < market.CategoryStart && r.Level != market.BaseLevel) || (day >= market.CategoryStart && !market.Category(r.Level)) {
			return fmt.Errorf("источник или дата ставки не соответствует запросу")
		}
		key := [2]string{r.Asset, r.Level}
		if !replaced[key] {
			if _, err = tx.Exec("DELETE FROM rates WHERE session=? AND asset=? AND level=?", day, r.Asset, r.Level); err != nil {
				return err
			}
			replaced[key] = true
		}
		if _, err = tx.Exec("INSERT INTO rates VALUES(?,?,?,?,?)", day, r.Asset, r.Level, r.Stamp, r.PPM); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (d *DB) Read() (market.Data, error) {
	var data market.Data
	tx, err := d.db.Begin()
	if err != nil {
		return data, err
	}
	defer tx.Rollback()
	q, err := tx.Query("SELECT session,code,price,funding FROM quotes ORDER BY session,code")
	if err != nil {
		return data, err
	}
	defer q.Close()
	for q.Next() {
		var b market.Bar
		if err = q.Scan(&b.Date, &b.Code, &b.Price, &b.Funding); err != nil {
			return data, err
		}
		data.Bars = append(data.Bars, b)
	}
	if err = q.Err(); err != nil {
		return data, err
	}
	rs, err := tx.Query("SELECT session,asset,level,updated,ppm FROM rates")
	if err != nil {
		return data, err
	}
	defer rs.Close()
	for rs.Next() {
		var r market.Rate
		if err = rs.Scan(&r.Date, &r.Asset, &r.Level, &r.Stamp, &r.PPM); err != nil {
			return data, err
		}
		data.Rates = append(data.Rates, r)
	}
	if err = rs.Err(); err != nil {
		return data, err
	}
	return data, tx.Commit()
}

// Needed returns newest dates first. Incomplete historical days can be retried.
func Needed(data market.Data, from, to string) []string {
	present := map[string]map[string]bool{}
	for _, r := range data.Rates {
		if !r.Usable() {
			continue
		}
		if present[r.Date] == nil {
			present[r.Date] = map[string]bool{}
		}
		present[r.Date][r.Asset+r.Level] = true
	}
	var dates []string
	seen := map[string]bool{}
	for _, b := range data.Bars {
		day := b.Date
		if seen[day] || day < market.First || day < from || to != "" && day > to {
			continue
		}
		if day < market.CategoryStart {
			if present[day][market.Assets[b.Code]+market.BaseLevel] {
				continue
			}
		} else if len(present[day]) == len(market.Codes)*4 {
			continue
		}
		seen[day] = true
		dates = append(dates, day)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates
}
