//go:build !windows

package desktop

// A window of the program's own exists on Windows only: see ownwindow_windows.go. Everywhere else
// a Chromium-type browser shows the page as a window without browser controls.

func openOwnWindow(dir string, fallback func()) bool { return false }

// RunOwnWindow has nothing to run on this system.
func RunOwnWindow(dir string) int { return 1 }

// CloseOwnWindow has no window to close on this system.
func CloseOwnWindow(dir string) {}

// AllowForeground is needed on Windows only.
func AllowForeground() {}
