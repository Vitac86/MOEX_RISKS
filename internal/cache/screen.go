package cache

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Keep the register separate from replaceable market snapshots. A stale
// window must not silently overwrite trades from another application instance.
func (d *DB) Load(key string, target any) error {
	var raw []byte
	err := d.db.QueryRow("SELECT payload FROM desk WHERE name=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func (d *DB) Put(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = d.db.Exec("INSERT OR REPLACE INTO desk(name,payload,version) VALUES(?,?,0)", key, raw)
	return err
}
func (d *DB) Record(r market.Register) (market.Register, error) {
	r.Version++
	raw, err := json.Marshal(r)
	if err != nil {
		return market.Register{}, err
	}
	res, err := d.db.Exec(`INSERT INTO desk(name,payload,version) VALUES('positions',?,?)
 ON CONFLICT(name) DO UPDATE SET payload=excluded.payload, version=excluded.version
 WHERE desk.version=excluded.version-1`, raw, r.Version)
	if err != nil {
		return market.Register{}, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return market.Register{}, fmt.Errorf("портфель уже изменён в другом окне. Откройте приложение заново")
	}
	return r, nil
}
