// Package e2etest runs relay, agent and client together on one machine.
package e2etest

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"caduceus/internal/agent"
	"caduceus/internal/client"
	"caduceus/internal/keys"
	"caduceus/internal/relay"
	"caduceus/internal/wire"
)

const marker = "PLAINTEXT-MARKER-7f3a9c"

// tap is a TCP proxy that records every byte passing between a phone and the relay.
// After rendezvous the relay forwards these same bytes untouched, so what the tap sees is what the relay sees.
type tap struct {
	ln  net.Listener
	mu  sync.Mutex
	buf bytes.Buffer
}

type recorder struct {
	t *tap
	w io.Writer
}

func (r recorder) Write(p []byte) (int, error) {
	r.t.mu.Lock()
	r.t.buf.Write(p)
	r.t.mu.Unlock()
	return r.w.Write(p)
}

func newTap(t *testing.T, target string) *tap {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tp := &tap{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				up, err := net.Dial("tcp", target)
				if err != nil {
					c.Close()
					return
				}
				go func() { io.Copy(recorder{tp, up}, c); up.Close() }()
				io.Copy(recorder{tp, c}, up)
				c.Close()
			}()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return tp
}

func (tp *tap) seen() []byte {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return append([]byte(nil), tp.buf.Bytes()...)
}

type world struct {
	t        *testing.T
	relay    *relay.Relay
	relayLn  net.Listener
	store    *agent.Store
	agentID  string
	backend  *httptest.Server
	tap      *tap
	quietLog *slog.Logger
}

func eventually(t *testing.T, what string, fn func() error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var err error
	for time.Now().Before(deadline) {
		if err = fn(); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: %v", what, err)
}

func setup(t *testing.T) *world { return setupWith(t, nil) }

// setupWith also offers the given extra services, name to host:port.
func setupWith(t *testing.T, extra map[string]string) *world {
	t.Helper()
	agent.ReloadEvery = 100 * time.Millisecond
	w := &world{t: t, quietLog: slog.New(slog.NewTextHandler(io.Discard, nil))}

	// The service on the "PC": echoes the request body and marks the response.
	w.backend = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rw.Header().Set("X-Backend", "pc")
		rw.Write(body)
	}))
	t.Cleanup(w.backend.Close)

	var err error
	if w.relay, err = relay.Open(t.TempDir(), w.quietLog); err != nil {
		t.Fatal(err)
	}
	if w.relayLn, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	go w.relay.Serve(w.relayLn)
	t.Cleanup(func() { w.relayLn.Close() })
	w.tap = newTap(t, w.relayLn.Addr().String())

	w.store = agent.NewStore(t.TempDir())
	invite, err := wire.ParseRelayInvite(w.relay.Invite(w.relayLn.Addr().String()).String())
	if err != nil {
		t.Fatal(err)
	}
	services := map[string]string{"web": strings.TrimPrefix(w.backend.URL, "http://")}
	for name, target := range extra {
		services[name] = target
	}
	cfg, err := agent.Init(w.store, invite, "test-pc", services)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := keys.Decode(cfg.Public)
	w.agentID = keys.ID(pub)

	a, err := agent.New(w.store, w.quietLog)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go a.Run(ctx)
	eventually(t, "agent online", func() error {
		if !w.relay.Online(w.agentID) {
			return fmt.Errorf("not online")
		}
		return nil
	})
	return w
}

// pair opens a pairing window and pairs a new client through the tap. It retries while the
// running agent has not yet noticed the window.
func (w *world) pair(name string) (client.Config, *client.Session) {
	w.t.Helper()
	cfg, s, _ := w.pairIn(name)
	return cfg, s
}

// pairIn is pair that also returns the folder holding the new device's settings.
func (w *world) pairIn(name string) (client.Config, *client.Session, string) {
	w.t.Helper()
	link, _, err := agent.StartPairing(w.store, time.Minute)
	if err != nil {
		w.t.Fatal(err)
	}
	link.Addr = w.tap.ln.Addr().String() // phones go through the tap
	var cfg client.Config
	var s *client.Session
	dir := w.t.TempDir()
	eventually(w.t, "pairing", func() error {
		var err error
		cfg, s, err = client.Pair(context.Background(), dir, link.String(), name)
		return err
	})
	w.t.Cleanup(func() { s.Close() })
	return cfg, s, dir
}

// post sends body to the PC service through the session and returns what came back.
func post(s *client.Session, body []byte) ([]byte, string, error) {
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(context.Context, string, string) (net.Conn, error) { return s.Open("web") },
	}}
	resp, err := hc.Post("http://pc/echo", "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	return out, resp.Header.Get("X-Backend"), err
}

func TestPairAndForward(t *testing.T) {
	w := setup(t)
	_, s := w.pair("phone-1")
	if !s.Paired {
		t.Fatal("first connection should report that it paired the device")
	}
	if len(s.Services) != 1 || s.Services[0] != "web" {
		t.Fatalf("services = %v", s.Services)
	}

	out, from, err := post(s, []byte("hello "+marker))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "hello "+marker || from != "pc" {
		t.Fatalf("got %q from %q", out, from)
	}

	// A body much larger than one encrypted frame, to exercise framing and flow control.
	big := make([]byte, 3<<20)
	rand.Read(big)
	out, _, err = post(s, big)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, big) {
		t.Fatalf("large body corrupted: got %d bytes", len(out))
	}

	// Several streams at once on one session.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			want := fmt.Sprintf("stream-%d", i)
			got, _, err := post(s, []byte(want))
			if err != nil || string(got) != want {
				errs <- fmt.Errorf("stream %d: %q %v", i, got, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	// The tap must really be in the path, or the two checks below would prove nothing.
	if n := len(w.tap.seen()); n < 2*len(big) {
		t.Fatalf("tap saw only %d bytes, expected at least %d", n, 2*len(big))
	}
	if bytes.Contains(w.tap.seen(), []byte(marker)) {
		t.Fatal("plaintext was visible between phone and relay")
	}
	if bytes.Contains(w.tap.seen(), []byte("X-Backend")) {
		t.Fatal("response headers were visible between phone and relay")
	}
}

func TestReconnectWithoutCode(t *testing.T) {
	w := setup(t)
	cfg, s := w.pair("phone-1")
	s.Close()
	s2, err := client.Connect(context.Background(), cfg, "")
	if err != nil {
		t.Fatal("a paired device must reconnect without a code:", err)
	}
	defer s2.Close()
	if s2.Paired {
		t.Fatal("reconnect must not report a new pairing")
	}
	if out, _, err := post(s2, []byte("again")); err != nil || string(out) != "again" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func strangerConfig(t *testing.T, paired client.Config) client.Config {
	kp, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	c := paired
	c.Private, c.Public = keys.Encode(kp.Private), keys.Encode(kp.Public)
	return c
}

func TestStrangerRefused(t *testing.T) {
	w := setup(t)
	cfg, _ := w.pair("phone-1")
	// Wait until the pairing window is known to be closed at the relay too.
	time.Sleep(500 * time.Millisecond)

	stranger := strangerConfig(t, cfg)
	if _, err := client.Connect(context.Background(), stranger, ""); err == nil {
		t.Fatal("an unpaired device was let in")
	}
	if _, err := client.Connect(context.Background(), stranger, "guessed-secret"); err == nil {
		t.Fatal("an unpaired device with a made-up secret was let in")
	}
}

func TestPairingCodeWorksOnce(t *testing.T) {
	w := setup(t)
	link, _, err := agent.StartPairing(w.store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	link.Addr = w.tap.ln.Addr().String()
	var s *client.Session
	eventually(t, "first use", func() error {
		var err error
		_, s, err = client.Pair(context.Background(), t.TempDir(), link.String(), "first")
		return err
	})
	s.Close()
	if _, _, err := client.Pair(context.Background(), t.TempDir(), link.String(), "second"); err == nil {
		t.Fatal("the same pairing code paired a second device")
	}
	c, err := w.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Phones) != 1 || c.Phones[0].Name != "first" {
		t.Fatalf("phones = %+v", c.Phones)
	}
}

func TestWrongSecretDuringOpenWindow(t *testing.T) {
	w := setup(t)
	link, _, err := agent.StartPairing(w.store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	link.Addr = w.tap.ln.Addr().String()
	good := link.String()
	link.Secret = "wrong-secret"
	time.Sleep(500 * time.Millisecond) // let the agent announce the open window
	if _, _, err := client.Pair(context.Background(), t.TempDir(), link.String(), "bad"); err == nil {
		t.Fatal("a wrong secret paired a device")
	}
	// The real code still works after a failed attempt.
	_, s, err := client.Pair(context.Background(), t.TempDir(), good, "good")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestWrongRelayKey(t *testing.T) {
	w := setup(t)
	cfg, _ := w.pair("phone-1")
	other, _ := keys.Generate()
	cfg.RelayKey = keys.Encode(other.Public)
	if _, err := client.Connect(context.Background(), cfg, ""); err == nil {
		t.Fatal("connected to a relay that did not prove the pinned key")
	}
}

func TestWrongAgentKey(t *testing.T) {
	w := setup(t)
	cfg, _ := w.pair("phone-1")
	other, _ := keys.Generate()
	cfg.AgentKey = keys.Encode(other.Public)
	if _, err := client.Connect(context.Background(), cfg, ""); err == nil {
		t.Fatal("connected to a PC that did not prove the pinned key")
	}
}

func TestUnknownService(t *testing.T) {
	w := setup(t)
	_, s := w.pair("phone-1")
	if _, err := s.Open("files"); err == nil {
		t.Fatal("opened a service that is not in the PC's list")
	}
	// The session survives a refused stream.
	if out, _, err := post(s, []byte("still here")); err != nil || string(out) != "still here" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestRevoke(t *testing.T) {
	w := setup(t)
	cfg, s := w.pair("phone-1")
	pub, _ := keys.Decode(cfg.Public)
	if err := agent.Revoke(w.store, keys.ID(pub)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "live session closed after revoke", func() error {
		if !s.Closed() {
			return fmt.Errorf("still open")
		}
		return nil
	})
	eventually(t, "reconnect refused after revoke", func() error {
		s2, err := client.Connect(context.Background(), cfg, "")
		if err == nil {
			s2.Close()
			return fmt.Errorf("revoked device was let in")
		}
		return nil
	})
}

func TestUnenrolledAgentRefused(t *testing.T) {
	w := setup(t)
	store := agent.NewStore(t.TempDir())
	invite := w.relay.Invite(w.relayLn.Addr().String())
	invite.Enroll = "not-the-token"
	cfg, err := agent.Init(store, invite, "intruder", map[string]string{"web": "127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(store, w.quietLog)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.Run(ctx)
	time.Sleep(time.Second)
	pub, _ := keys.Decode(cfg.Public)
	if w.relay.Online(keys.ID(pub)) {
		t.Fatal("a PC without the enrollment token got onto the relay")
	}
	if len(w.relay.Agents()) != 1 {
		t.Fatalf("relay enrolled %d PCs, want 1", len(w.relay.Agents()))
	}
}

func TestOpenFast(t *testing.T) {
	w := setup(t)
	_, s := w.pair("phone-1")

	// Request bytes are written before the PC has confirmed the stream.
	st, err := s.OpenFast("web")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(st, "POST /echo HTTP/1.1\r\nHost: pc\r\nContent-Length: 4\r\nConnection: close\r\n\r\nfast")
	raw, err := io.ReadAll(st)
	st.Close()
	if err != nil || !bytes.HasSuffix(raw, []byte("fast")) || !bytes.Contains(raw, []byte("X-Backend: pc")) {
		t.Fatalf("got %q, %v", raw, err)
	}

	// A refused stream reports the refusal on the first read.
	bad, err := s.OpenFast("files")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("want a refusal, got %v", err)
	}
	bad.Close()
}
