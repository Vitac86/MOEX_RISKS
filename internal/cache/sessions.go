package cache

func (d *DB) TradedDates() ([]string, error) {
	rows, err := d.db.Query("SELECT DISTINCT session FROM quotes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var day string
		if err = rows.Scan(&day); err != nil {
			return nil, err
		}
		out = append(out, day)
	}
	return out, rows.Err()
}
