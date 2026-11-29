package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// Only files lying directly in Hermes's folders of uploads are deleted, whatever the phone asks.
func TestForgetDeletesUploadsOnly(t *testing.T) {
	home := t.TempDir()
	write := func(parts ...string) string {
		p := filepath.Join(append([]string{home}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sent := write("attachments", "letter.pdf")
	picture := write("images", "upload_1.jpg")
	inProfile := write("profiles", "clean", "attachments", "notes.txt")
	config := write("config.yaml")
	deeper := write("attachments", "kept", "inner.txt")
	skill := write("skills", "attachments.md")
	outside := filepath.Join(t.TempDir(), "attachments", "other.txt")
	os.MkdirAll(filepath.Dir(outside), 0o700)
	os.WriteFile(outside, []byte("x"), 0o600)

	folders := uploadFolders([]string{home})
	if len(folders) != 3 {
		t.Fatalf("folders of uploads: %v", folders)
	}
	asked := []string{sent, picture, inProfile, config, deeper, skill, outside,
		filepath.Join(home, "attachments"),                      // a folder
		filepath.Join(home, "attachments", "..", "config.yaml"), // a way out of the folder
		filepath.Join("attachments", "letter.pdf"),              // not a full path
		filepath.Join(home, "attachments", "never-there.txt"), ""}
	if n := forget(asked, folders); n != 3 {
		t.Fatalf("deleted %d files, want 3", n)
	}
	for _, p := range []string{sent, picture, inProfile} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	for _, p := range []string{config, deeper, skill, outside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was deleted", p)
		}
	}
}
