package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ForgetPath is asked by the phone when a temporary chat is erased. The body names the files the
// phone sent to Hermes for that chat, by the paths Hermes gave for them:
//
//	{"paths": ["C:\\...\\hermes\\attachments\\letter.pdf"]}
//
// Hermes erases a chat but keeps what was sent to it, so the agent deletes those files. It
// deletes nothing else: a path is obeyed only when it is an ordinary file lying directly in one
// of Hermes's folders of uploads.
const ForgetPath = "/caduceus/forget"

// hermesHomes lists the folders Hermes may keep its things in on this PC.
func hermesHomes() []string {
	var homes []string
	if d := os.Getenv("HERMES_HOME"); d != "" {
		homes = append(homes, d)
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			homes = append(homes, filepath.Join(d, "hermes"))
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		homes = append(homes, filepath.Join(h, ".hermes"))
	}
	return homes
}

// uploadFolders lists the folders Hermes puts files from a chat into: one for pictures and one
// for other files, in the main profile and in every other profile.
func uploadFolders(homes []string) []string {
	var out []string
	add := func(dir string) {
		for _, name := range []string{"attachments", "images"} {
			if real, err := filepath.EvalSymlinks(filepath.Join(dir, name)); err == nil {
				out = append(out, real)
			}
		}
	}
	for _, home := range homes {
		add(home)
		profiles, _ := os.ReadDir(filepath.Join(home, "profiles"))
		for _, p := range profiles {
			if p.IsDir() {
				add(filepath.Join(home, "profiles", p.Name()))
			}
		}
	}
	return out
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// forget deletes those of the paths that are ordinary files directly inside one of the folders,
// and reports how many it deleted.
func forget(paths, folders []string) (deleted int) {
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue // gone already, a folder, or a link that may lead anywhere
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			continue
		}
		for _, f := range folders {
			if samePath(dir, f) {
				if os.Remove(p) == nil {
					deleted++
				}
				break
			}
		}
	}
	return deleted
}

func (p *hermesProxy) handleForget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paths []string `json:"paths"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	w.Header().Set("Content-Type", "application/json")
	if json.Unmarshal(b, &in) != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "the paths to forget were not understood"})
		return
	}
	n := forget(in.Paths, uploadFolders(hermesHomes()))
	p.t.log.Info("files of an erased chat were deleted", "asked", len(in.Paths), "deleted", n)
	json.NewEncoder(w).Encode(map[string]any{"deleted": n})
}
