//go:build !windows && !linux

package desktop

import (
	"fmt"
	"os"
)

// Alert tells the person something the program cannot show in its own window.
func Alert(title, text string) { fmt.Fprintln(os.Stderr, title+": "+text) }

// RunTray has no icon to show on this system yet. It waits until quit is closed.
func RunTray(tip string, icon []byte, onOpen func(), onQuit func(), quit <-chan struct{}) error {
	<-quit
	return nil
}
