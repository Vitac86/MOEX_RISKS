package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const keepAuto = 7

var autoName = regexp.MustCompile("^auto-[0-9]{4}-[0-9]{2}-[0-9]{2}\\.sqlite$")

type BackupState struct {
	Directory, Last, Name, Issue string
	Count                        int
}

func (a *App) backupState() BackupState {
	b := BackupState{Directory: filepath.Join(a.dir, "backups")}
	files, e := os.ReadDir(b.Directory)
	if e != nil && !os.IsNotExist(e) {
		b.Issue = e.Error()
	}
	var latest time.Time
	for _, entry := range files {
		name := entry.Name()
		if !autoName.MatchString(name) && !(strings.HasPrefix(name, "manual-") && strings.HasSuffix(name, ".sqlite")) {
			continue
		}
		if f, err := entry.Info(); err == nil && f.Mode().IsRegular() && f.Size() > 0 {
			b.Count++
			if f.ModTime().After(latest) {
				latest = f.ModTime()
				b.Last = latest.UTC().Format(time.RFC3339)
				b.Name = name
			}
		}
	}
	return b
}
func (a *App) Backups() BackupState {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	return a.backupState()
}
func (a *App) BackupNow() (BackupState, error) { return a.makeBackup(false, time.Now()) }
func (a *App) makeBackup(auto bool, now time.Time) (BackupState, error) {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	b := a.backupState()
	if a.dir == "" {
		return b, errors.New("каталог базы неизвестен")
	}
	local := now.In(msk)
	name := "manual-" + local.Format("2006-01-02-150405.000000000") + ".sqlite"
	if auto {
		name = "auto-" + local.Format(time.DateOnly) + ".sqlite"
	}
	target := filepath.Join(b.Directory, name)
	if file, e := os.Lstat(target); e == nil {
		if auto && file.Mode().IsRegular() && file.Size() > 0 {
			return b, nil
		}
		return b, errors.New("уже есть файл с таким именем")
	}
	if e := os.MkdirAll(b.Directory, 0700); e != nil {
		return b, e
	}
	tmp, e := os.MkdirTemp(b.Directory, ".building-")
	if e != nil {
		return b, e
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "risk-v1.sqlite")
	if e = a.db.BackupTo(file); e != nil {
		return b, e
	}
	if e = os.Rename(file, target); e != nil {
		return b, e
	}
	if auto {
		// Only rotate backups created by this installation, never manual files.
		var generated []string
		if e = a.db.Load("backup/auto-list", &generated); e != nil {
			return a.backupState(), e
		}
		unique := map[string]bool{name: true}
		for _, v := range generated {
			if autoName.MatchString(v) {
				unique[v] = true
			}
		}
		generated = nil
		for v := range unique {
			generated = append(generated, v)
		}
		sort.Strings(generated)
		for len(generated) > keepAuto {
			f := filepath.Join(b.Directory, generated[0])
			info, err := os.Lstat(f)
			if err == nil && info.Mode().IsRegular() {
				if err = os.Remove(f); err != nil {
					return a.backupState(), err
				}
			}
			generated = generated[1:]
		}
		e = a.db.Put("backup/auto-list", generated)
	}
	return a.backupState(), e
}

// Mirror the two model records for recovery if WebView2's profile is lost.
// No executable settings or paths are read from this data.
func (a *App) SaveWorkspace(raw string) error {
	if len(raw) > 2<<20 || !json.Valid([]byte(raw)) {
		return errors.New("проверьте настройки модели")
	}
	return a.db.Put("workspace/v1", raw)
}
func (a *App) Workspace() (string, error) {
	var raw string
	err := a.db.Load("workspace/v1", &raw)
	return raw, err
}
