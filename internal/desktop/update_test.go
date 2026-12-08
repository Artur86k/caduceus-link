package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		found, mine string
		want        bool
	}{
		{"0.1.10", "0.1.9", true},
		{"0.1.9", "0.1.10", false},
		{"0.1.9", "0.1.9", false},
		{"0.2", "0.1.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.9", "0.1.0-dev", true},
		{"0.1.0", "0.1.0-dev", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.found, c.mine); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.found, c.mine, got, c.want)
		}
	}
}

func TestReadRelease(t *testing.T) {
	version, page, err := readRelease([]byte(`{"tag_name":"v0.1.10","html_url":"https://github.com/Artur86k/caduceus-link/releases/tag/v0.1.10"}`))
	if err != nil || version != "0.1.10" || page != "https://github.com/Artur86k/caduceus-link/releases/tag/v0.1.10" {
		t.Fatalf("got %q %q %v", version, page, err)
	}
	// A page anywhere else is never handed to the browser.
	_, page, err = readRelease([]byte(`{"tag_name":"v0.2.0","html_url":"https://example.com/elsewhere"}`))
	if err != nil || page != releasesHome+"releases/latest" {
		t.Fatalf("a foreign page was kept: %q %v", page, err)
	}
	for _, bad := range []string{`{"tag_name":"latest"}`, `{}`, `not json`} {
		if _, _, err := readRelease([]byte(bad)); err == nil {
			t.Errorf("%s was taken for a release", bad)
		}
	}
}

func TestNewestRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("User-Agent") != "caduceus-link" {
			t.Errorf("User-Agent is %q", r.Header.Get("User-Agent"))
		}
		w.Write([]byte(`{"tag_name":"v0.3.1","html_url":"https://github.com/Artur86k/caduceus-link/releases/tag/v0.3.1"}`))
	}))
	defer srv.Close()
	version, _, err := newestRelease(context.Background(), srv.URL+"/latest")
	if err != nil || version != "0.3.1" {
		t.Fatalf("got %q %v", version, err)
	}
	if _, _, err := newestRelease(context.Background(), srv.URL+"/missing"); err == nil {
		t.Fatal("a refusal was taken for a release")
	}
}
