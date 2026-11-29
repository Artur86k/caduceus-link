//go:build !windows

package desktop

// RunTray has no icon to show on this system yet. It waits until quit is closed.
func RunTray(tip string, icon []byte, onOpen func(), onQuit func(), quit <-chan struct{}) error {
	<-quit
	return nil
}
