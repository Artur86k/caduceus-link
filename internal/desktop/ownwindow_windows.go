//go:build windows

package desktop

// The program's own window on Windows. The page is drawn by WebView2, the browser part that
// Windows 11 has built in and Windows 10 gets together with Edge, inside a window that belongs to
// this program: the taskbar shows the program's name and icon, and there are no browser keys.
//
// The window lives in a process of its own: this same program, started with --window. The process
// that serves the phones never draws anything, so a fault in the window cannot stop it, and closing
// the window gives back everything the browser part took.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateWindow        = user32.NewProc("UpdateWindow")
	pIsIconic            = user32.NewProc("IsIconic")
	pGetClassName        = user32.NewProc("GetClassNameW")
	pGetWindowPlacement  = user32.NewProc("GetWindowPlacement")
	pSetWindowPlacement  = user32.NewProc("SetWindowPlacement")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pLoadImage           = user32.NewProc("LoadImageW")
	pLoadCursor          = user32.NewProc("LoadCursorW")
	pGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	pSystemParametersInf = user32.NewProc("SystemParametersInfoW")
	pAllowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
	pSetDpiContext       = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	pCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	pDwmSetWindowAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
	pSetLastError        = kernel.NewProc("SetLastError")
)

const (
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmSetFocus      = 0x0007
	wmGetMinMaxInfo = 0x0024
	wmMoving        = 0x0216
	wmDpiChanged    = 0x02E0

	sizeMinimized     = 1
	swHide            = 0
	swShowNormal      = 1
	swShowMaximized   = 3
	swRestore         = 9
	wsOverlappedWin   = 0x00CF0000
	smCxIcon          = 11
	smCxSmIcon        = 49
	spiGetWorkArea    = 0x0030
	imageIcon         = 1
	idcArrow          = 32512
	swpNoZOrder       = 0x0004
	swpNoActivate     = 0x0010
	dwmDarkTitleBar   = 20
	asfwAny           = ^uintptr(0)
	placeFile         = "window-place.json"
	windowLogFile     = "window.log"
	webViewFolder     = "webview"
	oldBrowserFolder  = "window"
	windowWide        = 940
	windowHigh        = 760
	windowLeastWide   = 620
	windowLeastHigh   = 460
	earlyFailure      = 20 * time.Second
	exitNoAddress     = 3
	exitNoBrowserPart = 4
)

type rect struct{ left, top, right, bottom int32 }

type windowPlacement struct {
	length  uint32
	flags   uint32
	showCmd uint32
	min     point
	max     point
	normal  rect
}

type minMaxInfo struct{ reserved, maxSize, maxPosition, minTrack, maxTrack point }

// windowClass names the window of one settings folder, so that two copies of the program with
// different folders never take each other's window for their own.
func windowClass(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return "CaduceusLinkDesktop-" + hex.EncodeToString(sum[:6])
}

func findOwnWindow(dir string) uintptr {
	c, _ := windows.UTF16PtrFromString(windowClass(dir))
	h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(c)), 0)
	return h
}

func raise(hwnd uintptr) {
	if min, _, _ := pIsIconic.Call(hwnd); min != 0 {
		pShowWindow.Call(hwnd, swRestore)
	}
	pSetForegroundWindow.Call(hwnd)
}

// AllowForeground lets the window come to the front although it belongs to another process than
// the one the person has just clicked in or started.
func AllowForeground() { pAllowSetForeground.Call(asfwAny) }

// CloseOwnWindow closes the window of this settings folder, if it is open.
func CloseOwnWindow(dir string) {
	if h := findOwnWindow(dir); h != 0 {
		pPostMessage.Call(h, wmClose, 0, 0)
	}
}

// webViewVersion is the version of WebView2 on this PC, "" when it is not there.
func webViewVersion() string {
	const client = `\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, at := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node` + client},
		{registry.LOCAL_MACHINE, `SOFTWARE` + client},
		{registry.CURRENT_USER, `Software` + client},
	} {
		k, err := registry.OpenKey(at.root, at.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("pv")
		k.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return v
		}
	}
	return ""
}

var (
	ownWindowStart sync.Mutex
	oldProfileOnce sync.Once
)

// openOwnWindow shows the program's own window and reports whether it could. Where it cannot, the
// caller shows the page in a browser instead. fallback does the same later, for a window that was
// started and failed at once.
func openOwnWindow(dir string, fallback func()) bool {
	if strings.EqualFold(os.Getenv("CADUCEUS_WINDOW"), "browser") {
		return false
	}
	ownWindowStart.Lock()
	defer ownWindowStart.Unlock()
	if h := findOwnWindow(dir); h != 0 {
		raise(h)
		return true
	}
	if webViewVersion() == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	cmd := exec.Command(exe, "--window", "--dir", dir)
	if err := cmd.Start(); err != nil {
		return false
	}
	pAllowSetForeground.Call(uintptr(cmd.Process.Pid))
	started := time.Now()
	gone := make(chan struct{})
	go func() {
		err := cmd.Wait()
		close(gone)
		if err != nil && time.Since(started) < earlyFailure {
			fallback()
		}
	}()
	// Wait until the window is there, so that a second click does not start a second one.
	for i := 0; i < 60 && findOwnWindow(dir) == 0; i++ {
		select {
		case <-gone:
			return true
		case <-time.After(50 * time.Millisecond):
		}
	}
	oldProfileOnce.Do(func() {
		go func() {
			select {
			case <-gone:
			case <-time.After(earlyFailure):
				removeOldBrowserProfile(dir)
			}
		}()
	})
	return true
}

// removeOldBrowserProfile deletes the folder in which earlier versions let Edge keep its files for
// the window: hundreds of megabytes that the program's own window has no use for. It is left alone
// while such an Edge window is still open.
func removeOldBrowserProfile(dir string) {
	old := filepath.Join(dir, oldBrowserFolder)
	// "Local State" is the file every Chromium-type browser keeps at the top of its folder: without
	// it this is not such a folder, and it is not touched.
	if _, err := os.Stat(filepath.Join(old, "Local State")); err != nil {
		return
	}
	if browserWindowOpen() {
		return
	}
	os.RemoveAll(old)
}

// browserWindowOpen says whether a browser still shows the program's page as a window. Tests put
// their own answer in its place.
var browserWindowOpen = func() bool {
	t, _ := windows.UTF16PtrFromString(WindowTitle)
	h, _, _ := pFindWindow.Call(0, uintptr(unsafe.Pointer(t)))
	if h == 0 {
		return false
	}
	buf := make([]uint16, 128)
	pGetClassName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.HasPrefix(windows.UTF16ToString(buf), "Chrome_")
}

// ownWin is the window of the process started with --window.
type ownWin struct {
	hwnd       uintptr
	dir        string
	browser    *edge.Chromium
	ready      bool // the browser part is in the window
	closeAsked bool // the window was closed before the browser part was ready
	scale      float64
}

var theWindow *ownWin

func ownWindowProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	w := theWindow
	if w == nil || w.hwnd != hwnd && w.hwnd != 0 {
		r, _, _ := pDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
		return r
	}
	switch message {
	case wmSize:
		if w.ready {
			if wParam == sizeMinimized {
				w.browser.Hide()
			} else {
				w.browser.Show()
				w.browser.Resize()
			}
		}
		return 0
	case wmMove, wmMoving:
		if w.ready {
			w.browser.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		if wParam&0xFFFF != 0 && w.ready {
			w.browser.Focus()
		}
		return 0
	case wmSetFocus:
		if w.ready {
			w.browser.Focus()
		}
		return 0
	case wmGetMinMaxInfo:
		// lParam is a pointer Windows owns for the length of this call.
		info := *(**minMaxInfo)(unsafe.Pointer(&lParam))
		info.minTrack = point{int32(windowLeastWide * w.scale), int32(windowLeastHigh * w.scale)}
		return 0
	case wmDpiChanged:
		// Moved to a screen with another scale: Windows proposes the matching size.
		if dpi := wParam & 0xFFFF; dpi >= 96 {
			w.scale = float64(dpi) / 96
		}
		r := *(**rect)(unsafe.Pointer(&lParam))
		pSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), swpNoZOrder|swpNoActivate)
		return 0
	case wmClose:
		if !w.ready {
			// The browser part is still being made and expects its window: hide now, go when it is done.
			w.closeAsked = true
			pShowWindow.Call(hwnd, swHide)
			return 0
		}
		w.savePlace()
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

type savedPlace struct {
	Left, Top, Right, Bottom int32
	Max                      bool
}

func (w *ownWin) savePlace() {
	wp := windowPlacement{}
	wp.length = uint32(unsafe.Sizeof(wp))
	if r, _, _ := pGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&wp))); r == 0 {
		return
	}
	n := wp.normal
	b, _ := json.Marshal(savedPlace{n.left, n.top, n.right, n.bottom, wp.showCmd == swShowMaximized})
	os.WriteFile(filepath.Join(w.dir, placeFile), b, 0o600)
}

// restorePlace puts the window where it was closed the last time and returns how to show it.
// Windows itself moves a window back into view when its screen is no longer there.
func (w *ownWin) restorePlace() uintptr {
	b, err := os.ReadFile(filepath.Join(w.dir, placeFile))
	var p savedPlace
	if err != nil || json.Unmarshal(b, &p) != nil || p.Right-p.Left < 200 || p.Bottom-p.Top < 150 {
		return swShowNormal
	}
	wp := windowPlacement{showCmd: swHide, normal: rect{p.Left, p.Top, p.Right, p.Bottom}}
	wp.length = uint32(unsafe.Sizeof(wp))
	pSetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&wp)))
	if p.Max {
		return swShowMaximized
	}
	return swShowNormal
}

// windowAddress is the address the running program serves its page at, with the key that opens it.
func windowAddress(dir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(dir, runFile))
	if err != nil {
		return "", false
	}
	var r struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &r) != nil || r.Port <= 0 || r.Port > 65535 || r.Token == "" {
		return "", false
	}
	return fmt.Sprintf("http://127.0.0.1:%d/open?k=%s", r.Port, r.Token), true
}

func appsUseDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func ownIcon(instance uintptr, metric uintptr) uintptr {
	size, _, _ := pGetSystemMetrics.Call(metric)
	// 1 is the icon the program file carries: see caduceus.rc.
	if h, _, _ := pLoadImage.Call(instance, 1, imageIcon, size, size, 0); h != 0 {
		return h
	}
	h, _, _ := pCreateIconFromResEx.Call(uintptr(unsafe.Pointer(&WindowIcon[0])), uintptr(len(WindowIcon)), 1, iconVersion, size, size, 0)
	return h
}

// calm runs one call into the browser part again when it only seemed to fail. The library reads
// success from the thread's last error, which an earlier, unrelated call may have left behind.
func calm(call func() error) error {
	var err error
	for i := 0; i < 3; i++ {
		pSetLastError.Call(0)
		if err = call(); err == nil {
			return nil
		}
	}
	return err
}

// RunOwnWindow is the whole life of the process started with --window: it shows the window, and
// returns when the window is closed. What it returns is the process's exit code; anything but 0
// tells the program that started it to show the page in a browser instead.
func RunOwnWindow(dir string) int {
	runtime.LockOSThread()
	if f, err := os.OpenFile(filepath.Join(dir, windowLogFile), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		log.SetOutput(f)
		defer f.Close()
	}
	url, ok := windowAddress(dir)
	if !ok {
		log.Print("the program is not running for this settings folder")
		return exitNoAddress
	}
	if h := findOwnWindow(dir); h != 0 {
		raise(h)
		return 0
	}
	// Sharp text on screens with a scale other than 100%.
	if pSetDpiContext.Find() != nil {
		pSetProcessDPIAware.Call()
	} else if r, _, _ := pSetDpiContext.Call(^uintptr(3)); r == 0 { // per monitor, version 2
		pSetProcessDPIAware.Call()
	}
	w := &ownWin{dir: dir, scale: 1}
	if pGetDpiForSystem.Find() == nil {
		if dpi, _, _ := pGetDpiForSystem.Call(); dpi >= 96 {
			w.scale = float64(dpi) / 96
		}
	}
	// The page takes no video memory: a PC that runs a language model needs all of it, and a page
	// of text and buttons is drawn just as well without.
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--disable-gpu")
	}

	// The colours of the page, so the window does not flash white before the page is drawn.
	dark := appsUseDark()
	red, green, blue := uint8(0xf3), uint8(0xf6), uint8(0xfa)
	if dark {
		red, green, blue = 0x0f, 0x15, 0x20
	}
	instance, _, _ := pGetModuleHandle.Call(0)
	class, _ := windows.UTF16PtrFromString(windowClass(dir))
	title, _ := windows.UTF16PtrFromString(WindowTitle)
	cursor, _, _ := pLoadCursor.Call(0, idcArrow)
	brush, _, _ := pCreateSolidBrush.Call(uintptr(red) | uintptr(green)<<8 | uintptr(blue)<<16)
	wc := wndClassEx{wndProc: syscall.NewCallback(ownWindowProc), instance: instance, className: class,
		icon: ownIcon(instance, smCxIcon), iconSm: ownIcon(instance, smCxSmIcon), cursor: cursor, background: brush}
	wc.size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		log.Print("cannot make the window: ", err)
		return 1
	}
	// In the middle of the screen, no larger than the screen.
	var area rect
	pSystemParametersInf.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0)
	wide, high := int32(windowWide*w.scale), int32(windowHigh*w.scale)
	if aw := area.right - area.left; aw > 0 && wide > aw {
		wide = aw
	}
	if ah := area.bottom - area.top; ah > 0 && high > ah {
		high = ah
	}
	x, y := area.left+(area.right-area.left-wide)/2, area.top+(area.bottom-area.top-high)/2
	theWindow = w
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), wsOverlappedWin,
		uintptr(x), uintptr(y), uintptr(wide), uintptr(high), 0, 0, instance, 0)
	if hwnd == 0 {
		log.Print("cannot make the window: ", err)
		return 1
	}
	w.hwnd = hwnd
	if dark {
		on := uint32(1)
		pDwmSetWindowAttr.Call(hwnd, dwmDarkTitleBar, uintptr(unsafe.Pointer(&on)), 4)
	}
	pShowWindow.Call(hwnd, w.restorePlace())
	pUpdateWindow.Call(hwnd)
	pSetForegroundWindow.Call(hwnd)

	w.browser = edge.NewChromium()
	w.browser.DataPath = filepath.Join(dir, webViewFolder)
	if !w.browser.Embed(hwnd) {
		log.Print("WebView2 could not be started")
		pDestroyWindow.Call(hwnd)
		return exitNoBrowserPart
	}
	if w.closeAsked {
		pDestroyWindow.Call(hwnd)
		return 0
	}
	// A window of the program, not a browser: no reload, no developer tools, no status line.
	var settings *edge.ICoreWebViewSettings
	if err := calm(func() (err error) { settings, err = w.browser.GetSettings(); return }); err == nil && settings != nil {
		calm(func() error { return settings.PutAreDevToolsEnabled(false) })
		calm(func() error { return settings.PutIsStatusBarEnabled(false) })
		calm(func() error { return settings.PutAreBrowserAcceleratorKeysEnabled(false) })
		keys := true
		calm(func() (err error) { keys, err = settings.GetAreBrowserAcceleratorKeysEnabled(); return })
		log.Print("browser keys on: ", keys)
	} else {
		log.Print("the settings of the browser part could not be reached: ", err)
	}
	if c := w.browser.GetController(); c != nil {
		if c2 := c.GetICoreWebView2Controller2(); c2 != nil {
			c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: red, G: green, B: blue})
		}
	}
	w.ready = true
	w.browser.Resize()
	w.browser.Navigate(url)
	w.browser.Focus()
	log.Print("window open")

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	return 0
}
