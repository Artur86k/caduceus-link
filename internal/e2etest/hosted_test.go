package e2etest

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"caduceus/internal/client"
	"caduceus/internal/desktop"
)

func TestDesktopHostsRelay(t *testing.T) {
	dir := t.TempDir()
	empty := t.TempDir()
	for _, key := range []string{"PATH", "LOCALAPPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(key, empty)
	}
	launch := func() (*desktop.App, *window) {
		app, err := desktop.New(dir, "test")
		if err != nil {
			t.Fatal(err)
		}
		url, err := app.Start()
		if err != nil {
			t.Fatal(err)
		}
		jar, _ := cookiejar.New(nil)
		win := &window{t: t, base: strings.Split(url, "/open")[0], hc: &http.Client{Jar: jar}}
		resp, err := win.hc.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return app, win
	}
	app, w := launch()
	defer func() { app.Stop() }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	addr := ln.Addr().String()
	req := map[string]any{"host": "127.0.0.1", "port": port}
	for _, body := range []any{req, map[string]any{"host": "bad/path", "port": port}} {
		if status, _ := w.do("POST", "/api/host-relay", body, nil); status != 400 || w.state()["setup"] == true {
			t.Fatal("failed setup must leave no registration")
		}
	}
	ln.Close()
	w.post("/api/host-relay", req)
	connected := func() error {
		r := sub(w.state(), "relay")
		if r["connected"] != true || r["hosted"] != true {
			return errors.New("waiting for local link")
		}
		return nil
	}
	eventually(t, "embedded relay", connected)
	code := w.post("/api/pair/start", map[string]any{})["code"].(string)
	phone := t.TempDir()
	var cfg client.Config
	var sess *client.Session
	eventually(t, "pair via embedded relay", func() error {
		var err error
		cfg, sess, err = client.Pair(context.Background(), phone, code, "phone")
		return err
	})
	if cfg.RelayAddr != addr {
		t.Fatal(cfg.RelayAddr)
	}
	req["update"] = true
	req["host"] = "localhost"
	changed := w.post("/api/host-relay", req)["address"].(string)
	if !strings.HasPrefix(changed, "localhost:") {
		t.Fatal(changed)
	}
	st, err := sess.Open("hermes")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetDeadline(time.Now().Add(5 * time.Second))
	get, _ := http.NewRequest("POST", "http://pc/caduceus/relay-address", strings.NewReader("{}"))
	if err := get.Write(st); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(st), get)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct{ Address string }
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || got.Address != changed {
		t.Fatalf("paired phone received %q, want %q (%v)", got.Address, changed, err)
	}
	if _, err := client.CheckAddress(context.Background(), phone, changed, true); err != nil {
		t.Fatal(err)
	}
	cfg.RelayAddr = changed
	sess.Close()
	if _, err := client.CheckAddress(context.Background(), phone, "127.0.0.1:0", true); err == nil {
		t.Fatal("invalid port")
	}
	old, _ := client.Load(phone)
	if old != cfg {
		t.Fatal("failed test modified pairing")
	}
	w.post("/api/prefs", map[string]bool{"paused": true})
	lines := w.post("/api/check", map[string]any{})["checks"].([]any)
	if len(lines) != 1 || lines[0].(map[string]any)["state"] != "warn" {
		t.Fatal("paused relay check", lines)
	}
	again, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("pause did not release listener", err)
	}
	again.Close()
	w.post("/api/prefs", map[string]bool{"paused": false})
	eventually(t, "resumed", connected)
	app.Stop()
	app, w = launch()
	eventually(t, "restarted", connected)
	if _, err := client.CheckAddress(context.Background(), phone, "", false); err != nil {
		t.Fatal(err)
	}
}
