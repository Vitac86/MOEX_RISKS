//go:build !windows

package main

import "errors"

func (a *App) Desktop() DesktopStatus {
	return DesktopStatus{Issue: "Фоновые настройки доступны в Windows"}
}
func (a *App) SetDesktop(closeToTray, autostart bool) (DesktopStatus, error) {
	v := a.Desktop()
	return v, errors.New(v.Issue)
}
