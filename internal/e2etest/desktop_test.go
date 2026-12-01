package e2etest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"caduceus/internal/client"
	"caduceus/internal/desktop"
)

type window struct {
	t    *testing.T
	base string
	hc   *http.Client
}

func (w *window) do(method, path string, body any, tweak func(*http.Request)) (int, map[string]any) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, w.base+path, rd)
	if err != nil {
		w.t.Fatal(err)
	}
	if method != http.MethodGet {
		req.Header.Set("X-Caduceus", "1")
		req.Header.Set("Content-Type", "application/json")
	}
	if tweak != nil {
		tweak(req)
	}
	resp, err := w.hc.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (w *window) state() map[string]any {
	code, s := w.do(http.MethodGet, "/api/state", nil, nil)
	if code != 200 {
		w.t.Fatalf("state returned %d", code)
	}
	return s
}

func (w *window) post(path string, body any) map[string]any {
	code, out := w.do(http.MethodPost, path, body, nil)
	if code != 200 {
		w.t.Fatalf("%s returned %d: %v", path, code, out)
	}
	return out
}

func sub(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	if v == nil {
		v = map[string]any{}
	}
	return v
}

// The control window from first start to the last switch: who may reach it, setup with an invite
// code, pairing by code, the phone list, pause, preferences and disconnecting.
func TestDesktopWindow(t *testing.T) {
	// No Hermes in this test: the window must say so instead of waiting.
	empty := t.TempDir()
	for _, name := range []string{"PATH", "LOCALAPPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(name, empty)
	}
	w := setup(t)
	dir := t.TempDir()
	app, err := desktop.New(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	shown := make(chan string, 4)
	app.OnShow = func(url string) { shown <- url }
	url, err := app.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Stop)
	base := url[:strings.Index(url, "/open")]

	// ---- who may reach the window ----
	stranger := &window{t: t, base: base, hc: &http.Client{}}
	if code, _ := stranger.do(http.MethodGet, "/api/state", nil, nil); code != http.StatusForbidden {
		t.Fatalf("a request without the secret got %d", code)
	}
	if code, _ := stranger.do(http.MethodGet, "/", nil, nil); code != http.StatusForbidden {
		t.Fatalf("the page without the secret got %d", code)
	}
	if code, _ := stranger.do(http.MethodGet, "/open?k=0000", nil, nil); code != http.StatusForbidden {
		t.Fatalf("a wrong secret got %d", code)
	}

	jar, _ := cookiejar.New(nil)
	win := &window{t: t, base: base, hc: &http.Client{Jar: jar}}
	resp, err := win.hc.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Contains(html, []byte("<title>Caduceus Link Desktop</title>")) {
		t.Fatalf("opening the window returned %d", resp.StatusCode)
	}
	if strings.Contains(resp.Request.URL.String(), "k=") {
		t.Fatal("the secret stayed in the address bar")
	}
	if s := win.state(); s["setup"] != false {
		t.Fatalf("fresh state: %v", s)
	}
	// Another web page in the same browser has the cookie attached by the browser, but it cannot
	// add the header, and the browser names it as the origin.
	if code, _ := win.do(http.MethodPost, "/api/pair/start", map[string]any{}, func(r *http.Request) { r.Header.Del("X-Caduceus") }); code != http.StatusForbidden {
		t.Fatalf("a POST without the header got %d", code)
	}
	if code, _ := win.do(http.MethodPost, "/api/pair/start", map[string]any{}, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); code != http.StatusForbidden {
		t.Fatalf("a POST from another site got %d", code)
	}
	// A page that points its own domain name at 127.0.0.1.
	if code, _ := win.do(http.MethodGet, "/api/state", nil, func(r *http.Request) { r.Host = "evil.example" }); code != http.StatusForbidden {
		t.Fatalf("a request under another host name got %d", code)
	}

	// ---- setup with an invite code ----
	if code, _ := win.do(http.MethodPost, "/api/setup", map[string]any{"invite": "cad-relay:nonsense"}, nil); code != http.StatusBadRequest {
		t.Fatalf("a bad invite got %d", code)
	}
	win.post("/api/setup", map[string]any{"invite": w.relay.Invite(w.relayLn.Addr().String()).String(), "name": "Desk"})
	eventually(t, "relay connected", func() error {
		s := win.state()
		if s["setup"] != true || s["name"] != "Desk" || sub(s, "relay")["connected"] != true {
			return fmt.Errorf("state: %v", s["relay"])
		}
		return nil
	})
	eventually(t, "Hermes reported as missing", func() error {
		h := sub(win.state(), "hermes")
		if h["known"] != true || h["ok"] != false || h["error"] == "" {
			return fmt.Errorf("hermes: %v", h)
		}
		return nil
	})

	// ---- pairing ----
	p := win.post("/api/pair/start", map[string]any{})
	code, _ := p["code"].(string)
	svg, _ := p["svg"].(string)
	if !strings.HasPrefix(code, "cad-pair:") || !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, `fill="#fff"`) {
		t.Fatalf("pairing answer: code %q, svg %d bytes", code[:min(len(code), 12)], len(svg))
	}
	if sub(win.state(), "pairing")["open"] != true {
		t.Fatal("the window does not show the pairing as open")
	}
	phoneDir := t.TempDir()
	var cfg client.Config
	var sess *client.Session
	eventually(t, "phone pairs with the code from the window", func() error {
		var err error
		cfg, sess, err = client.Pair(context.Background(), phoneDir, code, "Pixel")
		return err
	})
	defer sess.Close()
	var phoneID string
	eventually(t, "phone listed as connected", func() error {
		s := win.state()
		phones, _ := s["phones"].([]any)
		if len(phones) != 1 {
			return fmt.Errorf("%d phones", len(phones))
		}
		ph := phones[0].(map[string]any)
		if ph["name"] != "Pixel" || ph["online"] != true || sub(s, "pairing")["open"] != false {
			return fmt.Errorf("phone %v pairing %v", ph, s["pairing"])
		}
		phoneID = ph["id"].(string)
		return nil
	})

	win.post("/api/phones/rename", map[string]any{"id": phoneID, "name": "My phone"})
	if ph := win.state()["phones"].([]any)[0].(map[string]any); ph["name"] != "My phone" {
		t.Fatalf("after rename: %v", ph)
	}

	// ---- pause cuts phones off, resume lets them back ----
	win.post("/api/prefs", map[string]any{"paused": true})
	eventually(t, "paused", func() error {
		s := win.state()
		if s["paused"] != true || sub(s, "relay")["connected"] != false || !sess.Closed() {
			return errors.New("still connected")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if s, err := client.Connect(ctx, cfg, ""); err == nil {
		s.Close()
		t.Fatal("a phone connected while paused")
	}
	cancel()
	win.post("/api/prefs", map[string]any{"paused": false})
	eventually(t, "phone back after resume", func() error {
		s, err := client.Connect(context.Background(), cfg, "")
		if err != nil {
			return err
		}
		s.Close()
		return nil
	})

	// ---- preferences are kept ----
	win.post("/api/prefs", map[string]any{"pair_minutes": 3, "name": "Workstation"})
	s := win.state()
	if sub(s, "prefs")["pair_minutes"] != float64(3) || s["name"] != "Workstation" {
		t.Fatalf("prefs: %v name %v", s["prefs"], s["name"])
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "desktop.json")); !bytes.Contains(b, []byte(`"pair_minutes": 3`)) {
		t.Fatalf("preferences file: %s", b)
	}

	// ---- a second start shows the running window instead of starting twice ----
	if !desktop.AlreadyRunning(dir) {
		t.Fatal("the running instance was not found")
	}
	select {
	case u := <-shown:
		if !strings.HasPrefix(u, base+"/open?k=") {
			t.Fatalf("show was called with %s", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the running instance did not show its window")
	}
	if desktop.AlreadyRunning(t.TempDir()) {
		t.Fatal("found a running instance in an empty folder")
	}

	// ---- removing a phone ----
	win.post("/api/phones/remove", map[string]any{"id": phoneID})
	eventually(t, "removed phone refused", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if s, err := client.Connect(ctx, cfg, ""); err == nil {
			s.Close()
			return errors.New("still accepted")
		}
		return nil
	})

	// ---- disconnecting from the relay ----
	if code, _ := win.do(http.MethodPost, "/api/reset", map[string]any{"confirm": "yes"}, nil); code != http.StatusBadRequest {
		t.Fatalf("an unconfirmed reset got %d", code)
	}
	win.post("/api/reset", map[string]any{"confirm": "forget everything"})
	if win.state()["setup"] != false {
		t.Fatal("still set up after reset")
	}
	if _, err := os.Stat(filepath.Join(dir, "agent.json")); err == nil {
		t.Fatal("the key file was not deleted")
	}
}
