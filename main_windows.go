package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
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
	return wails.Run(&options.App{
		Title: "MOEX Risks · Риск портфеля", Width: 1400, Height: 930, MinWidth: 960, MinHeight: 690,
		AssetServer: &assetserver.Options{Assets: assets},
		Bind:        []interface{}{app},
		OnStartup: func(ctx context.Context) {
			initAlerts := sync.OnceValue(func() error { return runtime.InitializeNotifications(ctx) })
			app.mu.Lock()
			defer app.mu.Unlock()
			app.alert = func(level int) error {
				if err := initAlerts(); err != nil {
					return err
				}
				return runtime.SendNotification(ctx, runtime.NotificationOptions{ID: "moex-risk", Title: "MOEX Risks", Body: fmt.Sprintf("Расчётный НПР%d ниже нуля. Проверьте дату данных и состояние счёта.", level)})
			}
		},
		OnShutdown: func(ctx context.Context) { app.Cancel(); runtime.CleanupNotifications(ctx) },
	})
}
func main() {
	if err := run(); err != nil {
		msg, _ := syscall.UTF16PtrFromString(fmt.Sprintf("Ошибка запуска MOEX Risks\n%v", err))
		title, _ := syscall.UTF16PtrFromString("MOEX Risks")
		_, _ = windows.MessageBox(0, msg, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}
