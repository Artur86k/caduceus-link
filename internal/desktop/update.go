package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Looking for a newer version.
//
// Caduceus Link is published on GitHub, and GitHub can be asked for the newest release without
// an account. That is done only when the user clicks "Check for updates" in the window: the
// program never looks by itself. It installs nothing either. It shows what it found, and a
// second button opens the page of that release in the user's own browser.

const (
	releasesHome = "https://github.com/Artur86k/caduceus-link/"
	releasesAPI  = "https://api.github.com/repos/Artur86k/caduceus-link/releases/latest"
)

var versionShape = regexp.MustCompile(`^\d+(\.\d+){1,3}$`)

// newerVersion reports whether version found is later than version mine: 0.1.10 is later than 0.1.9.
func newerVersion(found, mine string) bool {
	a, b := strings.Split(found, "."), strings.Split(mine, ".")
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, _ = strconv.Atoi(strings.SplitN(b[i], "-", 2)[0]) // "0-dev" counts as 0
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// readRelease takes the version and the page of a release out of GitHub's answer. The page is
// used only when it lies in the program's own place on GitHub.
func readRelease(b []byte) (version, page string, err error) {
	var r struct {
		Tag  string `json:"tag_name"`
		Page string `json:"html_url"`
	}
	if json.Unmarshal(b, &r) != nil {
		return "", "", errors.New("GitHub gave an answer that could not be read")
	}
	version = strings.TrimPrefix(strings.TrimSpace(r.Tag), "v")
	if !versionShape.MatchString(version) {
		return "", "", errors.New("GitHub gave an answer that could not be read")
	}
	page = r.Page
	if !strings.HasPrefix(page, releasesHome+"releases/") {
		page = releasesHome + "releases/latest"
	}
	return version, page, nil
}

// newestRelease asks GitHub for the newest release.
func newestRelease(ctx context.Context, address string) (version, page string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "caduceus-link")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", errors.New("GitHub could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", errors.New("GitHub answered " + resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", errors.New("GitHub could not be reached")
	}
	return readRelease(b)
}

func (a *App) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	version, page, err := newestRelease(r.Context(), releasesAPI)
	if err != nil {
		fail(w, err)
		return
	}
	newer := newerVersion(version, a.Version)
	a.mu.Lock()
	a.updatePage = ""
	if newer {
		a.updatePage = page
	}
	a.mu.Unlock()
	a.log.Info("looked for a newer version", "newest", version, "newer", newer)
	reply(w, map[string]any{"current": a.Version, "newest": version, "newer": newer})
}

// handleUpdateOpen shows the page of the release the last look found, in the user's browser.
// The window names no address: only the page found here, in the program's place on GitHub, is opened.
func (a *App) handleUpdateOpen(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	a.mu.Lock()
	page := a.updatePage
	a.mu.Unlock()
	if !strings.HasPrefix(page, releasesHome) {
		fail(w, errors.New("check for updates first"))
		return
	}
	if err := openAddress(page); err != nil {
		fail(w, errors.New("the browser could not be opened: "+err.Error()))
		return
	}
	reply(w, map[string]bool{"opened": true})
}

// openAddress hands a web address to whatever opens web addresses on this system.
func openAddress(address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		cmd = exec.Command("open", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
