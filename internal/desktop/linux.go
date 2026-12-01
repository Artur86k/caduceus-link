//go:build linux

package desktop

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// What a Linux desktop needs from the program, done with what a normal desktop installation has:
// a menu entry so the window gets its own icon and name, an entry for starting at login, the
// icon in the top bar, and small windows for messages and for choosing a file.

// systemEntry is the menu entry a package installs. When it is there, the program adds none of its own.
const systemEntry = "/usr/share/applications/" + AppID + ".desktop"

//go:embed tray_linux.py
var trayScript []byte

func graphical() bool { return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" }

// execQuote writes one argument the way the "Exec" line of a desktop entry wants it.
func execQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}

func entry(name, exe string, args []string, extra string) string {
	line := execQuote(exe)
	for _, a := range args {
		if strings.HasPrefix(a, "--") {
			line += " " + a
		} else {
			line += " " + execQuote(a)
		}
	}
	return "[Desktop Entry]\nType=Application\nName=" + name + "\nComment=Your phone's private line to Hermes on this PC\n" +
		"Exec=" + line + "\nIcon=" + AppID + "\nTerminal=false\nCategories=Network;\nStartupWMClass=" + AppID + "\n" + extra
}

// writeIfChanged writes a file only when its content would change, and reports whether it did.
func writeIfChanged(path string, data []byte, mode os.FileMode) bool {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return false
	}
	return os.WriteFile(path, data, mode) == nil
}

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share")
}

// RegisterApp gives a program that was not installed from a package its entry in the desktop's
// menu, for this user only. With it the window has its own icon and name in the dock and is not
// counted as a window of the browser that draws it.
func RegisterApp(dir string, defaultDir bool) {
	own := filepath.Join(dataHome(), "applications", AppID+".desktop")
	if _, err := os.Stat(systemEntry); err == nil {
		// Installed from a package. An entry this user got from an unpacked copy before would hide the package's.
		if b, err := os.ReadFile(own); err == nil && strings.Contains(string(b), "StartupWMClass="+AppID) {
			os.Remove(own)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	writeIfChanged(filepath.Join(dataHome(), "icons", "hicolor", "128x128", "apps", AppID+".png"), WindowIcon, 0o644)
	var args []string
	if !defaultDir {
		args = []string{"--dir", dir}
	}
	writeIfChanged(own, []byte(entry(WindowTitle, exe, args, "")), 0o644)
}

// ---- start at login ----

const autostartSupported = true

func autostartFile() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "autostart", AppID+".desktop")
}

func autostartEntry(exe, dir string) string {
	return entry(WindowTitle, exe, []string{"--background", "--dir", dir}, "X-GNOME-Autostart-enabled=true\n")
}

func autostartEnabled() bool {
	b, err := os.ReadFile(autostartFile())
	if err != nil {
		return false
	}
	exe, _ := os.Executable()
	return exe != "" && strings.Contains(string(b), execQuote(exe)) && !strings.Contains(string(b), "Hidden=true")
}

func setAutostart(on bool, dir string) error {
	f := autostartFile()
	if f == "" {
		return errors.New("the folder for programs that start at login was not found")
	}
	if !on {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(autostartEntry(exe, dir)), 0o644)
}

// RefreshAutostart keeps the entry for starting at login pointing at this program when the
// program was moved. Only an entry for the same settings folder is touched.
func RefreshAutostart(dir string) {
	f := autostartFile()
	b, err := os.ReadFile(f)
	if err != nil || !strings.Contains(string(b), "--dir "+execQuote(dir)) {
		return
	}
	if exe, err := os.Executable(); err == nil {
		writeIfChanged(f, []byte(autostartEntry(exe, dir)), 0o644)
	}
}

// ---- small windows ----

// Alert tells the person something the program cannot show in its own window.
func Alert(title, text string) {
	if z, err := exec.LookPath("zenity"); err == nil && graphical() {
		if exec.Command(z, "--info", "--no-wrap", "--title="+title, "--text="+text).Run() == nil {
			return
		}
	}
	fmt.Fprintln(os.Stderr, title+": "+text)
}

// PickFile lets the person choose a file and returns its full path, or "" when they close the
// dialog without choosing.
func PickFile(title, startDir string) (string, error) {
	z, err := exec.LookPath("zenity")
	if err != nil || !graphical() {
		return "", errors.New("no dialog for choosing a file on this system (the program zenity is missing). Type the path instead")
	}
	args := []string{"--file-selection", "--title=" + title}
	if startDir != "" {
		args = append(args, "--filename="+strings.TrimRight(startDir, "/")+"/")
	}
	out, err := exec.Command(z, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return "", nil // closed without choosing
		}
		return "", errors.New("the dialog for choosing a file could not be shown. Type the path instead")
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// ---- the icon in the top bar ----

// RunTray shows the icon in the top bar until quit is closed. The icon is drawn by a small
// helper in Python, which a desktop installation has. Where the helper cannot run, or the desktop
// shows no such icons, the program runs without one: the window is opened by starting the
// program again, and closed for good with Quit in the window.
func RunTray(tip string, icon []byte, onOpen func(), onQuit func(), quit <-chan struct{}) error {
	py, err := exec.LookPath("python3")
	cache, err2 := os.UserCacheDir()
	if err != nil || err2 != nil || !graphical() {
		<-quit
		return nil
	}
	dir := filepath.Join(cache, "caduceus", "tray")
	writeIfChanged(filepath.Join(dir, AppID+".png"), WindowIcon, 0o644)
	script := filepath.Join(dir, "tray.py")
	writeIfChanged(script, trayScript, 0o644)

	cmd := exec.Command(py, script, tip, AppID, dir)
	stdin, err := cmd.StdinPipe() // the helper ends when this is closed, also when the program dies
	if err != nil {
		<-quit
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		<-quit
		return nil
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			switch strings.TrimSpace(sc.Text()) {
			case "open":
				go onOpen()
			case "quit":
				go onQuit()
			}
		}
		cmd.Wait()
	}()
	<-quit
	stdin.Close()
	cmd.Process.Kill()
	return nil
}
