package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileModelBase(t *testing.T) {
	home := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.yaml", "# settings\nagent:\n  base_url: http://wrong.example/v1\nmodel:\n  default: big-q6\n  provider: lmstudio\n  context_length: 4096\nstt:\n  provider: local\n")
	if got := fileModelBase(home, "big-q6"); got != "http://127.0.0.1:1234/v1" {
		t.Fatalf("a built-in provider without an address has its usual one: %q", got)
	}
	write(".env", "LM_API_KEY=secret\nexport LM_BASE_URL=\"http://10.0.0.9:8080/v1\"\n")
	if got := fileModelBase(home, "big-q6"); got != "http://10.0.0.9:8080/v1" {
		t.Fatalf("the address of a built-in provider is in the environment file: %q", got)
	}
	if got := fileModelBase(home, "another"); got != "" {
		t.Fatalf("the file names another model: %q", got)
	}
	write("config.yaml", "model:\n  default: 'big-q6'\n  provider: lmstudio\n  base_url: http://192.168.1.20:8080/v1 # mine\n")
	if got := fileModelBase(home, "big-q6"); got != "http://192.168.1.20:8080/v1" {
		t.Fatalf("the address in the settings file comes first: %q", got)
	}
	write("config.yaml", "model:\n  default: gpt-big\n  provider: openrouter\n")
	if got := fileModelBase(home, "gpt-big"); got != "" {
		t.Fatalf("a cloud provider has no address here: %q", got)
	}
	if fileModelBase(filepath.Join(home, "none"), "x") != "" || fileModelBase("", "x") != "" {
		t.Fatal("no files, no address")
	}
}

func TestWithModelBase(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: big-q6\n  provider: lmstudio\n  base_url: http://192.168.1.20:8080/v1\n"), 0o600)

	// The API names the model alone: the address comes from the file, and the model counts as local.
	got := withModelBase([]byte(`{"model":"big-q6","stt":{"provider":"local"}}`), home)
	base, model, local := modelEndpoint(got)
	if base != "http://192.168.1.20:8080/v1" || model != "big-q6" || !local {
		t.Fatalf("got %q %q %v from %s", base, model, local, got)
	}
	// An endpoint of the user's own that serves the model is taken as it is.
	own := []byte(`{"model":"big-q6","custom_providers":[{"base_url":"http://127.0.0.1:47831/v1","model":"big-q6"}]}`)
	if string(withModelBase(own, home)) != string(own) {
		t.Fatal("settings that name the address already are left alone")
	}
	// Another model than the file names: nothing is added, and it stays a cloud model.
	other := []byte(`{"model":"gpt-big"}`)
	if _, _, local := modelEndpoint(withModelBase(other, home)); local {
		t.Fatal("a model the file does not name must not become local")
	}
}
