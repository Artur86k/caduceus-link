package e2etest

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"caduceus/internal/agent"
	"caduceus/internal/bridge"
)

type bridgeAnswer struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
	Code   int             `json:"code"`
}

func ask(b *bridge.Bridge, req map[string]any) bridgeAnswer {
	in, _ := json.Marshal(req)
	var a bridgeAnswer
	if err := json.Unmarshal(b.Handle(in), &a); err != nil {
		a.Error = "answer is not JSON: " + err.Error()
	}
	return a
}

// The app's whole life through the narrow doorway it really uses: set up, pair with a scanned
// code, connect, talk, and unpair.
func TestBridgeAppLifecycle(t *testing.T) {
	f := newFakeHermes(t)
	w := setupWith(t, map[string]string{"hermes": strings.TrimPrefix(f.srv.URL, "http://")})
	b := bridge.New()
	dir := t.TempDir()

	if a := ask(b, map[string]any{"op": "state"}); a.OK || a.Error != "not set up yet" {
		t.Fatalf("before init: %+v", a)
	}
	a := ask(b, map[string]any{"op": "init", "dir": dir})
	if !a.OK || !strings.Contains(string(a.Result), `"paired":false`) {
		t.Fatalf("init: %+v %s", a, a.Result)
	}
	if a := ask(b, map[string]any{"op": "start"}); a.OK {
		t.Fatal("start should fail before pairing")
	}

	// The code as the phone's camera would read it.
	link, _, err := agent.StartPairing(w.store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	link.Addr = w.tap.ln.Addr().String()
	code := link.String()

	a = ask(b, map[string]any{"op": "describe_code", "code": code})
	if !a.OK || !strings.Contains(string(a.Result), `"pc":"test-pc"`) {
		t.Fatalf("describe_code: %+v %s", a, a.Result)
	}
	if a := ask(b, map[string]any{"op": "describe_code", "code": "https://example.com/not-a-code"}); a.OK {
		t.Fatal("a foreign QR code should be refused")
	}

	eventually(t, "pair through the bridge", func() error {
		if a := ask(b, map[string]any{"op": "pair", "code": code, "name": "Pixel"}); !a.OK {
			return errors.New(a.Error)
		}
		return nil
	})
	a = ask(b, map[string]any{"op": "info"})
	if !strings.Contains(string(a.Result), `"paired":true`) || !strings.Contains(string(a.Result), `"name":"Pixel"`) {
		t.Fatalf("info after pairing: %s", a.Result)
	}

	if a := ask(b, map[string]any{"op": "start"}); !a.OK {
		t.Fatalf("start: %+v", a)
	}
	// The app learns about the connection from the event queue.
	deadline := time.Now().Add(10 * time.Second)
	for online := false; !online; {
		if time.Now().After(deadline) {
			t.Fatal("never came online")
		}
		if ev, ok := b.NextEvent(200 * time.Millisecond); ok {
			var e map[string]any
			json.Unmarshal([]byte(ev), &e)
			online = e["t"] == "state" && e["state"] == "online"
		}
	}

	a = ask(b, map[string]any{"op": "call", "method": "echo", "params": map[string]any{"text": "café \U0001F600"}})
	if !a.OK || !strings.Contains(string(a.Result), "café \U0001F600") {
		t.Fatalf("echo: %+v %s", a, a.Result)
	}
	if a := ask(b, map[string]any{"op": "call", "method": "fail"}); a.OK || a.Code != 4001 {
		t.Fatalf("fail: %+v", a)
	}
	if a := ask(b, map[string]any{"op": "call", "method": "hang", "timeout": 1}); a.OK || !strings.Contains(a.Error, "in time") {
		t.Fatalf("hang: %+v", a)
	}

	// An event caused by a request arrives through the queue.
	ask(b, map[string]any{"op": "call", "method": "emit", "params": map[string]any{"text": "delta"}})
	found := false
	for i := 0; i < 50 && !found; i++ {
		ev, ok := b.NextEvent(200 * time.Millisecond)
		found = ok && strings.Contains(ev, `"message.delta"`) && strings.Contains(ev, `"delta"`)
	}
	if !found {
		t.Fatal("event did not reach the queue")
	}

	a = ask(b, map[string]any{"op": "speak", "text": "hi", "dest": filepath.Join(dir, "out")})
	if a.OK {
		t.Fatalf("speech without leave was made: %s", a.Result)
	}
	a = ask(b, map[string]any{"op": "speak_mode", "on": false, "online": true})
	if !a.OK {
		t.Fatalf("speak_mode: %+v", a)
	}
	a = ask(b, map[string]any{"op": "speak", "text": "hi", "dest": filepath.Join(dir, "out")})
	if !a.OK || !strings.Contains(string(a.Result), "out.mp3") {
		t.Fatalf("speak: %+v %s", a, a.Result)
	}
	a = ask(b, map[string]any{"op": "get_file", "path": "/api/fs/download?path=nope", "dest": filepath.Join(dir, "x")})
	if a.OK || a.Code != 404 || a.Error != "File not found" {
		t.Fatalf("missing download: %+v", a)
	}
	a = ask(b, map[string]any{"op": "post", "path": "/api/audio/speak", "body": map[string]any{"text": "raw"}})
	if !a.OK || !strings.Contains(string(a.Result), `"mime_type":"audio/mpeg"`) {
		t.Fatalf("post: %+v %s", a, a.Result)
	}

	if a := ask(b, map[string]any{"op": "nonsense"}); a.OK {
		t.Fatal("unknown requests should be refused")
	}
	var bad bridgeAnswer
	json.Unmarshal(b.Handle([]byte("{not json")), &bad)
	if bad.OK || bad.Error == "" {
		t.Fatal("garbage should be refused with a reason")
	}

	if a := ask(b, map[string]any{"op": "forget"}); !a.OK {
		t.Fatalf("forget: %+v", a)
	}
	a = ask(b, map[string]any{"op": "info"})
	if !strings.Contains(string(a.Result), `"paired":false`) {
		t.Fatalf("info after forget: %s", a.Result)
	}
	if _, ok := b.NextEvent(10 * time.Millisecond); ok {
		// Draining is fine; the point is that waiting on an idle queue returns.
		for i := 0; i < 1000; i++ {
			if _, ok := b.NextEvent(time.Millisecond); !ok {
				break
			}
		}
	}
	began := time.Now()
	if _, ok := b.NextEvent(100 * time.Millisecond); ok || time.Since(began) > 2*time.Second {
		t.Fatalf("idle wait returned ok=%v after %s", ok, time.Since(began))
	}
}
