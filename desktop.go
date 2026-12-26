package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
)

// DesktopStatus describes OS integration, independently of portfolio monitoring.
// Available refers to the icon, not to the user's Windows notification preferences.
type DesktopStatus struct {
	Available, CloseToTray, Autostart bool
	Issue                             string
}

// Only the platform adapter knows the executable path. No path or script is
// accepted through the webview or restored from a journal backup.
type desktopLogin interface {
	read() (bool, error)
	set(bool) error
}

type desktopSettings struct {
	mu                   sync.Mutex
	login                desktopLogin
	available, hide      bool
	iconIssue, loadIssue string
}

func (d *desktopSettings) icon(available bool, issue string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.available, d.iconIssue = available, issue
}
func (d *desktopSettings) canHide() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.available && d.hide
}
func (d *desktopSettings) status() DesktopStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.statusLocked()
}
func (d *desktopSettings) statusLocked() DesktopStatus {
	out := DesktopStatus{Available: d.available, CloseToTray: d.available && d.hide}
	var problems []string
	if d.iconIssue != "" {
		problems = append(problems, d.iconIssue)
	}
	if d.loadIssue != "" {
		problems = append(problems, d.loadIssue)
	}
	if d.login != nil {
		auto, err := d.login.read()
		out.Autostart = auto
		if err != nil {
			problems = append(problems, err.Error())
		}
	}
	out.Issue = strings.Join(problems, " · ")
	return out
}

func (d *desktopSettings) set(hide, auto bool, save func(bool) error) (DesktopStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.statusLocked()
	if d.login == nil || (hide && !d.available) {
		return old, errors.New("Значок Windows недоступен. Закрытие в трей отключено")
	}
	// Commit the app setting first. If writing the login entry fails, revert
	// the app setting as well. Re-read HKCU rather than claiming it was set.
	change := hide != d.hide || d.loadIssue != ""
	if change {
		if err := save(hide); err != nil {
			return old, fmt.Errorf("не удалось сохранить настройку окна — %w", err)
		}
	}
	if old.Autostart != auto {
		if err := d.login.set(auto); err != nil {
			if change {
				if r := save(d.hide); r != nil {
					d.hide = hide
					d.loadIssue = "Не удалось вернуть настройку закрытия. Проверьте её перед выходом"
					return d.statusLocked(), errors.Join(err, r)
				}
			}
			return d.statusLocked(), err
		}
	}
	d.hide, d.loadIssue = hide, ""
	return d.statusLocked(), nil
}

// Run values have a maximum length of 260 UTF-16 characters. Leave space for
// the terminating null, and quote the full path even if it contains no spaces.
func loginCommand(exe string) (string, error) {
	cmd := "\"" + exe + "\""
	if exe == "" || strings.ContainsAny(exe, "\"\x00\n\r") || len(utf16.Encode([]rune(cmd))) >= 260 {
		return "", errors.New("Для автозапуска нужен корректный путь к программе короче 258 символов")
	}
	return cmd, nil
}

// Never include prices, amounts, instrument names or externally supplied text.
func desktopAlert(level int) string {
	switch level {
	case 1:
		return "Расчётный НПР1 ниже нуля. Проверьте дату данных и состояние счёта."
	case 2:
		return "Расчётный НПР2 ниже нуля. Проверьте дату данных и состояние счёта."
	case 3:
		return "Запас обеспечения сократился до заданного порога. Проверьте портфель."
	case 4:
		return "Свежих данных для оценки портфеля недостаточно. Проверьте статус источников."
	case 5:
		return "Изменилась ставка риска или гарантийное обеспечение. Проверьте новые значения."
	case 6:
		return "Состояние мониторинга восстановилось. Проверьте свежесть данных и расчётные показатели."
	}
	return ""
}
