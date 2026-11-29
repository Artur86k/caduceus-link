//go:build !windows

package desktop

import "errors"

// Starting with the computer is only wired up for Windows so far.
const autostartSupported = false

func autostartEnabled() bool { return false }

func setAutostart(on bool, dir string) error {
	return errors.New("starting with the computer is not available on this system yet")
}
