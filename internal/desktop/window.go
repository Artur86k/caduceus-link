package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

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

// OpenWindow shows the page as its own window. The browser gets a profile folder of its own, so
// the window shares no cookies, history or extensions with the user's everyday browsing.
func OpenWindow(url, dataDir string) error {
	profile := filepath.Join(dataDir, "window")
	for _, exe := range browsers() {
		if _, err := os.Stat(exe); err != nil {
			continue
		}
		cmd := exec.Command(exe, "--app="+url, "--user-data-dir="+profile, "--window-size=940,760",
			"--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-extensions")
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
