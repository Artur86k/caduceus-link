package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// WindowTitle is the title of the program's window: the <title> of ui.html.
const WindowTitle = "Caduceus Link Desktop"

// AppID names the program to a Linux desktop: its menu entry, its icon and the class of its window.
const AppID = "caduceus-link-desktop"

// browsers lists programs that can show a page as a standalone window, most likely first.
func browsers() []string {
	var out []string
	switch runtime.GOOS {
	case "windows":
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			if root == "" {
				continue
			}
			out = append(out,
				filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(root, "Chromium", "Application", "chrome.exe"),
				filepath.Join(root, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"))
		}
	case "darwin":
		out = append(out,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium")
	default:
		for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"} {
			if p, err := exec.LookPath(name); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// OpenWindow shows the program's window. On Windows that is a window of its own, see
// ownwindow_windows.go; where there is none, a browser shows the page as a window.
func OpenWindow(url, dataDir string) error {
	if openOwnWindow(dataDir, func() { openInBrowser(url, dataDir) }) {
		return nil
	}
	return openInBrowser(url, dataDir)
}

// openInBrowser shows the page as a window of a browser. The browser gets a profile folder of its
// own, so the window shares no cookies, history or extensions with the user's everyday browsing.
func openInBrowser(url, dataDir string) error {
	profile := filepath.Join(dataDir, "window")
	for _, exe := range browsers() {
		if _, err := os.Stat(exe); err != nil {
			continue
		}
		args := []string{"--app=" + url, "--user-data-dir=" + profile, "--window-size=940,760",
			"--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-extensions"}
		if runtime.GOOS == "linux" {
			// With a class of its own the window belongs to the program's menu entry, not to the browser's.
			args = append(args, "--class="+AppID)
		}
		cmd := exec.Command(exe, args...)
		if err := cmd.Start(); err == nil {
			go cmd.Wait()
			return nil
		}
	}
	// No such browser: fall back to whatever opens web addresses on this system.
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
