//go:build !windows && !linux

package desktop

import "errors"

// PickFile is only wired up for Windows so far.
func PickFile(title, startDir string) (string, error) {
	return "", errors.New("choosing a file in a dialog is not available on this system yet. Type the path instead")
}
