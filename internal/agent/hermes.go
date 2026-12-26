package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// HermesTarget is the service target that means "the Hermes gateway on this PC", as opposed to a fixed host:port.
//
// The Hermes gateway listens on a loopback port that changes between starts, and it accepts a request
// only with a single-use ticket. Hermes ships a helper for programs that forward its port,
// "hermes gateway tickets --serve": it reports the current address and hands out tickets.
// The agent runs that helper and adds a ticket to every request, so a paired phone speaks plain
// HTTP and WebSocket through the encrypted link and no Hermes credential ever leaves the PC.
const HermesTarget = "@hermes"

const (
	ticketWait   = 15 * time.Second
	helperHello  = 30 * time.Second
	bringUpWait  = 150 * time.Second // Hermes is given two minutes to start, and a little on top
	bringUpPause = 20 * time.Second  // between two tries to start Hermes
	wsProtocol   = "hermes-gateway-v1"
	ticketHeader = "X-Hermes-Gateway-Ticket"
)

// FindHermes locates the hermes command.
func FindHermes() string {
	if p, err := exec.LookPath("hermes"); err == nil {
		return p
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			candidates = append(candidates, filepath.Join(d, "hermes", "bin", "hermes.exe"))
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(h, ".hermes", "bin", "hermes"), filepath.Join(h, ".local", "bin", "hermes"))
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// ticketer owns one running "hermes gateway tickets --serve" process.
type ticketer struct {
	command string
	log     *slog.Logger

	mu     sync.Mutex
	proc   *exec.Cmd
	stdin  io.WriteCloser
	lines  chan []byte
	origin *url.URL
	nextID int

	bringingUp bool      // Hermes is being started right now
	broughtUp  time.Time // when the last try to start it ended
	bringUp    func()    // nil: start Hermes with its own command. Tests put their own here.
}

// errStarting is what a request gets while Hermes is being started.
var errStarting = errors.New("Hermes was not running on the PC and is being started. Try again in half a minute")

// startHermesLocked starts Hermes in the background when it is not running, and reports whether
// a start is under way. Hermes has a command for a program in this place, "hermes gateway
// ensure": it brings up the background part the Hermes app would start, without the app's
// window, and does nothing when that part runs already. Called with the lock held.
func (t *ticketer) startHermesLocked() bool {
	if t.bringingUp {
		return true
	}
	if t.command == "" || (!t.broughtUp.IsZero() && time.Since(t.broughtUp) < bringUpPause) {
		return false
	}
	t.bringingUp = true
	go func() {
		t.log.Info("Hermes is not running on this PC: starting it")
		began := time.Now()
		run := t.bringUp
		if run == nil {
			run = t.ensure
		}
		run()
		t.mu.Lock()
		t.bringingUp, t.broughtUp = false, time.Now()
		t.mu.Unlock()
		t.log.Info("the try to start Hermes is over", "seconds", int(time.Since(began).Seconds()))
	}()
	return true
}

// ensure runs "hermes gateway ensure" and writes down what came of it.
func (t *ticketer) ensure() {
	ctx, cancel := context.WithTimeout(context.Background(), bringUpWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.command, "gateway", "ensure", "--json", "--timeout", "120")
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	hideWindow(cmd)
	out, err := cmd.Output()
	var r struct {
		State  string `json:"state"`
		Reason string `json:"reason_code"`
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			json.Unmarshal([]byte(line), &r)
		}
	}
	if err != nil || r.State != "ready" {
		t.log.Warn("Hermes did not start", "state", r.State, "reason", r.Reason, "err", err)
		return
	}
	t.log.Info("Hermes is running")
}

type helperLine struct {
	Type     string `json:"type"`
	OK       bool   `json:"ok"`
	ID       int    `json:"id"`
	Ticket   string `json:"ticket"`
	Endpoint struct {
		APIOrigin string `json:"api_origin"`
	} `json:"endpoint"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (t *ticketer) stopLocked() {
	if t.proc == nil {
		return
	}
	t.stdin.Close()
	t.proc.Process.Kill()
	go t.proc.Wait()
	t.proc, t.stdin, t.lines, t.origin = nil, nil, nil, nil
}

func (t *ticketer) readLocked(wait time.Duration) (helperLine, error) {
	var hl helperLine
	select {
	case b, ok := <-t.lines:
		if !ok {
			return hl, errors.New("the Hermes ticket helper exited")
		}
		if err := json.Unmarshal(b, &hl); err != nil {
			return hl, errors.New("unexpected output from the Hermes ticket helper")
		}
		return hl, nil
	case <-time.After(wait):
		return hl, errors.New("the Hermes ticket helper did not answer")
	}
}

func (t *ticketer) startLocked() error {
	if t.command == "" {
		// Hermes may have been installed after this program started: look again.
		t.command = FindHermes()
	}
	if t.command == "" {
		return errors.New("Hermes Agent was not found on this PC. Install it, or put the full path of the hermes program as \"hermes_command\" into agent.json in the settings folder")
	}
	cmd := exec.Command(t.command, "gateway", "tickets", "--serve")
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return errors.New("cannot start hermes: " + err.Error())
	}
	lines := make(chan []byte, 4)
	go func() {
		defer close(lines)
		r := bufio.NewReaderSize(stdout, 128<<10)
		for {
			b, err := r.ReadBytes('\n')
			if len(b) > 0 {
				lines <- b
			}
			if err != nil {
				return
			}
		}
	}()
	t.proc, t.stdin, t.lines = cmd, stdin, lines

	hello, err := t.readLocked(helperHello)
	// The helper says so, or simply ends, when there is no Hermes to give tickets for.
	absent := (err == nil && hello.Type == "error") || (err != nil && strings.Contains(err.Error(), "exited"))
	if err == nil && hello.Type == "error" {
		err = errors.New("Hermes gateway is not running: " + hello.Error.Message)
	}
	if absent && t.startHermesLocked() {
		err = errStarting
	}
	if err == nil && hello.Type != "hello" {
		err = errors.New("unexpected first line from the Hermes ticket helper")
	}
	if err == nil {
		t.origin, err = url.Parse(hello.Endpoint.APIOrigin)
		if err == nil && (t.origin.Scheme != "http" || t.origin.Host == "") {
			err = errors.New("Hermes reported an unusable address")
		}
	}
	if err != nil {
		t.stopLocked()
		return err
	}
	t.log.Info("found the Hermes gateway", "addr", t.origin.Host)
	return nil
}

// errProfile is returned when Hermes gives no ticket for the profile a request names.
type errProfile struct{ code string }

func (e *errProfile) Error() string {
	return "Hermes gives no access to this profile from here: " + e.code
}

// requestProfile is the Hermes profile a request names in its address, or "" when it names none
// or the main one. Hermes keeps the chats of each profile apart, and it serves a chat of another
// profile, and the files of that chat, only to a ticket made out for that profile.
func requestProfile(r *http.Request) string {
	names := r.URL.Query()["profile"]
	if len(names) != 1 {
		return ""
	}
	name := names[0]
	if name == "" || name == "current" || name == "default" || len(name) > 64 {
		return ""
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return ""
		}
	}
	return name
}

// ticket returns a fresh single-use ticket and the gateway address it is valid for. With profile
// the ticket is made out for that profile of Hermes, otherwise for the one Hermes runs in.
// If the helper has died, for example because the gateway was restarted on another port, it is started again once.
func (t *ticketer) ticket(purpose, profile string) (string, *url.URL, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if t.proc == nil {
			if err := t.startLocked(); err != nil {
				return "", nil, err
			}
		}
		t.nextID++
		id := t.nextID
		ask := map[string]any{"id": id, "purpose": purpose}
		if profile != "" {
			ask["profile"] = profile
		}
		req, _ := json.Marshal(ask)
		if _, err := t.stdin.Write(append(req, '\n')); err != nil {
			lastErr = err
			t.stopLocked()
			continue
		}
		hl, err := t.readLocked(ticketWait)
		if err != nil {
			lastErr = err
			t.stopLocked()
			continue
		}
		if profile != "" && !hl.OK && hl.ID == id {
			// The helper is well: it is this profile that Hermes does not hand out.
			return "", nil, &errProfile{code: hl.Error.Code}
		}
		if !hl.OK || hl.ID != id || hl.Ticket == "" {
			lastErr = errors.New("Hermes refused a ticket: " + hl.Error.Code)
			t.stopLocked()
			continue
		}
		return hl.Ticket, t.origin, nil
	}
	return "", nil, lastErr
}

// reset drops the helper so the next request looks the gateway up again.
func (t *ticketer) reset() {
	t.mu.Lock()
	t.stopLocked()
	t.mu.Unlock()
}

// chanListener feeds phone streams to an http.Server.
type chanListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *chanListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *chanListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// hermesProxy serves HTTP on phone streams and forwards each request to the Hermes gateway with a ticket.
type hermesProxy struct {
	relayAddress func() string
	t            *ticketer
	ln           *chanListener
	srv          *http.Server
	client       *http.Transport
	waker        waker
	fish         *fishServer
	voice        *voiceBox // the voice made on this PC, which answers requests for speech when it is on
}

func newHermesProxy(command string, log *slog.Logger) *hermesProxy {
	p := &hermesProxy{
		fish: newFishServer(),
		t:    &ticketer{command: command, log: log},
		ln:   &chanListener{conns: make(chan net.Conn), done: make(chan struct{})},
		client: &http.Transport{
			Proxy:               nil, // always straight to loopback
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     60 * time.Second,
		},
	}
	p.srv = &http.Server{Handler: http.HandlerFunc(p.handle), ReadHeaderTimeout: 20 * time.Second}
	go p.srv.Serve(p.ln)
	return p
}

// serve hands one phone stream to the HTTP server, which closes it when the phone is done.
func (p *hermesProxy) serve(c net.Conn) {
	select {
	case p.ln.conns <- c:
	case <-p.ln.done:
		c.Close()
	}
}

func (p *hermesProxy) close() {
	if p.fish != nil {
		p.fish.close()
	}
	if p.voice != nil {
		p.voice.stop()
	}
	p.srv.Close()
	p.ln.Close()
	p.t.reset()
}

func isWebSocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func (p *hermesProxy) handle(w http.ResponseWriter, r *http.Request) {
	// A browser page adds Origin to cross-site requests. Hermes refuses those, and so do we:
	// stripping the header here would let any web page drive the agent through a local forwarder.
	if _, has := r.Header["Origin"]; has {
		http.Error(w, "requests that carry an Origin header are refused", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/caduceus/realtime1/") {
		p.handleFish(w, r)
		return
	}
	if r.URL.Path == WakePath {
		if p.fish != nil && r.Method == http.MethodPost {
			p.fish.releaseIdle()
		}
		p.handleWake(w, r) // for the agent itself: load the model before the first question
		return
	}
	if r.URL.Path == ModelChatPath {
		if p.fish != nil && r.Method == http.MethodPost {
			p.fish.releaseIdle()
		}
		p.handleModelChat(w, r) // a chat with the model alone: Hermes is not asked
		return
	}
	if r.URL.Path == SuggestPath {
		p.handleSuggest(w, r) // messages the user might send next: Hermes is not asked either
		return
	}
	if r.URL.Path == AboutPath {
		p.handleAbout(w, r) // which version of the PC program this is
		return
	}
	if r.URL.Path == SetupPath {
		p.handleSetup(w, r) // a look at the whole setup: nothing is sent to a model
		return
	}
	if r.URL.Path == ModelDefaultPath {
		p.handleModelDefault(w, r) // the model of a profile, and whether it runs at home
		return
	}
	if r.URL.Path == ModelStatusPath {
		p.handleModelStatus(w, r) // how the model on this PC is doing: only its server's state is read
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == ForgetPath:
		p.handleForget(w, r)
		return
	case r.URL.Path == LocalVoicePath:
		p.handleVoiceState(w, r)
		return
	case r.URL.Path == "/caduceus/relay-address" && p.relayAddress != nil:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"address": p.relayAddress()})
		return
	case r.Method == http.MethodPost && r.URL.Path == LocalSpeakPath:
		p.handleLocalSpeak(w, r) // the voice of this PC, and nobody else
		return
	case r.Method == http.MethodPost && r.URL.Path == "/caduceus/transcribe":
		p.handleFastSTT(w, r)
		return
	case r.Method == http.MethodPost && r.URL.Path == HermesSpeakPath:
		// The phone asks for Hermes's voice, which it does only when its user allowed that.
		r.URL.Path, r.URL.RawPath = SpeakPath, ""
	case strings.HasPrefix(r.URL.Path, SpeakPath):
		p.handleDirectSpeak(w, r) // never passed on to Hermes from here
		return
	}
	ws := isWebSocket(r)
	purpose := "native-http"
	if ws {
		purpose = "interactive"
	}
	// The one WebSocket serves the chats of every profile. A plain request is for one profile.
	profile := ""
	if !ws {
		profile = requestProfile(r)
	}
	ticket, origin, err := p.t.ticket(purpose, profile)
	var refused *errProfile
	if errors.As(err, &refused) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "Hermes is not reachable on the PC: "+err.Error(), http.StatusBadGateway)
		return
	}
	rp := &httputil.ReverseProxy{
		Transport:     p.client,
		FlushInterval: -1, // pass streamed replies through at once
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(origin)
			pr.Out.Host = origin.Host
			// Credentials are added here and nowhere else. Anything the phone sent in their place is dropped.
			pr.Out.Header.Del(ticketHeader)
			pr.Out.Header.Del("X-Hermes-Session-Token")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			if ws {
				pr.Out.Header.Set("Sec-WebSocket-Protocol", wsProtocol+", hermes-gateway-ticket."+ticket)
			} else {
				pr.Out.Header.Set(ticketHeader, ticket)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			p.t.reset() // the gateway may have moved to another port
			http.Error(w, "Hermes did not answer on the PC", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}
