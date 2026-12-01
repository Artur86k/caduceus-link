//go:build !linux

package desktop

// RegisterApp has nothing to do on this system: only a Linux desktop needs a menu entry before a
// window can have its own icon and name.
func RegisterApp(dir string, defaultDir bool) {}
