package cache

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// risk_events is append-only. risk_heads holds the last confirmed observation
// of each series / asset+category, even if the numeric values did not change.
// Neither table is a source of daily MR1 in the historical model.
func migrateRisk(db *sql.DB) error {
	_, err := db.Exec(`
 CREATE TABLE IF NOT EXISTS risk_events(
  id INTEGER PRIMARY KEY,kind TEXT NOT NULL,code TEXT NOT NULL,asset TEXT NOT NULL,
  expiry TEXT NOT NULL,level TEXT NOT NULL,session TEXT NOT NULL,stamp TEXT NOT NULL,
  observed TEXT NOT NULL,reason TEXT NOT NULL,vals TEXT NOT NULL,prior TEXT);
 CREATE INDEX IF NOT EXISTS risk_code ON risk_events(code,id);
 CREATE INDEX IF NOT EXISTS risk_asset ON risk_events(asset,level,id);
 CREATE TABLE IF NOT EXISTS risk_heads(
  kind TEXT NOT NULL,symbol TEXT NOT NULL,level TEXT NOT NULL,
  event_id INTEGER NOT NULL,session TEXT NOT NULL,stamp TEXT NOT NULL,observed TEXT NOT NULL,
  PRIMARY KEY(kind,symbol,level)) WITHOUT ROWID;`)
	return err
}

func (d *DB) RiskCursor() (int64, error) {
	var cursor int64
	err := d.db.QueryRow("SELECT COALESCE(MAX(id),0) FROM risk_events").Scan(&cursor)
	return cursor, err
}

func (d *DB) RecordMarket(s market.Snapshot) (int, error) {
	if s.Archive {
		return 0, nil
	}
	if !market.Date(s.Day) {
		return 0, fmt.Errorf("неверная дата снимка ГО")
	}
	batch := make([]market.RiskEvent, 0, len(s.Items))
	for _, l := range s.Items {
		if l.Board != "RFUD" || !market.AvailableMargin(l.Margin) {
			continue
		}
		day := l.Date
		if day == "" {
			day = s.Day
		}
		if !market.Date(day) || day > s.Day || l.Code == "" {
			return 0, fmt.Errorf("неверная строка ГО %s", l.Code)
		}
		stamp := l.IMTime
		if _, e := time.Parse(time.DateTime, stamp); e != nil {
			stamp = ""
		}
		batch = append(batch, market.RiskEvent{Kind: "margin", Code: l.Code, Asset: l.Asset, Expiry: l.Expiry, Date: day, Stamp: stamp, Current: market.RiskValues{Margin: l.Margin}})
	}
	if len(batch) == 0 {
		return 0, nil
	}
	return d.recordBatch(batch, s.Received)
}

func (d *DB) RecordLevels(rows []market.RiskLevel, observed string) (int, error) {
	if len(rows) == 0 {
		return 0, fmt.Errorf("ISS не вернула ставки")
	}
	batch := make([]market.RiskEvent, 0, len(rows))
	for _, r := range rows {
		if !r.Valid() || r.Date != rows[0].Date || r.Stamp > r.Date+" 23:59:59" {
			return 0, fmt.Errorf("неверные параметры риска %s %s", r.Asset, r.Level)
		}
		batch = append(batch, market.RiskEvent{Kind: "rates", Asset: r.Asset, Level: r.Level, Date: r.Date, Stamp: r.Stamp,
			Current: market.RiskValues{MR1: r.MR1, MR2: r.MR2, MR3: r.MR3, LK1: r.LK1, LK2: r.LK2}})
	}
	return d.recordBatch(batch, observed)
}

type riskKey struct{ symbol, level string }

func keyForEvent(e market.RiskEvent) riskKey {
	if e.Kind == "margin" {
		return riskKey{symbol: e.Code}
	}
	return riskKey{symbol: e.Asset, level: e.Level}
}

func changeReason(a, b market.RiskValues) string {
	if a.Margin != nil && b.Margin != nil {
		if *a.Margin < *b.Margin {
			return "ГО выросло"
		}
		if *a.Margin > *b.Margin {
			return "ГО снизилось"
		}
		return ""
	}
	var changed []string
	for _, x := range []struct {
		name     string
		from, to *float64
	}{
		{"MR1", a.MR1, b.MR1}, {"MR2", a.MR2, b.MR2}, {"MR3", a.MR3, b.MR3}, {"LK1", a.LK1, b.LK1}, {"LK2", a.LK2, b.LK2},
	} {
		switch {
		case x.from == nil && x.to != nil:
			changed = append(changed, x.name+" появился")
		case x.from != nil && x.to == nil:
			changed = append(changed, x.name+" нет данных")
		case x.from != nil && x.to != nil && *x.from != *x.to:
			changed = append(changed, x.name)
		}
	}
	return strings.Join(changed, ", ")
}

// A single transaction per response prevents a broken or interrupted feed
// from delivering partial changes. Count changes, never baseline observations.
func (d *DB) recordBatch(batch []market.RiskEvent, observed string) (int, error) {
	when, err := time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		return 0, fmt.Errorf("нет корректного времени получения параметров")
	}
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Read once per batch instead of probing SQLite for each participant.
	last, err := queryRisk(tx, market.RiskFilter{Kind: batch[0].Kind, Latest: true})
	if err != nil {
		return 0, err
	}
	heads := make(map[riskKey]market.RiskEvent, len(last))
	for _, e := range last {
		heads[keyForEvent(e)] = e
	}
	insert, err := tx.Prepare(`INSERT INTO risk_events(kind,code,asset,expiry,level,session,stamp,observed,reason,vals,prior) VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer insert.Close()
	put, err := tx.Prepare(`INSERT OR REPLACE INTO risk_heads(kind,symbol,level,event_id,session,stamp,observed) VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer put.Close()
	seen := make(map[riskKey]bool, len(batch))
	count := 0
	for _, e := range batch {
		key := keyForEvent(e)
		if seen[key] {
			return 0, fmt.Errorf("повтор строки %s %s", key.symbol, key.level)
		}
		seen[key] = true
		old, exists := heads[key]
		var prior any
		reason := "Начало наблюдения"
		if exists {
			prevTime, err := time.Parse(time.RFC3339Nano, old.Observed)
			if err != nil {
				return 0, err
			}
			if when.Before(prevTime) || e.Date < old.Date || e.Date == old.Date && e.Stamp != "" && e.Stamp < old.Stamp {
				continue
			}
			// A reused SECID with a new expiry starts a distinct series.
			if e.Asset == old.Asset && e.Expiry == old.Expiry {
				reason = changeReason(old.Current, e.Current)
				if reason != "" {
					prev, err := json.Marshal(old.Current)
					if err != nil {
						return 0, err
					}
					prior = string(prev)
					count++
				}
			}
		}
		id := old.ID
		if reason != "" {
			current, err := json.Marshal(e.Current)
			if err != nil {
				return 0, err
			}
			rec, err := insert.Exec(e.Kind, e.Code, e.Asset, e.Expiry, e.Level, e.Date, e.Stamp, observed, reason, string(current), prior)
			if err != nil {
				return 0, err
			}
			id, err = rec.LastInsertId()
			if err != nil {
				return 0, err
			}
		}
		if _, err := put.Exec(e.Kind, key.symbol, e.Level, id, e.Date, e.Stamp, observed); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

// Orders by local detection, newest first. Both cursors are exclusive.
// A non-nil list activates a strict portfolio filter, including an empty one.
func (d *DB) RiskHistory(f market.RiskFilter) ([]market.RiskEvent, error) {
	if f.Kind != "" && f.Kind != "margin" && f.Kind != "rates" || f.Level != "" && !market.Category(f.Level) {
		return nil, fmt.Errorf("неизвестный фильтр параметров риска")
	}
	if f.Limit <= 0 {
		f.Limit = 200
	}
	f.Limit = min(f.Limit, 5000)
	return queryRisk(d.db, f)
}

func queryRisk(db rateReader, f market.RiskFilter) ([]market.RiskEvent, error) {
	timing, from := "e.session,e.stamp,e.observed", "risk_events e"
	if f.Latest {
		timing, from = "h.session,h.stamp,h.observed", "risk_heads h JOIN risk_events e ON e.id=h.event_id"
	}
	q := "SELECT e.id,e.kind,e.code,e.asset,e.expiry,e.level," + timing + ",e.observed,e.reason,e.vals,e.prior FROM " + from + " WHERE 1=1"
	var args []any
	if f.Kind != "" {
		q += " AND e.kind=?"
		args = append(args, f.Kind)
	}
	if f.Level != "" {
		q += " AND (e.kind='margin' OR e.level=?)"
		args = append(args, f.Level)
	}
	if f.ChangesOnly {
		q += " AND e.prior IS NOT NULL"
	}
	if f.After > 0 {
		q += " AND e.id>?"
		args = append(args, f.After)
	}
	if f.Before > 0 {
		q += " AND e.id<?"
		args = append(args, f.Before)
	}
	if term := strings.TrimSpace(f.Search); term != "" {
		q += " AND (instr(lower(e.code),lower(?)) OR instr(lower(e.asset),lower(?)))"
		args = append(args, term, term)
	}
	if f.Codes != nil || f.Assets != nil {
		if len(f.Codes)+len(f.Assets) == 0 {
			return []market.RiskEvent{}, nil
		}
		var conditions []string
		scope := func(column string, values []string) {
			if len(values) == 0 {
				return
			}
			conditions = append(conditions, column+" IN (?"+strings.Repeat(",?", len(values)-1)+")")
			for _, v := range values {
				args = append(args, v)
			}
		}
		scope("e.kind='margin' AND e.code", f.Codes)
		scope("e.kind='rates' AND e.asset", f.Assets)
		q += " AND (" + strings.Join(conditions, " OR ") + ")"
	}
	q += " ORDER BY e.id DESC"
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []market.RiskEvent{}
	for rows.Next() {
		var e market.RiskEvent
		var vals string
		var prior sql.NullString
		if err := rows.Scan(&e.ID, &e.Kind, &e.Code, &e.Asset, &e.Expiry, &e.Level, &e.Date, &e.Stamp, &e.Observed, &e.FirstObserved, &e.Reason, &vals, &prior); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(vals), &e.Current); err != nil {
			return nil, err
		}
		if prior.Valid {
			if err := json.Unmarshal([]byte(prior.String), &e.Previous); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
