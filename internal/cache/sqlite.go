// Package cache owns the local, recoverable cache. No network calls in transactions.
package cache

import (
	"database/sql"
	"fmt"
	"sort"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
	_ "modernc.org/sqlite"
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
  PRIMARY KEY(session,asset,level,updated));
 CREATE INDEX IF NOT EXISTS rates_by_asset ON rates(asset,session);
 CREATE TABLE IF NOT EXISTS rate_sessions(
  session TEXT PRIMARY KEY, checked INTEGER NOT NULL, usable INTEGER NOT NULL);`)
	if err == nil {
		err = migrateRates(db)
	}
	if err == nil {
		err = migrateRisk(db)
	}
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
	// Keep the legacy currency view small even with years of RFUD rates.
	assets := make([]string, 0, len(market.Codes))
	for _, code := range market.Codes {
		assets = append(assets, market.Assets[code])
	}
	data.Rates, err = readRates(tx, assets, "", "")
	if err != nil {
		return data, err
	}
	return data, tx.Commit()
}

// Needed is the legacy currency-only download plan. Extra RFUD rates
// cannot stand in for one of the required currency and category pairs.
func Needed(data market.Data, from, to string) []string {
	currencies := map[string]bool{}
	for _, code := range market.Codes {
		currencies[market.Assets[code]] = true
	}
	present := map[string]map[string]bool{}
	for _, r := range data.Rates {
		if !currencies[r.Asset] || !r.Usable() {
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
		if market.Assets[b.Code] == "" || seen[day] || day < market.First || day < from || to != "" && day > to {
			continue
		}
		if day < market.CategoryStart {
			if present[day][market.Assets[b.Code]+market.BaseLevel] {
				continue
			}
		} else if len(present[day]) == len(currencies)*4 {
			continue
		}
		seen[day] = true
		dates = append(dates, day)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates
}
