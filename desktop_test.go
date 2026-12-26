package main

import (
	"errors"
	"strings"
	"testing"
)

type mockLogin struct {
	on      bool
	failure error
	changes int
}

func (m *mockLogin) read() (bool, error) { return m.on, nil }
func (m *mockLogin) set(on bool) error {
	m.changes++
	if m.failure != nil {
		return m.failure
	}
	m.on = on
	return nil
}

func TestDesktopOptInAndEscape(t *testing.T) {
	reg := &mockLogin{}
	d := desktopSettings{login: reg}
	d.icon(true, "")
	saves := []bool{}
	persist := func(v bool) error { saves = append(saves, v); return nil }
	if v := d.status(); !v.Available || v.Autostart || v.CloseToTray || d.canHide() {
		t.Fatal(v)
	}
	if v, err := d.set(true, false, persist); err != nil || !v.CloseToTray || !d.canHide() || reg.changes != 0 {
		t.Fatal(v, err)
	}
	if v, err := d.set(true, true, persist); err != nil || !v.Autostart || !reg.on || reg.changes != 1 {
		t.Fatal(v, err)
	}
	if v, err := d.set(true, true, persist); err != nil || !v.Autostart || reg.changes != 1 || len(saves) != 1 {
		t.Fatal(v, err)
	}
	d.icon(false, "нет значка")
	if d.canHide() || d.status().Available || d.status().Issue == "" {
		t.Fatal("window would disappear")
	}
	d.icon(true, "")
	if !d.canHide() {
		t.Fatal("tray not restored")
	}
	if v, err := d.set(false, false, persist); err != nil || reg.on || v.Autostart || d.canHide() || reg.changes != 2 {
		t.Fatal(v, err)
	}
}
func TestDesktopPreferenceRollback(t *testing.T) {
	m := &mockLogin{failure: errors.New("readonly")}
	d := desktopSettings{login: m}
	persisted := false
	store := func(v bool) error { persisted = v; return nil }
	if _, e := d.set(true, false, store); e == nil || persisted {
		t.Fatal("unavailable tray")
	}
	d.icon(true, "")
	if v, e := d.set(true, true, store); e == nil || persisted || v.CloseToTray || v.Autostart {
		t.Fatal(v, e)
	}
	m.failure = nil
	if _, e := d.set(true, true, func(bool) error { return errors.New("disk full") }); e == nil || m.on || d.canHide() {
		t.Fatal(e)
	}
}
func TestDesktopLoginCommand(t *testing.T) {
	p := "C:\\Тест путь\\MOEX_Risks.exe"
	cmd, e := loginCommand(p)
	if e != nil || cmd != "\""+p+"\"" {
		t.Fatal(cmd, e)
	}
	for _, bad := range []string{"", p + "\" --invalid", "file\x00.exe", strings.Repeat("x", 259) + ".exe"} {
		if _, e := loginCommand(bad); e == nil {
			t.Fatal(bad)
		}
	}
}
func TestDesktopMessages(t *testing.T) {
	for level := 1; level <= 6; level++ {
		if s := desktopAlert(level); s == "" || len([]rune(s)) > 240 {
			t.Fatal(level, s)
		}
	}
	if desktopAlert(-1) != "" || desktopAlert(7) != "" {
		t.Fatal("invalid code")
	}
}
