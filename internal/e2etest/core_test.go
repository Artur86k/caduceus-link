package e2etest

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"caduceus/internal/core"
)

// ---- a stand-in for the Hermes gateway: one WebSocket with JSON-RPC, plus a few HTTP endpoints ----

func srvWrite(w io.Writer, fin bool, op byte, payload []byte) error {
	var h []byte
	b0 := op
	if fin {
		b0 |= 0x80
	}
	h = append(h, b0)
	switch n := len(payload); {
	case n <= 125:
		h = append(h, byte(n))
	case n <= 0xFFFF:
		h = append(h, 126, byte(n>>8), byte(n))
	default:
		h = append(h, 127)
		h = binary.BigEndian.AppendUint64(h, uint64(n))
	}
	_, err := w.Write(append(h, payload...))
	return err
}

// srvRead reads one message from a client: a long one comes in pieces, with pings and pongs
// allowed in between, which are given back as they come.
func srvRead(r *bufio.Reader) (op byte, payload []byte, err error) {
	var whole []byte
	var first byte
	started := false
	for {
		fin, op, piece, err := srvReadFrame(r)
		if err != nil {
			return 0, nil, err
		}
		switch {
		case op >= 8:
			if !fin {
				return 0, nil, errors.New("a control frame in pieces")
			}
			return op, piece, nil
		case op == 0 && !started:
			return 0, nil, errors.New("a continuation of nothing")
		case op != 0 && started:
			return 0, nil, errors.New("a new message inside an unfinished one")
		case op != 0:
			first, started = op, true
		}
		whole = append(whole, piece...)
		if fin {
			return first, whole, nil
		}
	}
}

// srvReadFrame reads one frame from a client and insists that it is masked, as the standard requires.
func srvReadFrame(r *bufio.Reader) (fin bool, op byte, payload []byte, err error) {
	var h [8]byte
	if _, err = io.ReadFull(r, h[:2]); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	op = h[0] & 0x0F
	if h[1]&0x80 == 0 {
		return false, 0, nil, errors.New("client frame is not masked")
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		if _, err = io.ReadFull(r, h[:2]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(h[:2]))
	case 127:
		if _, err = io.ReadFull(r, h[:8]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(h[:8])
	}
	var mask [4]byte
	if _, err = io.ReadFull(r, mask[:]); err != nil {
		return
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return
	}
	for i := range payload {
		payload[i] ^= mask[i&3]
	}
	return
}

type fakeHermes struct {
	srv *httptest.Server

	mu      sync.Mutex
	sockets int
	lastErr error

	localVoice bool // the PC has a voice of its own, for English
	spoken     int  // how often Hermes's voice was asked for speech
}

func (f *fakeHermes) hermesSpoke() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spoken
}

func (f *fakeHermes) note(err error) {
	f.mu.Lock()
	f.lastErr = err
	f.mu.Unlock()
}

func (f *fakeHermes) socket(rw http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), "hermes-gateway-v1") || r.Header.Get("Origin") != "" {
		http.Error(rw, "bad request", http.StatusBadRequest)
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, brw, err := rw.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: hermes-gateway-v1\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
	f.mu.Lock()
	f.sockets++
	f.mu.Unlock()

	send := func(v any) {
		b, _ := json.Marshal(v)
		srvWrite(conn, true, 1, b)
	}
	send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": "gateway.ready"}})
	for {
		op, payload, err := srvRead(brw.Reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				f.note(err)
			}
			return
		}
		switch op {
		case 8:
			return
		case 9:
			srvWrite(conn, true, 10, payload)
			continue
		case 10:
			continue
		}
		var req struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			f.note(err)
			return
		}
		ok := func(result any) { send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) }
		switch req.Method {
		case "echo":
			ok(req.Params)
		case "fail":
			send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": 4001, "message": "invalid_params"}})
		case "emit":
			send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": "message.delta", "payload": req.Params}})
			ok(map[string]any{})
		case "big":
			// One answer in three pieces with a ping in the middle, the way a real server may send it.
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"blob": strings.Repeat("x", 300000)}})
			srvWrite(conn, false, 1, b[:1000])
			srvWrite(conn, true, 9, []byte("hi"))
			srvWrite(conn, false, 0, b[1000:200000])
			srvWrite(conn, true, 0, b[200000:])
		case "image.attach_bytes":
			var p struct {
				Content  string `json:"content_base64"`
				Filename string `json:"filename"`
			}
			json.Unmarshal(req.Params, &p)
			raw, _ := base64.StdEncoding.DecodeString(p.Content)
			ok(map[string]any{"path": "C:\\fake\\" + p.Filename, "mime": "image/png", "bytes": len(raw)})
		case "file.attach":
			var p struct {
				Name    string `json:"name"`
				DataURL string `json:"data_url"`
				Profile string `json:"profile"`
			}
			json.Unmarshal(req.Params, &p)
			head, data, _ := strings.Cut(p.DataURL, ";base64,")
			raw, _ := base64.StdEncoding.DecodeString(data)
			ok(map[string]any{"attached": true, "name": p.Name, "path": "C:\\fake\\attachments\\" + p.Name,
				"ref_text": "@file:attachments/" + p.Name, "bytes": len(raw), "kind": strings.TrimPrefix(head, "data:"), "profile": p.Profile,
				"sum": fmt.Sprintf("%x", sha256.Sum256(raw))})
		case "hang":
			// never answered
		default:
			send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": 4004, "message": "unknown_method"}})
		}
	}
}

func newFakeHermes(t *testing.T) *fakeHermes {
	f := &fakeHermes{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ws", f.socket)
	// The voice made on the PC, as the agent answers for it. It reads English and nothing else.
	mux.HandleFunc("/caduceus/voice", func(rw http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		on := f.localVoice
		f.mu.Unlock()
		if !on {
			http.NotFound(rw, r) // an agent from before the local voice
			return
		}
		json.NewEncoder(rw).Encode(map[string]any{"on": true, "languages": []string{"en"}})
	})
	mux.HandleFunc("/caduceus/speak", func(rw http.ResponseWriter, r *http.Request) {
		var p struct {
			Text     string            `json:"text"`
			Profiles map[string]string `json:"profiles"`
		}
		json.NewDecoder(r.Body).Decode(&p)
		for _, ch := range p.Text {
			if ch > 0x7f {
				json.NewEncoder(rw).Encode(map[string]any{"none": "language", "on": true, "languages": []string{"en"}})
				return
			}
		}
		audio := bytes.Repeat([]byte("LOCAL:"+p.Profiles["en"]+p.Text), 40)
		json.NewEncoder(rw).Encode(map[string]any{"mime_type": "audio/mpeg", "voice": "en_US-test",
			"data_url": "data:audio/mpeg;base64," + base64.StdEncoding.EncodeToString(audio)})
	})
	mux.HandleFunc("/api/audio/speak", func(rw http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.spoken++
		f.mu.Unlock()
		var p struct {
			Text string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&p)
		audio := []byte("AUDIO:" + p.Text)
		if len(p.Text) > 20 {
			audio = bytes.Repeat(audio, 10) // a sentence gives more than a moment of sound
		}
		json.NewEncoder(rw).Encode(map[string]any{"ok": true, "mime_type": "audio/mpeg",
			"data_url": "data:audio/mpeg;base64," + base64.StdEncoding.EncodeToString(audio)})
	})
	mux.HandleFunc("/api/audio/transcribe", func(rw http.ResponseWriter, r *http.Request) {
		var p struct {
			DataURL string `json:"data_url"`
		}
		json.NewDecoder(r.Body).Decode(&p)
		head, enc, _ := strings.Cut(p.DataURL, ",")
		raw, err := base64.StdEncoding.DecodeString(enc)
		if err != nil || !strings.HasPrefix(head, "data:audio/mp4;base64") {
			rw.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(rw).Encode(map[string]any{"detail": "Invalid audio payload"})
			return
		}
		json.NewEncoder(rw).Encode(map[string]any{"ok": true, "transcript": " heard " + string(raw) + " "})
	})
	mux.HandleFunc("/api/fs/download", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("path") != "C:\\work\\pic.png" {
			rw.WriteHeader(http.StatusNotFound)
			json.NewEncoder(rw).Encode(map[string]any{"detail": "File not found"})
			return
		}
		rw.Header().Set("Content-Type", "image/png")
		rw.Write(bytes.Repeat([]byte("PNGDATA"), 100000))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// ---- the app's side: collects what the core reports ----

type sink struct {
	mu     sync.Mutex
	events []map[string]any
}

func (s *sink) Event(j string) {
	var m map[string]any
	if json.Unmarshal([]byte(j), &m) != nil {
		m = map[string]any{"t": "garbage", "raw": j}
	}
	s.mu.Lock()
	s.events = append(s.events, m)
	s.mu.Unlock()
}

func (s *sink) states() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.events {
		if e["t"] == "state" {
			out = append(out, e["state"].(string))
		}
	}
	return out
}

func (s *sink) find(pred func(map[string]any) bool) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.events {
		if pred(e) {
			return e
		}
	}
	return nil
}

func waitState(t *testing.T, c *core.Core, want string) {
	t.Helper()
	eventually(t, "state "+want, func() error {
		if st, detail := c.State(); st != want {
			return fmt.Errorf("state is %q (%s)", st, detail)
		}
		return nil
	})
}

func startCore(t *testing.T, target string) (*core.Core, *sink, *world) {
	t.Helper()
	w := setupWith(t, map[string]string{"hermes": target})
	_, s, dir := w.pairIn("phone-app")
	s.Close()
	sk := &sink{}
	c := core.New(dir, sk)
	if !c.Paired() {
		t.Fatal("core should see the pairing")
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, sk, w
}

func TestCoreRequestsAndEvents(t *testing.T) {
	f := newFakeHermes(t)
	c, sk, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
	waitState(t, c, core.StateOnline)

	info := c.Info()
	if !info.Paired || info.PC != "test-pc" || info.DeviceID == "" {
		t.Fatalf("info = %+v", info)
	}

	// Request and answer.
	out, err := c.Call("echo", json.RawMessage(`{"a":1,"text":"`+marker+`"}`), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	json.Unmarshal(out, &got)
	if got["text"] != marker || got["a"] != float64(1) {
		t.Fatalf("echo returned %s", out)
	}

	// A refusal keeps its code.
	_, err = c.Call("fail", nil, 5*time.Second)
	var re *core.RPCError
	if !errors.As(err, &re) || re.Code != 4001 || re.Message != "invalid_params" {
		t.Fatalf("fail returned %v", err)
	}

	// An event reaches the app.
	if _, err := c.Call("emit", json.RawMessage(`{"text":"streamed"}`), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	eventually(t, "event", func() error {
		e := sk.find(func(e map[string]any) bool {
			ev, _ := e["e"].(map[string]any)
			return e["t"] == "event" && ev != nil && ev["type"] == "message.delta"
		})
		if e == nil {
			return errors.New("no event yet")
		}
		if e["e"].(map[string]any)["payload"].(map[string]any)["text"] != "streamed" {
			return fmt.Errorf("wrong event %v", e)
		}
		return nil
	})

	// An answer that arrives in pieces with a ping in between.
	out, err = c.Call("big", nil, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var big struct {
		Blob string `json:"blob"`
	}
	if json.Unmarshal(out, &big) != nil || len(big.Blob) != 300000 {
		t.Fatalf("big answer has %d bytes", len(out))
	}

	// Requests from several places at once get their own answers.
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := c.Call("echo", json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)), 5*time.Second)
			if err != nil {
				errs <- err
			} else if string(out) != fmt.Sprintf(`{"n":%d}`, i) {
				errs <- fmt.Errorf("call %d got %s", i, out)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// A request Hermes never answers ends with a timeout, not a hang.
	if _, err := c.Call("hang", nil, 300*time.Millisecond); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("hang returned %v", err)
	}

	if _, err := c.Call("echo", json.RawMessage(`{broken`), time.Second); err == nil {
		t.Fatal("broken params should be refused before sending")
	}
	f.mu.Lock()
	lastErr := f.lastErr
	f.mu.Unlock()
	if lastErr != nil {
		t.Fatalf("the server saw a protocol problem: %v", lastErr)
	}
}

func TestCoreFilesAndVoice(t *testing.T) {
	f := newFakeHermes(t)
	c, _, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
	waitState(t, c, core.StateOnline)
	dir := t.TempDir()

	// Picture from the phone.
	pic := filepath.Join(dir, "photo.png")
	os.WriteFile(pic, bytes.Repeat([]byte{7}, 500000), 0o600)
	// A file that is no picture, large enough to need many frames on the way.
	doc := filepath.Join(dir, "report.pdf")
	body := bytes.Repeat([]byte("0123456789abcdef"), 200000) // 3.2 MB
	body = append(body, "the end"...)                        // not a whole number of pieces of any kind
	if err := os.WriteFile(doc, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sentDoc, err := c.AttachDocument("s1", doc, "", "application/pdf", "clean")
	if err != nil {
		t.Fatal(err)
	}
	var gotDoc struct {
		Ref     string `json:"ref_text"`
		Bytes   int    `json:"bytes"`
		Kind    string `json:"kind"`
		Profile string `json:"profile"`
		Sum     string `json:"sum"`
	}
	json.Unmarshal(sentDoc, &gotDoc)
	if gotDoc.Sum != fmt.Sprintf("%x", sha256.Sum256(body)) {
		t.Fatal("the file did not arrive as it was sent")
	}
	if gotDoc.Ref != "@file:attachments/report.pdf" || gotDoc.Bytes != len(body) || gotDoc.Kind != "application/pdf" || gotDoc.Profile != "clean" {
		t.Fatalf("file as Hermes got it: %+v", gotDoc)
	}

	out, err := c.AttachFile("s1", pic, "")
	if err != nil {
		t.Fatal(err)
	}
	var att struct {
		Path  string `json:"path"`
		Bytes int    `json:"bytes"`
	}
	json.Unmarshal(out, &att)
	if att.Path != "C:\\fake\\photo.png" || att.Bytes != 500000 {
		t.Fatalf("attach returned %s", out)
	}

	// File from the PC.
	dest := filepath.Join(dir, "got.png")
	ctype, err := c.GetToFile("/api/fs/download?path=C%3A%5Cwork%5Cpic.png", dest)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dest)
	if ctype != "image/png" || len(b) != 700000 {
		t.Fatalf("download: %s, %d bytes", ctype, len(b))
	}
	if _, err := os.Stat(dest + ".part"); err == nil {
		t.Fatal("temporary file left behind")
	}

	// A refusal comes back in Hermes's own words and leaves no file.
	missing := filepath.Join(dir, "missing.png")
	if _, err := c.GetToFile("/api/fs/download?path=nope", missing); err == nil || err.Error() != "File not found" {
		t.Fatalf("missing file returned %v", err)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("a refused download created a file")
	}

	// Speech from the PC. Hermes's voice may be a service on the internet: it is not asked
	// until the user allowed it.
	if _, err := c.Speak("hello there", filepath.Join(dir, "reply")); err != core.ErrNoVoice {
		t.Fatalf("speech without leave: got %v, want %v", err, core.ErrNoVoice)
	}
	c.SetOnlineVoice(true)
	file, err := c.Speak("hello there", filepath.Join(dir, "reply"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(file)
	if !strings.HasSuffix(file, "reply.mp3") || string(b) != "AUDIO:hello there" {
		t.Fatalf("speak wrote %q to %s", b, file)
	}

	// Speech to the PC.
	rec := filepath.Join(dir, "rec.m4a")
	os.WriteFile(rec, []byte("voice-bytes"), 0o600)
	text, err := c.Transcribe(rec, "audio/mp4")
	if err != nil || text != "heard voice-bytes" {
		t.Fatalf("transcribe returned %q, %v", text, err)
	}
	if _, err := c.Transcribe(rec, "audio/bogus"); err == nil || err.Error() != "Invalid audio payload" {
		t.Fatalf("bad recording returned %v", err)
	}
}

func TestCoreReconnects(t *testing.T) {
	f := newFakeHermes(t)
	c, sk, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
	waitState(t, c, core.StateOnline)

	// A request in flight when the connection drops fails at once instead of waiting for its timeout.
	failed := make(chan error, 1)
	go func() {
		_, err := c.Call("hang", nil, 30*time.Second)
		failed <- err
	}()
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	c.Reconnect()
	select {
	case err := <-failed:
		if err == nil || time.Since(began) > 5*time.Second {
			t.Fatalf("pending call ended with %v after %s", err, time.Since(began))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pending call was not released")
	}

	// The link comes back by itself and works again.
	eventually(t, "second connection", func() error {
		f.mu.Lock()
		n := f.sockets
		f.mu.Unlock()
		if st, _ := c.State(); st != core.StateOnline || n < 2 {
			return fmt.Errorf("state %s, sockets %d", st, n)
		}
		return nil
	})
	if _, err := c.Call("echo", json.RawMessage(`{"again":true}`), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(sk.states(), ",")
	if !strings.HasPrefix(got, "connecting,online,offline,connecting,online") {
		t.Fatalf("states were %s", got)
	}

	// Stop is prompt and final.
	done := make(chan struct{})
	go func() { c.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return")
	}
	if st, _ := c.State(); st != core.StateStopped {
		t.Fatalf("state after stop is %s", st)
	}
	if _, err := c.Call("echo", nil, time.Second); err == nil {
		t.Fatal("a stopped core should refuse requests")
	}
}

func TestCoreWhenHermesIsDown(t *testing.T) {
	// A port nobody listens on.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := ln.Addr().String()
	ln.Close()

	c, _, _ := startCore(t, dead)
	eventually(t, "offline with a reason", func() error {
		st, detail := c.State()
		if st != core.StateOffline || detail == "" {
			return fmt.Errorf("state %q detail %q", st, detail)
		}
		return nil
	})
	if _, err := c.Call("echo", nil, time.Second); err == nil {
		t.Fatal("requests should fail while offline")
	}
	if _, err := c.PostJSON("/api/audio/speak", []byte(`{"text":"x"}`)); err == nil {
		t.Fatal("HTTP should fail while offline")
	}
	done := make(chan struct{})
	go func() { c.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return while offline")
	}
}

func TestCoreForget(t *testing.T) {
	f := newFakeHermes(t)
	c, _, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
	waitState(t, c, core.StateOnline)
	if err := c.Forget(); err != nil {
		t.Fatal(err)
	}
	if c.Paired() || c.Info().Paired {
		t.Fatal("still paired after Forget")
	}
	if err := c.Start(); err == nil {
		t.Fatal("Start should fail on a device that is not paired")
	}
}
