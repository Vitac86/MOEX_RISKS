package cache

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
)

// SQLite builds a consistent image, including committed pages that are still
// in the journal. The caller owns a private, unique staging directory.
func (d *DB) BackupTo(file string) error {
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		return errors.New("файл резервной копии уже существует или недоступен")
	}
	if _, err := d.db.Exec("VACUUM INTO ?", file); err != nil {
		return fmt.Errorf("создание снимка SQLite: %w", err)
	}
	if err := os.Chmod(file, 0600); err != nil {
		return err
	}
	copyDB, err := sql.Open("sqlite", file)
	if err != nil {
		return err
	}
	defer copyDB.Close()
	var state string
	if err = copyDB.QueryRow("PRAGMA quick_check").Scan(&state); err != nil {
		return err
	}
	if state != "ok" {
		return errors.New("копия не прошла проверку SQLite")
	}
	var count int
	return copyDB.QueryRow("SELECT count(*) FROM desk").Scan(&count)
}
