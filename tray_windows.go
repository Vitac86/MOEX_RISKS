package main

import (
	"errors"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray is a hidden top-level Win32 window with its own message loop.
// A message-only HWND would miss TaskbarCreated when Explorer restarts.
// See NOTIFYICONDATAW and Shell_NotifyIconW in the Windows SDK.
var (
	trayUser32      = windows.NewLazySystemDLL("user32.dll")
	trayNotify      = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	trayRegister    = trayUser32.NewProc("RegisterClassExW")
	trayUnregister  = trayUser32.NewProc("UnregisterClassW")
	trayCreate      = trayUser32.NewProc("CreateWindowExW")
	trayDestroy     = trayUser32.NewProc("DestroyWindow")
	trayPost        = trayUser32.NewProc("PostMessageW")
	trayDefProc     = trayUser32.NewProc("DefWindowProcW")
	trayRegisterMsg = trayUser32.NewProc("RegisterWindowMessageW")
	traySetTimer    = trayUser32.NewProc("SetTimer")
	trayKillTimer   = trayUser32.NewProc("KillTimer")
	trayQuit        = trayUser32.NewProc("PostQuitMessage")
	trayGet         = trayUser32.NewProc("GetMessageW")
	trayDispatch    = trayUser32.NewProc("DispatchMessageW")
	trayNewMenu     = trayUser32.NewProc("CreatePopupMenu")
	trayAppend      = trayUser32.NewProc("AppendMenuW")
	trayDestroyMenu = trayUser32.NewProc("DestroyMenu")
	trayTrack       = trayUser32.NewProc("TrackPopupMenu")
	trayForeground  = trayUser32.NewProc("SetForegroundWindow")
	trayCursor      = trayUser32.NewProc("GetCursorPos")
	trayCreateIcon  = trayUser32.NewProc("CreateIcon")
	trayDestroyIcon = trayUser32.NewProc("DestroyIcon")
)

type trayClass struct {
	size, style                        uint32
	procedure                          uintptr
	extra, windowExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	small                              uintptr
}
type trayPoint struct{ x, y int32 }
type trayMessage struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	point          trayPoint
	private        uint32
}
type trayIconData struct {
	size                uint32
	hwnd                uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloonIcon         uintptr
}

const (
	trayEvent    = 0x8000 + 7 // WM_APP + 7
	wmClose      = 0x10
	wmDestroy    = 2
	wmTimer      = 0x113
	wmCancelMode = 0x1f
	nimAdd       = 0
	nimModify    = 1
	nimDelete    = 2
	nimVersion   = 4
)

func iconData(hwnd uintptr) trayIconData {
	return trayIconData{size: uint32(unsafe.Sizeof(trayIconData{})), hwnd: hwnd, id: 1}
}
func (d *trayIconData) call(action uintptr) bool {
	ok, _, _ := trayNotify.Call(action, uintptr(unsafe.Pointer(d)))
	return ok != 0
}

type trayHost struct {
	hwnd        atomic.Uintptr
	exiting     atomic.Bool
	ready, done chan struct{}
	show, exit  func()
}

func (t *trayHost) stop() {
	t.exiting.Store(true)
	if hwnd := t.hwnd.Load(); hwnd != 0 {
		trayPost.Call(hwnd, wmCancelMode, 0, 0)
		trayPost.Call(hwnd, wmClose, 0, 0)
	}
	select {
	case <-t.done:
	case <-time.After(2 * time.Second): // a non-responsive shell must not trap an exit
	}
}

func (t *trayHost) alert(level int) error {
	// A saved portfolio can trigger a warning before Explorer has attached
	// the icon. Wait here, never in the market polling loop or the UI.
	select {
	case <-t.ready:
	case <-t.done:
		return errors.New("значок Windows недоступен")
	case <-time.After(2 * time.Second):
		return errors.New("значок Windows ещё не готов")
	}
	body := desktopAlert(level)
	hwnd := t.hwnd.Load()
	if hwnd == 0 || t.exiting.Load() || body == "" {
		return errors.New("уведомления Windows недоступны")
	}
	d := iconData(hwnd)
	d.flags = 0x10 | 0x40 // NIF_INFO | NIF_REALTIME. Do not queue a stale risk alert.
	d.infoFlags = 1       // NIIF_INFO
	if level >= 1 && level <= 4 {
		d.infoFlags = 2 // NIIF_WARNING
	}
	copy(d.title[:], windows.StringToUTF16("MOEX Risks"))
	copy(d.info[:], windows.StringToUTF16(body))
	if !d.call(nimModify) {
		return errors.New("Windows не приняла уведомление")
	}
	return nil
}

// If Explorer disappears while the main window is hidden, bring the window
// back rather than leaving a running application with no controls.
func (t *trayHost) unavailable(issue string) {
	restore := winPrefs.canHide()
	winPrefs.icon(false, issue)
	if restore && !t.exiting.Load() {
		t.show()
	}
}

func (t *trayHost) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	defer t.unavailable("Не удалось запустить значок Windows. Закрытие в трей отключено")
	var module windows.Handle
	if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) != nil {
		return
	}
	taskbar, _, _ := trayRegisterMsg.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	if taskbar == 0 {
		return
	}
	icon := newTrayIcon(uintptr(module))
	if icon == 0 {
		return
	}
	defer trayDestroyIcon.Call(icon)
	var v4 bool
	attach := func(hwnd uintptr) {
		if t.exiting.Load() {
			return
		}
		d := iconData(hwnd)
		d.icon = icon
		d.callback = trayEvent
		d.flags = 1 | 2 | 4 | 0x80 // NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP
		copy(d.tip[:], windows.StringToUTF16("MOEX Risks · Показать окно"))
		if !d.call(nimAdd) && !d.call(nimModify) {
			t.unavailable("Значок Windows временно недоступен. Повтор автоматический")
			traySetTimer.Call(hwnd, 1, 5000, 0)
			return
		}
		trayKillTimer.Call(hwnd, 1)
		d.version = 4
		v4 = d.call(nimVersion)
		winPrefs.icon(true, "")
		select {
		case <-t.ready:
		default:
			close(t.ready)
		}
	}
	proc := windows.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		switch msg {
		case taskbar:
			attach(hwnd)
		case wmTimer:
			if w == 1 {
				attach(hwnd)
			}
		case trayEvent:
			event := l & 0xffff
			switch {
			case event == 0x405: // NIN_BALLOONUSERCLICK
				t.show()
			case v4 && (event == 0x400 || event == 0x401), !v4 && event == 0x202: // NIN_SELECT, NIN_KEYSELECT, WM_LBUTTONUP
				t.show()
			case v4 && event == 0x7b, !v4 && event == 0x205: // WM_CONTEXTMENU, WM_RBUTTONUP
				t.menu(hwnd)
			}
		case wmClose:
			trayDestroy.Call(hwnd)
		case wmDestroy:
			t.hwnd.Store(0)
			d := iconData(hwnd)
			d.call(nimDelete)
			trayQuit.Call(0)
		default:
			r, _, _ := trayDefProc.Call(hwnd, msg, w, l)
			return r
		}
		return 0
	})
	class := trayClass{size: uint32(unsafe.Sizeof(trayClass{})), instance: uintptr(module), procedure: proc, name: windows.StringToUTF16Ptr("MOEXRisks.Tray")}
	if atom, _, _ := trayRegister.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return
	}
	defer trayUnregister.Call(uintptr(unsafe.Pointer(class.name)), uintptr(module))
	hwnd, _, _ := trayCreate.Call(0, uintptr(unsafe.Pointer(class.name)), 0, 0x80000000, 0, 0, 0, 0, 0, 0, uintptr(module), 0) // WS_POPUP, hidden
	if hwnd == 0 {
		return
	}
	t.hwnd.Store(hwnd)
	if t.exiting.Load() {
		trayDestroy.Call(hwnd)
		return
	}
	attach(hwnd)
	var msg trayMessage
	for {
		ok, _, _ := trayGet.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ok) <= 0 {
			break
		}
		trayDispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if t.hwnd.Load() != 0 {
		trayDestroy.Call(hwnd)
	}
}

func (t *trayHost) menu(hwnd uintptr) {
	menu, _, _ := trayNewMenu.Call()
	if menu == 0 {
		t.show()
		return
	}
	defer trayDestroyMenu.Call(menu)
	item := func(id uintptr, label string) bool {
		ok, _, _ := trayAppend.Call(menu, 0, id, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(label))))
		return ok != 0
	}
	var p trayPoint
	ok, _, _ := trayCursor.Call(uintptr(unsafe.Pointer(&p)))
	if ok == 0 || !item(1, "Открыть MOEX Risks") || !item(2, "Выход") {
		t.show()
		return
	}
	trayForeground.Call(hwnd)
	// TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON
	choice, _, _ := trayTrack.Call(menu, 0x182, uintptr(p.x), uintptr(p.y), 0, hwnd, 0)
	trayPost.Call(hwnd, 0, 0, 0) // WM_NULL to dismiss an unfocused notification menu
	switch choice {
	case 1:
		t.show()
	case 2:
		t.exit()
	}
}

// Match the three white rising bars of the embedded UI. Win32 consumes a
// bottom-up BGRA bitmap and a one-bit AND mask. No files on disk are needed.
func newTrayIcon(module uintptr) uintptr {
	var and [32 * 4]byte
	var color [32 * 32]uint32
	for y := range 32 {
		for x := range 32 {
			dx, dy := max(0, 7-x, x-24), max(0, 7-y, y-24)
			if dx*dx+dy*dy > 49 {
				and[y*4+x/8] |= 0x80 >> uint(x%8)
				continue
			}
			px := uint32(0xff245bec)
			if y >= 7 && (x >= 6 && x < 11 && y < 17 || x >= 13 && x < 18 && y < 21 || x >= 20 && x < 25 && y < 25) {
				px = 0xffffffff
			}
			color[y*32+x] = px
		}
	}
	icon, _, _ := trayCreateIcon.Call(module, 32, 32, 1, 32, uintptr(unsafe.Pointer(&and[0])), uintptr(unsafe.Pointer(&color[0])))
	return icon
}
