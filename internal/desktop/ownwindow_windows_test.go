//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each settings folder has a window name of its own, whatever way the folder is written.
func TestWindowClassBelongsToTheFolder(t *testing.T) {
	a := t.TempDir()
	if windowClass(a) != windowClass(strings.ToUpper(a)) || windowClass(a) != windowClass(filepath.Join(a, "x", "..")) {
		t.Fatal("one folder, written in two ways, got two names")
	}
	if windowClass(a) == windowClass(filepath.Join(a, "other")) {
		t.Fatal("two folders got one name")
	}
}

// The window finds the page through the file the running program writes, and through nothing else.
func TestWindowAddress(t *testing.T) {
	dir := t.TempDir()
	if _, ok := windowAddress(dir); ok {
		t.Fatal("an address without a running program")
	}
	for _, bad := range []string{``, `{}`, `{"port":0,"token":"k"}`, `{"port":70000,"token":"k"}`, `{"port":4000,"token":""}`, `not json`} {
		os.WriteFile(filepath.Join(dir, runFile), []byte(bad), 0o600)
		if u, ok := windowAddress(dir); ok {
			t.Fatalf("%q gave the address %q", bad, u)
		}
	}
	os.WriteFile(filepath.Join(dir, runFile), []byte(`{"port":4000,"token":"abc","pid":1}`), 0o600)
	if u, ok := windowAddress(dir); !ok || u != "http://127.0.0.1:4000/open?k=abc" {
		t.Fatalf("got %q, %v", u, ok)
	}
}

// The folder of the earlier, browser-drawn window is deleted only when it is such a folder and no
// browser window is using it.
func TestOldBrowserProfileIsRemovedWithCare(t *testing.T) {
	real := browserWindowOpen
	defer func() { browserWindowOpen = real }()
	open := false
	browserWindowOpen = func() bool { return open }

	dir := t.TempDir()
	old := filepath.Join(dir, oldBrowserFolder)
	os.MkdirAll(filepath.Join(old, "Default"), 0o700)
	os.WriteFile(filepath.Join(old, "Default", "notes"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "agent.json"), []byte("{}"), 0o600)

	removeOldBrowserProfile(dir)
	if _, err := os.Stat(filepath.Join(old, "Default", "notes")); err != nil {
		t.Fatal("a folder that is not a browser's was deleted")
	}
	os.WriteFile(filepath.Join(old, "Local State"), []byte("{}"), 0o600)
	open = true
	removeOldBrowserProfile(dir)
	if _, err := os.Stat(old); err != nil {
		t.Fatal("the folder was deleted under an open browser window")
	}
	open = false
	removeOldBrowserProfile(dir)
	if _, err := os.Stat(old); err == nil {
		t.Fatal("the old folder is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "agent.json")); err != nil {
		t.Fatal("something else in the settings folder was deleted")
	}
}
