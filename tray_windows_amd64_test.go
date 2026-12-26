package main

import (
	"testing"
	"unsafe"
)

// Check the x64 SDK layout at compile time, even in a Linux cross-build.
var (
	_ [976]byte = [unsafe.Sizeof(trayIconData{})]byte{}
	_ [304]byte = [unsafe.Offsetof(trayIconData{}.info)]byte{}
	_ [80]byte  = [unsafe.Sizeof(trayClass{})]byte{}
	_ [48]byte  = [unsafe.Sizeof(trayMessage{})]byte{}
)

func TestDesktopTrayNoWindow(t *testing.T) {
	host := &trayHost{ready: make(chan struct{}), done: make(chan struct{})}
	close(host.done)
	if e := host.alert(1); e == nil {
		t.Fatal("unavailable icon reported success")
	}
	host.stop()
}
