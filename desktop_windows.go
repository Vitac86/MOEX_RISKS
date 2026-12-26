package main

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	trayPreference = "desktop/close-to-tray"
	runPath        = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"
	runEntry       = "MOEX Risks"
)

// One Wails process owns a single main window and tray icon.
var winPrefs desktopSettings

func initDesktop(a *App, exe string) {
	winPrefs.login = windowsLogin{exe}
	winPrefs.iconIssue = "Запуск значка в области уведомлений"
	if err := a.db.Load(trayPreference, &winPrefs.hide); err != nil {
		winPrefs.hide = false
		winPrefs.loadIssue = "Не удалось прочитать настройку закрытия. Закрытие в трей отключено"
	}
}

func (a *App) Desktop() DesktopStatus { return winPrefs.status() }
func (a *App) SetDesktop(closeToTray, autostart bool) (DesktopStatus, error) {
	return winPrefs.set(closeToTray, autostart, func(v bool) error { return a.db.Put(trayPreference, v) })
}

type windowsLogin struct{ exe string }

func (w windowsLogin) current(key registry.Key) (bool, error) {
	cmd, kind, err := key.GetStringValue(runEntry)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("не удалось прочитать автозапуск Windows — %w", err)
	}
	if kind != registry.SZ || !strings.EqualFold(cmd, "\""+w.exe+"\"") {
		return false, errors.New("В автозапуске есть другая запись MOEX Risks. Отключите её в прежней копии программы")
	}
	return true, nil
}
func (w windowsLogin) read() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("не удалось проверить автозапуск Windows — %w", err)
	}
	defer key.Close()
	return w.current(key)
}
func (w windowsLogin) set(enable bool) error {
	const access = registry.QUERY_VALUE | registry.SET_VALUE
	var key registry.Key
	var err error
	var cmd string
	if enable {
		cmd, err = loginCommand(w.exe)
		if err != nil {
			return err
		}
		key, _, err = registry.CreateKey(registry.CURRENT_USER, runPath, access)
	} else {
		key, err = registry.OpenKey(registry.CURRENT_USER, runPath, access)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("не удалось открыть параметры автозапуска Windows — %w", err)
	}
	defer key.Close()
	// Check ownership on this handle immediately before writing or deleting.
	own, err := w.current(key)
	if err != nil || own == enable {
		return err
	}
	if enable {
		err = key.SetStringValue(runEntry, cmd)
	} else {
		err = key.DeleteValue(runEntry)
	}
	if err != nil {
		return fmt.Errorf("не удалось изменить автозапуск Windows — %w", err)
	}
	return nil
}
