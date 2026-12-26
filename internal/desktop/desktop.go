// Package desktop is Caduceus Link Desktop: the PC agent with a control window.
//
// The window is a page this program serves to this PC only. It is opened as a standalone window
// without browser controls. Nothing in it comes from the internet, and nobody but the logged-in
// user can reach it: every request must carry a secret that is made fresh at each start, must be
// addressed to 127.0.0.1, and must not come from another web page.
package desktop

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rsc.io/qr"

	"caduceus/internal/agent"
	"caduceus/internal/wire"
)

//go:embed ui.html
var page []byte

const (
	cookieName = "caduceus_window"
	prefsFile  = "desktop.json"
	runFile    = "desktop.run"
	windowFile = "window.json" // the window's address and key, kept between starts
)

// Prefs are the settings of the window itself. The agent's own settings stay in agent.json.
type Prefs struct {
	PairMinutes int  `json:"pair_minutes"`
	Paused      bool `json:"paused"`
	// How to reach the relay's server over SSH, remembered after a login that worked so the form
	// need not be filled in again. The password and the passphrase are never kept.
	SSHHost    string `json:"ssh_host,omitempty"`
	SSHPort    int    `json:"ssh_port,omitempty"`
	SSHUser    string `json:"ssh_user,omitempty"`
	SSHKeyFile string `json:"ssh_key_file,omitempty"`
}

// logRing keeps the last lines of the log for the window.
type logRing struct {
	mu    sync.Mutex
	lines []string
	file  io.Writer
}

func (r *logRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		r.lines = append(r.lines, l)
	}
	if len(r.lines) > 300 {
		r.lines = r.lines[len(r.lines)-300:]
	}
	if r.file != nil {
		r.file.Write(p)
	}
	return len(p), nil
}

func (r *logRing) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) < n {
		n = len(r.lines)
	}
	return append([]string(nil), r.lines[len(r.lines)-n:]...)
}

type sshJob struct {
	mu     sync.Mutex
	lines  []string
	done   bool
	err    string
	invite string
}

func (j *sshJob) say(s string) {
	j.mu.Lock()
	j.lines = append(j.lines, s)
	j.mu.Unlock()
}

// App is one running Caduceus Link Desktop.
type App struct {
	Dir     string
	Version string
	// OnShow is called when the window should be opened, with its address.
	OnShow func(url string)
	// OnQuit is called when the user chooses to quit from the window.
	OnQuit func()

	log   *slog.Logger
	ring  *logRing
	store *agent.Store

	mu      sync.Mutex
	prefs   Prefs
	ag      *agent.Agent
	cancel  context.CancelFunc
	done    chan struct{}
	failure string // why the agent could not start
	job     *sshJob
	hosted  *hostedRelay
	setupMu sync.Mutex
	// The page of a newer version, as the last look for one found it. Empty when there is none.
	updatePage string

	picking    atomic.Bool // the dialog for choosing a file is open
	lastPort   int         // the port the window had at the last start, 0 when unknown
	hermesMu   sync.Mutex
	hermesAt   time.Time
	hermesAddr string
	hermesErr  string
	hermesBusy bool

	token string
	ln    net.Listener
	srv   *http.Server
}

// New prepares the app. Nothing is started yet.
func New(dir, version string) (*App, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	a := &App{Dir: dir, Version: version, store: agent.NewStore(dir), ring: &logRing{}, prefs: Prefs{PairMinutes: 10}}
	agent.Version = version // a phone may ask which version of the PC program it talks to
	if f, err := os.OpenFile(filepath.Join(dir, "desktop.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		a.ring.file = f
	}
	a.log = slog.New(slog.NewTextHandler(a.ring, nil))
	if b, err := os.ReadFile(filepath.Join(dir, prefsFile)); err == nil {
		json.Unmarshal(b, &a.prefs)
	}
	if a.prefs.PairMinutes < 1 || a.prefs.PairMinutes > 60 {
		a.prefs.PairMinutes = 10
	}
	// The window's address and key are kept from one start to the next: a window that was left open
	// then works again by itself after the program was restarted or updated.
	var kept struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, windowFile)); err == nil && json.Unmarshal(b, &kept) == nil && len(kept.Token) == 48 {
		a.token, a.lastPort = kept.Token, kept.Port
		return a, nil
	}
	var t [24]byte
	if _, err := rand.Read(t[:]); err != nil {
		return nil, err
	}
	a.token = hex.EncodeToString(t[:])
	return a, nil
}

func (a *App) savePrefs() {
	b, _ := json.MarshalIndent(a.prefs, "", "  ")
	os.WriteFile(filepath.Join(a.Dir, prefsFile), b, 0o600)
}

// ---- the agent ----

// startAgent starts the link if this PC is set up and not paused.
func (a *App) startAgent() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil || a.prefs.Paused || !a.store.Exists() {
		return
	}
	ag, err := agent.New(a.store, a.log)
	if err == nil && a.hosted == nil {
		var cfg agent.Config
		cfg, err = a.store.Load()
		if err == nil && cfg.Relay.Embedded != "" {
			a.hosted, err = a.openHosted(cfg.Relay)
		}
	}
	if err != nil {
		a.failure = err.Error()
		a.log.Error("cannot start", "err", err)
		return
	}
	a.failure = ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.ag, a.cancel, a.done = ag, cancel, done
	go func() {
		defer close(done)
		ag.Run(ctx)
	}()
}

func (a *App) stopAgent() {
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	hosted := a.hosted
	a.hosted = nil
	a.ag, a.cancel, a.done = nil, nil, nil
	a.mu.Unlock()
	if hosted != nil {
		hosted.close()
	}
	if cancel != nil {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	a.hermesMu.Lock()
	a.hermesAt, a.hermesAddr, a.hermesErr = time.Time{}, "", ""
	a.hermesMu.Unlock()
}

// checkHermes refreshes, in the background and at most every ten seconds, whether Hermes answers.
func (a *App) checkHermes(ag *agent.Agent) (addr, problem string, known bool) {
	a.hermesMu.Lock()
	defer a.hermesMu.Unlock()
	if !a.hermesBusy && time.Since(a.hermesAt) > 10*time.Second {
		a.hermesBusy = true
		go func() {
			addr, err := ag.HermesCheck()
			a.hermesMu.Lock()
			a.hermesAt, a.hermesBusy, a.hermesAddr, a.hermesErr = time.Now(), false, addr, ""
			if err != nil {
				a.hermesAddr, a.hermesErr = "", err.Error()
			}
			a.hermesMu.Unlock()
		}()
	}
	return a.hermesAddr, a.hermesErr, a.hermesAddr != "" || a.hermesErr != ""
}

// ---- the local page ----

// Start begins serving the window and starts the agent. It returns the address to open.
func (a *App) Start() (string, error) {
	var ln net.Listener
	var err error
	if a.lastPort > 0 && a.lastPort < 65536 {
		ln, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(a.lastPort))
	}
	if ln == nil { // the first start, or another program has taken the address since
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return "", err
		}
	}
	a.ln = ln
	mux := http.NewServeMux()
	mux.HandleFunc("/open", a.handleOpen)
	mux.HandleFunc("/", a.guard(a.handlePage))
	mux.HandleFunc("/icon.png", a.guard(a.handleIcon))
	mux.HandleFunc("/api/state", a.guard(a.handleState))
	mux.HandleFunc("/api/setup", a.guard(a.handleSetup))
	mux.HandleFunc("/api/pair/start", a.guard(a.handlePairStart))
	mux.HandleFunc("/api/pair/stop", a.guard(a.handlePairStop))
	mux.HandleFunc("/api/phones/rename", a.guard(a.handleRename))
	mux.HandleFunc("/api/phones/remove", a.guard(a.handleRemove))
	mux.HandleFunc("/api/prefs", a.guard(a.handlePrefs))
	mux.HandleFunc("/api/voice/sample", a.guard(a.handleVoiceSample))
	mux.HandleFunc("/api/check", a.guard(a.handleCheck))
	mux.HandleFunc("/api/check/guide", a.guard(a.handleGuide))
	mux.HandleFunc("/api/reset", a.guard(a.handleReset))
	mux.HandleFunc("/api/quit", a.guard(a.handleQuit))
	mux.HandleFunc("/api/update", a.guard(a.handleUpdate))
	mux.HandleFunc("/api/update/open", a.guard(a.handleUpdateOpen))
	mux.HandleFunc("/api/ssh/hostkey", a.guard(a.handleHostKey))
	mux.HandleFunc("/api/ssh/check", a.guard(a.handleSSHCheck))
	mux.HandleFunc("/api/ssh/install", a.guard(a.handleSSHInstall))
	mux.HandleFunc("/api/ssh/job", a.guard(a.handleSSHJob))
	mux.HandleFunc("/api/manual", a.guard(a.handleManual))
	mux.HandleFunc("/api/host-relay", a.guard(a.handleHostRelay))
	mux.HandleFunc("/api/pick/key", a.guard(a.handlePickKey))
	a.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go a.srv.Serve(ln)

	run, _ := json.Marshal(map[string]any{"port": a.port(), "token": a.token, "pid": os.Getpid()})
	os.WriteFile(filepath.Join(a.Dir, runFile), run, 0o600)
	keep, _ := json.Marshal(map[string]any{"port": a.port(), "token": a.token})
	os.WriteFile(filepath.Join(a.Dir, windowFile), keep, 0o600)

	a.log.Info("Caduceus Link Desktop started", "version", a.Version)
	a.startAgent()
	return a.WindowURL(), nil
}

func (a *App) port() int { return a.ln.Addr().(*net.TCPAddr).Port }

func (a *App) origin() string { return "http://127.0.0.1:" + strconv.Itoa(a.port()) }

// WindowURL is the address that opens the window. It carries the secret once; the page then keeps it as a cookie.
func (a *App) WindowURL() string { return a.origin() + "/open?k=" + a.token }

// Stop shuts everything down.
func (a *App) Stop() {
	a.stopAgent()
	if a.srv != nil {
		a.srv.Close()
	}
	os.Remove(filepath.Join(a.Dir, runFile))
	a.ring.mu.Lock()
	if c, ok := a.ring.file.(io.Closer); ok {
		c.Close()
	}
	a.ring.file = nil
	a.ring.mu.Unlock()
}

// AlreadyRunning asks an instance that is already running for this folder to show its window.
func AlreadyRunning(dir string) bool {
	running, _ := Running(dir)
	return running
}

// Running does what AlreadyRunning does and also tells which version the running instance is, so
// that someone who starts a newer program learns that the older one has to be closed first.
func Running(dir string) (bool, string) {
	b, err := os.ReadFile(filepath.Join(dir, runFile))
	if err != nil {
		return false, ""
	}
	var r struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &r) != nil || r.Port == 0 {
		return false, ""
	}
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/state?show=1", r.Port), nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: r.Token})
	req.Header.Set("X-Caduceus", "1")
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, ""
	}
	var st struct {
		Version string `json:"version"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st)
	return true, st.Version
}

func (a *App) hostOK(r *http.Request) bool {
	p := strconv.Itoa(a.port())
	return r.Host == "127.0.0.1:"+p || r.Host == "localhost:"+p
}

func (a *App) handleOpen(w http.ResponseWriter, r *http.Request) {
	if !a.hostOK(r) || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("k")), []byte(a.token)) != 1 {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: a.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// guard lets a request through only if it comes from the window of this program.
func (a *App) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// The Host check stops a web page that points its own domain name at 127.0.0.1.
		if !a.hostOK(r) {
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.token)) != 1 {
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			// A page on another site cannot set this header without asking, and may not read our cookie either.
			if o := r.Header.Get("Origin"); (o != "" && o != a.origin() && o != "http://localhost:"+strconv.Itoa(a.port())) || r.Header.Get("X-Caduceus") != "1" {
				http.Error(w, "not allowed", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next(w, r)
	}
}

func (a *App) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Listen embeds the WAV returned by the local voice worker as a data URL.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; media-src data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Write(page)
}

func (a *App) handleIcon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Write(WindowIcon)
}

// registered tells where the relay of this PC is, if the PC is registered with one.
func (a *App) registered() (host string, port int, addr string, ok bool) {
	cfg, err := a.store.Load()
	if err != nil {
		return "", 0, "", false
	}
	h, p, err := net.SplitHostPort(cfg.Relay.Addr)
	if err != nil {
		return "", 0, "", false
	}
	n, _ := strconv.Atoi(p)
	return h, n, cfg.Relay.Addr, true
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func body(r *http.Request, v any) error {
	if r.Method != http.MethodPost {
		return errors.New("use POST")
	}
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

type phoneOut struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Added  int64  `json:"added"`
	Online bool   `json:"online"`
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("show") == "1" && a.OnShow != nil {
		go a.OnShow(a.WindowURL())
	}
	a.mu.Lock()
	ag, prefs, failure := a.ag, a.prefs, a.failure
	a.mu.Unlock()

	out := map[string]any{
		"version": a.Version, "os": runtime.GOOS, "setup": a.store.Exists(), "paused": prefs.Paused, "failure": failure, "host": hostName(),
		"prefs": map[string]any{"pair_minutes": prefs.PairMinutes, "autostart": autostartEnabled(), "autostart_supported": autostartSupported},
		"log":   a.ring.tail(40),
	}
	server := map[string]any{"host": prefs.SSHHost, "port": prefs.SSHPort, "user": prefs.SSHUser, "key_file": prefs.SSHKeyFile}
	if host, _, _, ok := a.registered(); ok {
		server["host"] = host // the form under Relay is always about the server this PC is connected to
	}
	out["ssh"] = server
	if cfg, err := a.store.Load(); err == nil {
		out["name"] = cfg.Name
		out["voice"] = voiceState(agent.VoiceDir(a.Dir), cfg.Voice)
		relay := map[string]any{"addr": cfg.Relay.Addr, "connected": false}
		if cfg.Relay.Embedded != "" {
			relay["hosted"] = true
			relay["host"], relay["port"], _ = net.SplitHostPort(cfg.Relay.Addr)
		}
		online := map[string]int{}
		if ag != nil {
			st := ag.Status()
			out["id"] = st.ID
			relay["connected"], relay["error"] = st.RelayConnected, st.RelayError
			if st.RelayConnected {
				relay["since"] = st.RelaySince.Unix()
			}
			online = st.Online
			addr, problem, known := a.checkHermes(ag)
			out["hermes"] = map[string]any{"known": known, "ok": addr != "", "addr": addr, "error": problem}
		}
		out["relay"] = relay
		phones := make([]phoneOut, 0, len(cfg.Phones))
		for _, p := range cfg.Phones {
			phones = append(phones, phoneOut{ID: p.ID, Name: p.Name, Added: p.Added.Unix(), Online: online[p.ID] > 0})
		}
		sort.SliceStable(phones, func(i, j int) bool { return phones[i].Added > phones[j].Added })
		out["phones"] = phones
		pairing := map[string]any{"open": cfg.Pairing.Open()}
		if cfg.Pairing.Open() {
			pairing["expires"] = cfg.Pairing.Expires.Unix()
		}
		out["pairing"] = pairing
	}
	reply(w, out)
}

func hostName() string {
	h, _ := os.Hostname()
	if h == "" {
		h = "My PC"
	}
	return h
}

// connect registers this PC with a relay from its invite code and starts the link.
func (a *App) connect(code, name string) error {
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	invite, err := wire.ParseRelayInvite(strings.TrimSpace(code))
	if err != nil {
		return err
	}
	if name = strings.TrimSpace(name); name == "" {
		name = hostName()
	}
	if _, err := agent.Init(a.store, invite, name, map[string]string{"hermes": agent.HermesTarget}); err != nil {
		return err
	}
	a.log.Info("registered with a relay", "relay", invite.Addr)
	a.startAgent()
	return nil
}

func (a *App) handleSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Invite string `json:"invite"`
		Name   string `json:"name"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := a.connect(in.Invite, in.Name); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

// QRSVG draws text as a QR code: black on white whatever the window's colours are, with a quiet border.
func QRSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	var d strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				fmt.Fprintf(&d, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	n := code.Size + 8
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="-4 -4 %d %d" shape-rendering="crispEdges"><rect x="-4" y="-4" width="%d" height="%d" fill="#fff"/><path d="%s" fill="#000"/></svg>`,
		n, n, n, n, d.String()), nil
}

func (a *App) handlePairStart(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	a.mu.Lock()
	minutes := a.prefs.PairMinutes
	a.mu.Unlock()
	link, expires, err := agent.StartPairing(a.store, time.Duration(minutes)*time.Minute)
	if err != nil {
		fail(w, err)
		return
	}
	code := link.String()
	svg, err := QRSVG(code)
	if err != nil {
		fail(w, err)
		return
	}
	a.refreshAgent()
	a.log.Info("pairing code shown", "valid_minutes", minutes)
	reply(w, map[string]any{"code": code, "svg": svg, "expires": expires.Unix()})
}

// handlePickKey shows the dialog for choosing the SSH key file and answers with its path, or with
// an empty path when the dialog was closed. Only one dialog is open at a time.
func (a *App) handlePickKey(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if !a.picking.CompareAndSwap(false, true) {
		fail(w, errors.New("the dialog for choosing the file is already open"))
		return
	}
	defer a.picking.Store(false)
	start := ""
	if home, err := os.UserHomeDir(); err == nil {
		start = home
		if st, err := os.Stat(filepath.Join(home, ".ssh")); err == nil && st.IsDir() {
			start = filepath.Join(home, ".ssh")
		}
	}
	p, err := PickFile("Choose the private key file", start)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]string{"path": p})
}

// refreshAgent lets the running agent take over, at once, settings this window has just changed.
func (a *App) refreshAgent() {
	a.mu.Lock()
	ag := a.ag
	a.mu.Unlock()
	if ag != nil {
		ag.Refresh()
	}
}

func (a *App) handlePairStop(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := agent.StopPairing(a.store); err != nil {
		fail(w, err)
		return
	}
	a.refreshAgent()
	reply(w, map[string]bool{"ok": true})
}

func (a *App) handleRename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := agent.RenamePhone(a.store, in.ID, in.Name); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (a *App) handleRemove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := agent.Revoke(a.store, in.ID); err != nil {
		fail(w, err)
		return
	}
	a.refreshAgent()
	a.log.Info("removed a phone", "phone", in.ID)
	reply(w, map[string]bool{"ok": true})
}

// voiceState is what the window shows about the voice made on this PC.
func voiceState(dir string, ref agent.VoiceRef) map[string]any {
	python, names := agent.VoicesInstalled(dir)
	byLang := map[string][]string{}
	for _, n := range names {
		byLang[agent.VoiceLanguage(n)] = append(byLang[agent.VoiceLanguage(n)], n)
	}
	chosen := map[string]string{}
	for lang, list := range byLang {
		chosen[lang] = ref.Selected(lang, list)
	}
	omni := strings.Contains(python, ".venv-omni-gpu")
	if omni {
		dir = filepath.Join(os.Getenv("CADUCEUS_OMNIVOICE"), "omni-voices")
	}
	return map[string]any{"installed": python != "" && len(names) > 0, "on": ref.On, "folder": dir, "voices": byLang, "chosen": chosen, "omni": omni, "realtime1": omni && agent.Realtime1Installed()}
}

// handleVoiceSample speaks a sentence with one voice, so a voice can be chosen by ear.
// setupGuide is the page that walks through the whole setup.
const setupGuide = "https://github.com/Artur86k/caduceus-link/blob/main/docs/DESKTOP.md"

// handleGuide shows the setup guide in the user's browser.
func (a *App) handleGuide(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := openAddress(setupGuide); err != nil {
		fail(w, errors.New("the browser could not be opened: "+err.Error()))
		return
	}
	reply(w, map[string]any{"ok": true})
}

// handleCheck looks at the whole setup and says, line by line, what works and how to mend what does not.
func (a *App) handleCheck(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	a.mu.Lock()
	ag := a.ag
	failure := a.failure
	a.mu.Unlock()
	if ag == nil {
		if cfg, err := a.store.Load(); err == nil && cfg.Relay.Embedded != "" {
			check := agent.SetupCheck{ID: "hosted", Title: "Relay on this PC", State: "warn", Detail: "The local relay is paused.", Fix: "Turn on Let phones connect in Overview."}
			if failure != "" {
				check.State, check.Detail, check.Fix = "fail", failure, "Resolve the startup error and restart Desktop."
			}
			reply(w, map[string]any{"checks": []agent.SetupCheck{check}})
			return
		}
		fail(w, errors.New("this PC is not connected to a relay yet, or phones are switched off"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	st := ag.Status()
	relay := agent.SetupCheck{ID: "relay", Title: "Relay", State: "ok", Detail: "Connected to " + st.RelayAddr + "."}
	if !st.RelayConnected {
		relay.State, relay.Detail = "fail", "Not connected to "+st.RelayAddr+"."
		if st.RelayError != "" {
			relay.Detail += " " + st.RelayError
		}
		relay.Fix = "Check the internet connection of this PC, then that the relay runs on your server (see Relay)."
	}
	checks := []agent.SetupCheck{relay}
	if cfg, err := a.store.Load(); err == nil && cfg.Relay.Embedded != "" {
		checks = nil
		check := agent.SetupCheck{ID: "hosted", Title: "Relay on this PC", State: "ok", Detail: "Local link active. Check " + cfg.Relay.Addr + " from the paired phone over mobile data to verify internet access."}
		if !st.RelayConnected {
			check.State = "fail"
			check.Detail = "The PC has not connected to its built-in relay."
		}
		checks = append(checks, check)
	}
	reply(w, map[string]any{"checks": append(checks, ag.SetupChecks(ctx)...)})
}

func (a *App) handleVoiceSample(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	text := map[string]string{
		"ru": "Привет! Так звучит этот голос. Сегодня хороший день, чтобы поговорить.",
		"uk": "Привіт! Так звучить цей голос. Сьогодні гарний день для розмови.",
		"de": "Hallo! So klingt diese Stimme. Heute ist ein guter Tag für ein Gespräch.",
		"es": "¡Hola! Así suena esta voz. Hoy es un buen día para conversar.",
		"fr": "Bonjour ! Voici comment sonne cette voix. C'est une belle journée pour discuter.",
		"zh": "你好！这个声音听起来是这样的。今天是聊天的好日子。",
	}[agent.VoiceLanguage(in.Name)]
	if text == "" {
		text = "Hello! This is how this voice sounds. Today is a good day for a talk."
	}
	a.mu.Lock()
	ag := a.ag
	a.mu.Unlock()
	var wav []byte
	var err error
	if ag != nil {
		wav, err = ag.VoiceSample(in.Name, text)
	} else {
		wav, err = agent.VoiceSample(agent.VoiceDir(a.Dir), in.Name, text)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]string{"wav": base64.StdEncoding.EncodeToString(wav)})
}

func (a *App) handlePrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        *string `json:"name"`
		PairMinutes *int    `json:"pair_minutes"`
		Autostart   *bool   `json:"autostart"`
		Paused      *bool   `json:"paused"`
		VoiceOn     *bool   `json:"voice_on"`
		VoiceLang   string  `json:"voice_lang"`
		VoiceName   string  `json:"voice_name"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if in.VoiceOn != nil || in.VoiceLang != "" {
		if in.VoiceLang != "" {
			_, names := agent.VoicesInstalled(agent.VoiceDir(a.Dir))
			valid := false
			for _, n := range names {
				if n == in.VoiceName && agent.VoiceLanguage(n) == in.VoiceLang {
					valid = true
					break
				}
			}
			if !valid {
				fail(w, errors.New("this voice is not installed for that language"))
				return
			}
		}
		if err := agent.SetVoice(a.store, in.VoiceOn, in.VoiceLang, in.VoiceName); err != nil {
			fail(w, err)
			return
		}
		if in.VoiceOn != nil {
			a.log.Info("voice made on this PC", "on", *in.VoiceOn)
		}
		a.mu.Lock()
		ag := a.ag
		a.mu.Unlock()
		if ag != nil {
			// The agent reads its settings again within seconds. The voices are read from disk
			// a little after that, so the first answer does not wait for them.
			time.AfterFunc(agent.ReloadEvery+time.Second, ag.VoiceWarm)
		}
	}
	if in.Name != nil {
		if err := agent.SetName(a.store, *in.Name); err != nil {
			fail(w, err)
			return
		}
	}
	if in.Autostart != nil {
		if err := setAutostart(*in.Autostart, a.Dir); err != nil {
			fail(w, err)
			return
		}
	}
	a.mu.Lock()
	if in.PairMinutes != nil && *in.PairMinutes >= 1 && *in.PairMinutes <= 60 {
		a.prefs.PairMinutes = *in.PairMinutes
	}
	pauseChanged := in.Paused != nil && *in.Paused != a.prefs.Paused
	if pauseChanged {
		a.prefs.Paused = *in.Paused
	}
	a.savePrefs()
	paused := a.prefs.Paused
	a.mu.Unlock()
	if pauseChanged {
		if paused {
			a.log.Info("paused: phones cannot connect")
			a.stopAgent()
		} else {
			a.log.Info("resumed")
			a.startAgent()
		}
	}
	reply(w, map[string]bool{"ok": true})
}

// handleReset forgets the relay and every paired phone. The window asks twice before calling it.
func (a *App) handleReset(w http.ResponseWriter, r *http.Request) {
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := body(r, &in); err != nil || in.Confirm != "forget everything" {
		fail(w, errors.New("not confirmed"))
		return
	}
	a.stopAgent()
	for _, name := range []string{"", ".tmp", ".lock"} {
		os.Remove(a.store.Path() + name)
	}
	a.log.Info("settings deleted: this PC is no longer registered with a relay")
	reply(w, map[string]bool{"ok": true})
}

func (a *App) handleQuit(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
	if a.OnQuit != nil {
		go func() {
			time.Sleep(200 * time.Millisecond)
			a.OnQuit()
		}()
	}
}

// ---- installing the relay over SSH ----

type sshIn struct {
	SSHTarget
	RelayPort    int  `json:"relay_port"`
	OpenFirewall bool `json:"open_firewall"`
	ReuseOnly    bool `json:"reuse_only"`
}

func (in *sshIn) relayPort() int {
	if in.RelayPort == 0 {
		return DefaultRelayPort
	}
	return in.RelayPort
}

func (a *App) handleHostKey(w http.ResponseWriter, r *http.Request) {
	var in sshIn
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := HostKey(ctx, in.SSHTarget)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, info)
}

func (a *App) handleSSHCheck(w http.ResponseWriter, r *http.Request) {
	var in sshIn
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	port := in.relayPort()
	_, relayPort, _, update := a.registered()
	if update {
		if err := a.sameServer(in.Host); err != nil {
			fail(w, err)
			return
		}
		port = relayPort
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, err := Check(ctx, in.SSHTarget, port, in.OpenFirewall)
	if err != nil {
		fail(w, err)
		return
	}
	if update {
		p.Plan = PlanForUpdate(p.Plan)
	}
	// The login worked: remember where the server is and who logs in. Never the password.
	a.mu.Lock()
	a.prefs.SSHHost, a.prefs.SSHPort, a.prefs.SSHUser, a.prefs.SSHKeyFile = strings.TrimSpace(in.Host), in.Port, strings.TrimSpace(in.User), strings.TrimSpace(in.KeyFile)
	a.savePrefs()
	a.mu.Unlock()
	reply(w, p)
}

func (a *App) handleSSHInstall(w http.ResponseWriter, r *http.Request) {
	var in struct {
		sshIn
		Name string `json:"name"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	_, relayPort, relayAddr, update := a.registered()
	if a.store.Exists() && !update {
		fail(w, errors.New("this PC is already registered with a relay"))
		return
	}
	if update {
		if err := a.sameServer(in.Host); err != nil {
			fail(w, err)
			return
		}
	}
	a.mu.Lock()
	if a.job != nil && !a.job.finished() {
		a.mu.Unlock()
		fail(w, errors.New("an installation is already running"))
		return
	}
	job := &sshJob{}
	a.job = job
	a.mu.Unlock()

	a.log.Info("installing the relay over SSH", "server", in.Host, "reuse_only", in.ReuseOnly, "update", update)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		o := InstallOptions{
			Port: in.relayPort(), PublicAddr: net.JoinHostPort(strings.TrimSpace(in.Host), strconv.Itoa(in.relayPort())),
			OpenFirewall: in.OpenFirewall, ReuseOnly: in.ReuseOnly,
		}
		if update {
			// The relay keeps its keys and its list of PCs, so this PC and its phones stay as they are.
			o.Port, o.PublicAddr, o.ReuseOnly, o.UpdateOnly = relayPort, relayAddr, false, true
		}
		invite, err := Install(ctx, in.SSHTarget, o, job.say)
		if err == nil && !update {
			job.say("Registering this PC with the relay")
			err = a.connect(invite, in.Name)
		}
		job.mu.Lock()
		job.done = true
		if err != nil {
			job.err = err.Error()
			a.log.Warn("relay installation failed", "err", err)
		} else {
			a.log.Info("relay installed")
		}
		job.mu.Unlock()
	}()
	reply(w, map[string]bool{"ok": true})
}

// sameServer refuses a server other than the one this PC's relay is on: a relay installed
// elsewhere would not be the one the PC and its phones connect to.
func (a *App) sameServer(host string) error {
	relayHost, _, _, ok := a.registered()
	if ok && !strings.EqualFold(strings.Trim(strings.TrimSpace(host), "[]"), relayHost) {
		return errors.New("this PC is connected to the relay at " + relayHost + ". To use another server, disconnect from this relay first")
	}
	return nil
}

func (j *sshJob) finished() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

func (a *App) handleSSHJob(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	job := a.job
	a.mu.Unlock()
	if job == nil {
		reply(w, map[string]any{"lines": []string{}, "done": true})
		return
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	reply(w, map[string]any{"lines": job.lines, "done": job.done, "error": job.err})
}

func (a *App) handleManual(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Query().Get("host")
	if host != "" && !safeAddr.MatchString(host) {
		host = ""
	}
	reply(w, map[string]any{"steps": ManualSteps(host, DefaultRelayPort), "unit": unitFile(DefaultRelayPort)})
}
