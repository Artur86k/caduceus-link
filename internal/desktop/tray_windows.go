//go:build windows

package desktop

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The icon next to the clock, made with plain Windows calls so no extra library is needed.
// Left click opens the window. Right click shows a two-line menu: open, quit.

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	kernel  = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassEx      = user32.NewProc("RegisterClassExW")
	pCreateWindowEx       = user32.NewProc("CreateWindowExW")
	pDefWindowProc        = user32.NewProc("DefWindowProcW")
	pDestroyWindow        = user32.NewProc("DestroyWindow")
	pGetMessage           = user32.NewProc("GetMessageW")
	pTranslateMessage     = user32.NewProc("TranslateMessage")
	pDispatchMessage      = user32.NewProc("DispatchMessageW")
	pPostMessage          = user32.NewProc("PostMessageW")
	pPostQuitMessage      = user32.NewProc("PostQuitMessage")
	pCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	pAppendMenu           = user32.NewProc("AppendMenuW")
	pTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	pDestroyMenu          = user32.NewProc("DestroyMenu")
	pGetCursorPos         = user32.NewProc("GetCursorPos")
	pSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	pCreateIconFromResEx  = user32.NewProc("CreateIconFromResourceEx")
	pLoadIcon             = user32.NewProc("LoadIconW")
	pRegisterWindowMsg    = user32.NewProc("RegisterWindowMessageW")
	pShellNotifyIcon      = shell32.NewProc("Shell_NotifyIconW")
	pMessageBox           = user32.NewProc("MessageBoxW")
	pGetModuleHandle      = kernel.NewProc("GetModuleHandleW")
	errTrayAlreadyRunning = errors.New("the tray icon is already running")
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmApp         = 0x8000
	wmTray        = wmApp + 1
	nimAdd        = 0
	nimDelete     = 2
	nifMessage    = 1
	nifIcon       = 2
	nifTip        = 4
	mfString      = 0x0000
	mfSeparator   = 0x0800
	tpmRightBtn   = 0x0002
	tpmReturnCmd  = 0x0100
	tpmNoNotify   = 0x0080
	idiApp        = 32512
	menuOpen      = 1
	menuQuit      = 2
	iconVersion   = 0x00030000
	lrDefaultSize = 0x0040
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type notifyIconData struct {
	size            uint32
	hwnd            uintptr
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            uintptr
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	version         uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guid            windows.GUID
	balloonIcon     uintptr
}

type tray struct {
	hwnd        uintptr
	icon        uintptr
	tip         string
	taskbarMade uint32
	onOpen      func()
	onQuit      func()
}

var theTray *tray

func (t *tray) data() *notifyIconData {
	d := &notifyIconData{hwnd: t.hwnd, id: 1, flags: nifMessage | nifIcon | nifTip, callbackMessage: wmTray, icon: t.icon}
	d.size = uint32(unsafe.Sizeof(*d))
	tip, _ := windows.UTF16FromString(t.tip)
	copy(d.tip[:len(d.tip)-1], tip)
	return d
}

func (t *tray) add() {
	pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(t.data())))
}

func (t *tray) menu() {
	m, _, _ := pCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer pDestroyMenu.Call(m)
	open, _ := windows.UTF16PtrFromString("Open Caduceus Link Desktop")
	quit, _ := windows.UTF16PtrFromString("Quit")
	pAppendMenu.Call(m, mfString, menuOpen, uintptr(unsafe.Pointer(open)))
	pAppendMenu.Call(m, mfSeparator, 0, 0)
	pAppendMenu.Call(m, mfString, menuQuit, uintptr(unsafe.Pointer(quit)))
	var p point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	// Without this the menu would stay open when the user clicks somewhere else.
	pSetForegroundWindow.Call(t.hwnd)
	id, _, _ := pTrackPopupMenu.Call(m, tpmRightBtn|tpmReturnCmd|tpmNoNotify, uintptr(p.x), uintptr(p.y), 0, t.hwnd, 0)
	switch id {
	case menuOpen:
		go t.onOpen()
	case menuQuit:
		go t.onQuit()
	}
}

func trayProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	t := theTray
	if t != nil {
		switch {
		case message == wmTray:
			switch uint32(lParam) & 0xFFFF {
			case wmLButtonUp:
				go t.onOpen()
			case wmRButtonUp:
				t.menu()
			}
			return 0
		case message == wmClose:
			pDestroyWindow.Call(hwnd)
			return 0
		case message == wmDestroy:
			pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(t.data())))
			pPostQuitMessage.Call(0)
			return 0
		case t.taskbarMade != 0 && message == t.taskbarMade:
			// Explorer was restarted and forgot every icon.
			t.add()
			return 0
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

// RunTray shows the icon and handles its clicks until quit is closed. It must be called from the
// main goroutine and keeps it.
func RunTray(tip string, icon []byte, onOpen func(), onQuit func(), quit <-chan struct{}) error {
	if theTray != nil {
		return errTrayAlreadyRunning
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	instance, _, _ := pGetModuleHandle.Call(0)
	className, _ := windows.UTF16PtrFromString("CaduceusDesktopTray")
	wc := wndClassEx{wndProc: syscall.NewCallback(trayProc), instance: instance, className: className}
	wc.size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return errors.New("cannot create the tray icon: " + err.Error())
	}
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		return errors.New("cannot create the tray icon: " + err.Error())
	}

	t := &tray{hwnd: hwnd, tip: tip, onOpen: onOpen, onQuit: onQuit}
	if len(icon) > 0 {
		t.icon, _, _ = pCreateIconFromResEx.Call(uintptr(unsafe.Pointer(&icon[0])), uintptr(len(icon)), 1, iconVersion, 0, 0, lrDefaultSize)
	}
	if t.icon == 0 {
		t.icon, _, _ = pLoadIcon.Call(0, idiApp)
	}
	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	made, _, _ := pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(name)))
	t.taskbarMade = uint32(made)
	theTray = t
	t.add()

	go func() {
		<-quit
		pPostMessage.Call(hwnd, wmClose, 0, 0)
	}()

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	theTray = nil
	return nil
}

// Alert tells the person something the program cannot show in its own window: it has no console,
// so without this a failed start would be silent.
func Alert(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	const mbOK, mbIconInformation, mbSetForeground = 0x0, 0x40, 0x10000
	pMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbOK|mbIconInformation|mbSetForeground)
}
