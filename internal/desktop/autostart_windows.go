//go:build windows

package desktop

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// Start with Windows is one value under the current user's Run key. No service, no administrator rights.
const (
	autostartSupported = true
	runKey             = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue           = "Caduceus Desktop"
)

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	if err != nil {
		return false
	}
	exe, _ := os.Executable()
	return exe != "" && strings.Contains(strings.ToLower(v), strings.ToLower(exe))
}

func setAutostart(on bool, dir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		err := k.DeleteValue(runValue)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runValue, `"`+exe+`" --background --dir "`+dir+`"`)
}
