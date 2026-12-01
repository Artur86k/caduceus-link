//go:build windows

package desktop

import (
	"fmt"
	"runtime"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The usual Windows "Open" dialog, for choosing a file whose path the window needs. A page in a
// browser window may not learn the path of a file on the PC, so the program asks itself.

var (
	comdlg32             = windows.NewLazySystemDLL("comdlg32.dll")
	pGetOpenFileName     = comdlg32.NewProc("GetOpenFileNameW")
	pCommDlgExtendedErr  = comdlg32.NewProc("CommDlgExtendedError")
	pGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	pFindWindow          = user32.NewProc("FindWindowW")
	pGetWindowText       = user32.NewProc("GetWindowTextW")
)

// ownWindow is this program's window, found by its title, or 0 when it is not open. The dialog is
// tied to that window and to no other: Windows blocks the window a dialog is tied to for as long
// as the dialog is open, and that must never be a window of another program.
func ownWindow() uintptr {
	if fg, _, _ := pGetForegroundWindow.Call(); fg != 0 {
		buf := make([]uint16, 256)
		pGetWindowText.Call(fg, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if windows.UTF16ToString(buf) == WindowTitle {
			return fg
		}
	}
	t, _ := windows.UTF16PtrFromString(WindowTitle)
	h, _, _ := pFindWindow.Call(0, uintptr(unsafe.Pointer(t)))
	return h
}

// openFileName is OPENFILENAMEW.
type openFileName struct {
	structSize    uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	customFilter  *uint16
	maxCustFilter uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	fileExtension uint16
	defExt        *uint16
	custData      uintptr
	hook          uintptr
	templateName  *uint16
	reserved      uintptr
	reserved2     uint32
	flagsEx       uint32
}

const (
	ofnHideReadOnly    = 0x00000004
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
	ofnDontAddToRecent = 0x02000000
	ofnForceShowHidden = 0x10000000
)

// PickFile lets the person choose a file and returns its full path, or "" when they close the
// dialog without choosing. startDir is the folder the dialog opens in; "" leaves that to Windows.
func PickFile(title, startDir string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	buf := make([]uint16, 4096)
	filter := utf16.Encode([]rune("All files\x00*.*\x00\x00"))
	t, _ := windows.UTF16PtrFromString(title)
	ofn := openFileName{
		filter:  &filter[0],
		file:    &buf[0],
		maxFile: uint32(len(buf)),
		title:   t,
		flags:   ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly | ofnDontAddToRecent | ofnForceShowHidden,
	}
	ofn.structSize = uint32(unsafe.Sizeof(ofn))
	if startDir != "" {
		ofn.initialDir, _ = windows.UTF16PtrFromString(startDir)
	}
	// The dialog belongs to this program's window, so it opens in front of it.
	ofn.owner = ownWindow()

	if r, _, _ := pGetOpenFileName.Call(uintptr(unsafe.Pointer(&ofn))); r == 0 {
		if code, _, _ := pCommDlgExtendedErr.Call(); code != 0 {
			return "", fmt.Errorf("the file dialog could not be shown (Windows error %#x). Type the path instead", code)
		}
		return "", nil
	}
	return windows.UTF16ToString(buf), nil
}
