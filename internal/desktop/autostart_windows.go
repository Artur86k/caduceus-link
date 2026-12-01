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
	runValue           = "Caduceus Link Desktop"
	legacyRunValue     = "Caduceus Desktop" // the program's name before 0.1.0
)

func runCommand(exe, dir string) string { return `"` + exe + `" --background --dir "` + dir + `"` }

// RefreshAutostart keeps "start with Windows" pointing at this program. It takes over an entry
// written under the program's earlier name, and corrects one that names a place the program was
// moved away from. Only an entry for the same settings folder is touched, so a second copy that
// runs with another folder leaves the first one's entry alone.
func RefreshAutostart(dir string) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	mine := func(v string) bool { return strings.Contains(strings.ToLower(v), strings.ToLower(`--dir "`+dir+`"`)) }
	want := runCommand(exe, dir)
	if v, _, err := k.GetStringValue(legacyRunValue); err == nil && mine(v) {
		if k.SetStringValue(runValue, want) == nil {
			k.DeleteValue(legacyRunValue)
		}
		return
	}
	if v, _, err := k.GetStringValue(runValue); err == nil && mine(v) && v != want {
		k.SetStringValue(runValue, want)
	}
}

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
		k.DeleteValue(legacyRunValue)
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
	k.DeleteValue(legacyRunValue)
	return k.SetStringValue(runValue, runCommand(exe, dir))
}
