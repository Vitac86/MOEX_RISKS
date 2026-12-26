package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

//go:embed frontend/*
var ui embed.FS

func run() error {
	path, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	app, err := openApp(filepath.Join(path, "MOEX Risks"), filepath.Join(filepath.Dir(exe), "USDRUBF.history.json"))
	if err != nil {
		return err
	}
	defer app.db.Close()
	assets, err := fs.Sub(ui, "frontend")
	if err != nil {
		return err
	}
	initDesktop(app, exe)
	started := make(chan struct{})
	tray := &trayHost{done: make(chan struct{}), ready: make(chan struct{})}
	return wails.Run(&options.App{
		Title: "MOEX Risks · Фьючерсы", Width: 1400, Height: 930, MinWidth: 960, MinHeight: 690,
		AssetServer: &assetserver.Options{Assets: assets},
		Bind:        []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "8f51ba10-6952-4d37-b609-259b6080aefd",
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				<-started
				tray.show()
			},
		},
		OnStartup: func(ctx context.Context) {
			defer close(started)
			tray.show = func() {
				if !tray.exiting.Load() {
					runtime.WindowShow(ctx)
				}
			}
			tray.exit = func() {
				if !tray.exiting.Swap(true) {
					runtime.Quit(ctx)
				}
			}
			app.mu.Lock()
			app.alert = tray.alert
			app.mu.Unlock()
			go tray.run()
			app.startMonitor()
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if tray.exiting.Load() || !winPrefs.canHide() {
				return false
			}
			runtime.WindowHide(ctx)
			// Explorer can restart while ShowWindow(SW_HIDE) runs.
			if !winPrefs.canHide() {
				runtime.WindowShow(ctx)
			}
			return true
		},
		OnShutdown: func(ctx context.Context) {
			<-started
			tray.exiting.Store(true)
			app.Cancel()
			app.stopMonitor()
			tray.stop()
		},
	})
}
func main() {
	if err := run(); err != nil {
		msg, _ := syscall.UTF16PtrFromString(fmt.Sprintf("Ошибка запуска MOEX Risks\n%v", err))
		title, _ := syscall.UTF16PtrFromString("MOEX Risks")
		_, _ = windows.MessageBox(0, msg, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}
