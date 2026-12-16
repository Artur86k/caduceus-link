package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand"
	"net"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/flynn/noise"
	"github.com/hashicorp/yamux"

	"caduceus/internal/keys"
	"caduceus/internal/wire"
)

const (
	maxSessions  = 16 // phone sessions at once
	maxPhones    = 32 // paired devices
	pingEvery    = 25 * time.Second
	controlIdle  = 75 * time.Second
	dialTimeout  = 10 * time.Second
	targetDialTO = 5 * time.Second
	streamHeadTO = 10 * time.Second
)

// ReloadEvery is how often the running agent checks for settings changed by the command line tools.
var ReloadEvery = 2 * time.Second

var errRefused = errors.New("device is not paired")

// Agent keeps the outbound link to the relay and serves paired phones.
type Agent struct {
	store *Store
	log   *slog.Logger

	mu       sync.Mutex
	cfg      Config
	static   noise.DHKey
	relayPub []byte
	modTime  time.Time
	ctrl     *wire.SecureConn
	live     map[string]map[*yamux.Session]struct{} // phone ID -> open sessions
	hermes   *hermesProxy                           // created on first use
	since    time.Time                              // when the relay connection was made
	lastErr  string                                 // why the last relay attempt failed

	sem chan struct{}
}

// New loads the settings and prepares an agent.
func New(store *Store, log *slog.Logger) (*Agent, error) {
	if log == nil {
		log = slog.Default()
	}
	a := &Agent{store: store, log: log, live: map[string]map[*yamux.Session]struct{}{}, sem: make(chan struct{}, maxSessions)}
	a.modTime = store.ModTime()
	cfg, err := store.Load()
	if err != nil {
		return nil, err
	}
	priv, err := keys.Decode(cfg.Private)
	if err != nil {
		return nil, errors.New("settings: bad private key")
	}
	pub, err := keys.Decode(cfg.Public)
	if err != nil {
		return nil, errors.New("settings: bad public key")
	}
	a.static = noise.DHKey{Private: priv, Public: pub}
	if a.relayPub, err = keys.Decode(cfg.Relay.Key); err != nil {
		return nil, errors.New("settings: bad relay key")
	}
	if cfg.Relay.Addr == "" {
		return nil, errors.New("settings: no relay address")
	}
	a.cfg = cfg
	return a, nil
}

// ID is this PC's public routing ID.
func (a *Agent) ID() string { return keys.ID(a.static.Public) }

// Run keeps the agent connected until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	defer func() {
		a.mu.Lock()
		proxy := a.hermes
		a.mu.Unlock()
		if proxy != nil {
			proxy.close()
		}
	}()
	go a.HermesCheck() // starts Hermes when it is not running
	backoff := time.Second
	for {
		start := time.Now()
		err := a.control(ctx)
		if ctx.Err() != nil {
			return nil
		}
		a.log.Warn("relay link down, will retry", "err", err)
		a.mu.Lock()
		if err != nil {
			a.lastErr = err.Error()
		}
		a.mu.Unlock()
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		wait := backoff + time.Duration(rand.Int63n(int64(backoff)/2+1))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if backoff *= 2; backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

func (a *Agent) snapshot() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *Agent) dialRelay(ctx context.Context, hello wire.Hello) (*wire.SecureConn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	ref := a.snapshot().Relay
	addr := ref.Addr
	if ref.Embedded != "" {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		loop := "127.0.0.1"
		if host == "::1" {
			loop = "::1"
		}
		addr = net.JoinHostPort(loop, port)
	}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	wire.KeepAlive(c)
	sc, err := wire.DialRelay(c, a.static, a.relayPub, hello)
	if err != nil {
		c.Close()
		return nil, err
	}
	rep, err := wire.ReadReply(sc)
	if err != nil {
		c.Close()
		return nil, err
	}
	if !rep.OK {
		c.Close()
		return nil, errors.New("relay: " + rep.Err)
	}
	return sc, nil
}

// control runs one life of the control connection.
func (a *Agent) control(ctx context.Context) error {
	cfg := a.snapshot()
	sc, err := a.dialRelay(ctx, wire.Hello{T: "agent", V: wire.Version, Enroll: cfg.Relay.Enroll, Name: cfg.Name})
	if err != nil {
		return err
	}
	defer sc.Close()
	a.log.Info("connected to relay", "relay", cfg.Relay.Addr, "id", a.ID())

	if cfg.Relay.Enroll != "" { // the token has done its job; do not keep it on disk
		if c, err := a.store.Update(func(c *Config) error { c.Relay.Enroll = ""; return nil }); err == nil {
			a.adopt(c)
		}
	}

	a.mu.Lock()
	a.ctrl = sc
	a.since = time.Now()
	a.lastErr = ""
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.ctrl = nil
		a.mu.Unlock()
	}()
	a.pushAllow()

	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-cctx.Done()
		sc.Close()
	}()
	go a.housekeeping(cctx, sc)

	for {
		var m wire.Ctrl
		sc.SetReadDeadline(time.Now().Add(controlIdle))
		if err := sc.ReadJSON(&m); err != nil {
			return err
		}
		if m.T == "open" {
			go a.session(ctx, m.Conn)
		}
	}
}

// housekeeping pings the relay, picks up settings changed by the command line tools,
// and closes an expired pairing window.
func (a *Agent) housekeeping(ctx context.Context, sc *wire.SecureConn) {
	t := time.NewTicker(ReloadEvery)
	defer t.Stop()
	lastPing := time.Now()
	wasOpen := a.snapshot().Pairing.Open()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if mt := a.store.ModTime(); !mt.Equal(a.modTimeSeen()) {
			if c, err := a.store.Load(); err == nil {
				a.adopt(c)
				a.pushAllow()
			}
		}
		if open := a.snapshot().Pairing.Open(); open != wasOpen {
			wasOpen = open
			if !open {
				if c, err := a.store.Update(func(c *Config) error {
					if !c.Pairing.Open() {
						c.Pairing = nil
					}
					return nil
				}); err == nil {
					a.adopt(c)
				}
			}
			a.pushAllow()
		}
		if time.Since(lastPing) >= pingEvery {
			lastPing = time.Now()
			if sc.WriteJSON(wire.Ctrl{T: "ping"}) != nil {
				return
			}
		}
	}
}

// Refresh takes over settings that were just changed on disk, without waiting for the next look
// at the file: a pairing code works the moment it is shown, and a removed phone is gone at once.
func (a *Agent) Refresh() {
	if c, err := a.store.Load(); err == nil {
		a.adopt(c)
		a.pushAllow()
	}
}

func (a *Agent) modTimeSeen() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modTime
}

// adopt makes c the current settings and closes sessions of phones that are no longer paired.
func (a *Agent) adopt(c Config) {
	paired := make(map[string]bool, len(c.Phones))
	for _, p := range c.Phones {
		paired[p.ID] = true
	}
	var kick []*yamux.Session
	a.mu.Lock()
	a.cfg = c
	a.modTime = a.store.ModTime()
	for id, set := range a.live {
		if !paired[id] {
			for s := range set {
				kick = append(kick, s)
			}
		}
	}
	a.mu.Unlock()
	for _, s := range kick {
		s.Close()
	}
	if len(kick) > 0 {
		a.log.Info("closed sessions of removed devices", "sessions", len(kick))
	}
}

// pushAllow tells the relay which phones it may forward to this PC and whether pairing is open.
func (a *Agent) pushAllow() {
	a.mu.Lock()
	sc := a.ctrl
	ids := make([]string, 0, len(a.cfg.Phones))
	for _, p := range a.cfg.Phones {
		ids = append(ids, p.ID)
	}
	pairing := a.cfg.Pairing.Open()
	a.mu.Unlock()
	if sc != nil {
		sc.WriteJSON(wire.Ctrl{T: "allow", Phones: ids, Pairing: pairing})
	}
}

func serviceNames(c Config) []string {
	names := make([]string, 0, len(c.Services))
	for n := range c.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// authorize decides whether a phone may talk to this PC. It runs inside the end-to-end handshake,
// after the phone's key has been authenticated and before anything is answered.
func (a *Agent) authorize(pub, payload []byte) ([]byte, error) {
	var req wire.PairRequest
	if len(payload) > 0 {
		json.Unmarshal(payload, &req)
	}
	id, key := keys.ID(pub), keys.Encode(pub)

	cfg := a.snapshot()
	for _, p := range cfg.Phones {
		if p.ID == id && keys.Equal(p.Key, key) {
			return json.Marshal(wire.PairReply{OK: true, Services: serviceNames(cfg)})
		}
	}
	if req.Secret == "" {
		return nil, errRefused
	}

	name := req.Name
	if len(name) > 64 {
		name = name[:64]
	}
	c, err := a.store.Update(func(c *Config) error {
		if !c.Pairing.Open() || !keys.Equal(req.Secret, c.Pairing.Secret) {
			return errRefused
		}
		if len(c.Phones) >= maxPhones {
			return errors.New("too many paired devices")
		}
		c.Phones = append(c.Phones, Phone{ID: id, Key: key, Name: name, Added: time.Now().UTC()})
		c.Pairing = nil // one code pairs one device
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.adopt(c)
	a.pushAllow()
	a.log.Info("paired a new device", "phone", id, "name", name)
	return json.Marshal(wire.PairReply{OK: true, Paired: true, Services: serviceNames(c)})
}

// session serves one phone connection that the relay announced.
func (a *Agent) session(ctx context.Context, conn string) {
	select {
	case a.sem <- struct{}{}:
		defer func() { <-a.sem }()
	default:
		a.log.Warn("too many sessions, ignoring a new one")
		return
	}
	sc, err := a.dialRelay(ctx, wire.Hello{T: "data", V: wire.Version, Conn: conn})
	if err != nil {
		a.log.Warn("cannot open session connection", "err", err)
		return
	}
	raw := sc.Raw() // from here the relay only forwards bytes; the end-to-end handshake starts
	e2e, phonePub, err := wire.AcceptE2E(raw, a.static, a.authorize)
	if err != nil {
		raw.Close()
		a.log.Warn("refused a connection", "reason", err.Error())
		return
	}
	phone := keys.ID(phonePub)
	mux, err := yamux.Server(e2e, wire.MuxConfig())
	if err != nil {
		raw.Close()
		return
	}
	defer mux.Close()

	a.mu.Lock()
	if a.live[phone] == nil {
		a.live[phone] = map[*yamux.Session]struct{}{}
	}
	a.live[phone][mux] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.live[phone], mux)
		if len(a.live[phone]) == 0 {
			delete(a.live, phone)
		}
		a.mu.Unlock()
	}()

	go func() {
		select {
		case <-ctx.Done():
			mux.Close()
		case <-mux.CloseChan():
		}
	}()

	a.log.Info("device connected", "phone", phone)
	defer a.log.Info("device disconnected", "phone", phone)
	for {
		st, err := mux.AcceptStream()
		if err != nil {
			return
		}
		go a.stream(st)
	}
}

// hermesProxyFor returns the shared Hermes proxy, creating it on first use.
func (a *Agent) hermesProxyFor() *hermesProxy {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hermes == nil {
		cmd := a.cfg.HermesCommand
		if cmd == "" {
			cmd = FindHermes()
		}
		a.hermes = newHermesProxy(cmd, a.log)
		a.hermes.relayAddress = func() string { return a.snapshot().Relay.Addr }
		a.hermes.voice = newVoiceBox(VoiceDir(filepath.Dir(a.store.Path())), func() VoiceRef { return a.snapshot().Voice }, a.log)
		go a.hermes.voice.warm()
	}
	return a.hermes
}

// stream connects one phone stream to one named local service.
func (a *Agent) stream(st *yamux.Stream) {
	st.SetDeadline(time.Now().Add(streamHeadTO))
	var req wire.StreamReq
	if err := wire.ReadLine(st, &req); err != nil {
		st.Close()
		return
	}
	target := a.snapshot().Services[req.Svc]
	if target == HermesTarget {
		if err := wire.WriteLine(st, wire.StreamResp{OK: true}); err != nil {
			st.Close()
			return
		}
		st.SetDeadline(time.Time{})
		a.hermesProxyFor().serve(st) // the HTTP server owns and closes the stream from here
		return
	}
	defer st.Close()
	if target == "" {
		wire.WriteLine(st, wire.StreamResp{Err: "unknown service"})
		return
	}
	up, err := net.DialTimeout("tcp", target, targetDialTO)
	if err != nil {
		wire.WriteLine(st, wire.StreamResp{Err: "the service is not running on the PC"})
		return
	}
	if err := wire.WriteLine(st, wire.StreamResp{OK: true}); err != nil {
		up.Close()
		return
	}
	st.SetDeadline(time.Time{})
	wire.Pipe(st, up)
}

// Init creates the settings for a new agent from a relay invite.
func Init(store *Store, invite wire.RelayInvite, name string, services map[string]string) (Config, error) {
	return InitWithRelay(store, invite, name, services, "")
}

func InitWithRelay(store *Store, invite wire.RelayInvite, name string, services map[string]string, embedded string) (Config, error) {
	if _, err := keys.Decode(invite.RelayKey); err != nil {
		return Config{}, errors.New("invite: bad relay key")
	}
	if _, _, err := net.SplitHostPort(invite.Addr); err != nil {
		return Config{}, errors.New("invite: relay address must be host:port")
	}
	kp, err := keys.Generate()
	if err != nil {
		return Config{}, err
	}
	c := Config{
		Private:  keys.Encode(kp.Private),
		Public:   keys.Encode(kp.Public),
		Name:     name,
		Relay:    RelayRef{Addr: invite.Addr, Key: invite.RelayKey, Enroll: invite.Enroll, Embedded: embedded},
		Services: services,
		Phones:   []Phone{},
	}
	return c, store.Create(c)
}

// StartPairing opens a pairing window and returns the code for the phone.
func StartPairing(store *Store, ttl time.Duration) (wire.PairLink, time.Time, error) {
	secret, err := keys.Token(24)
	if err != nil {
		return wire.PairLink{}, time.Time{}, err
	}
	expires := time.Now().Add(ttl).UTC()
	c, err := store.Update(func(c *Config) error {
		if len(c.Phones) >= maxPhones {
			return errors.New("too many paired devices: remove one first")
		}
		c.Pairing = &Pairing{Secret: secret, Expires: expires}
		return nil
	})
	if err != nil {
		return wire.PairLink{}, time.Time{}, err
	}
	return wire.PairLink{Addr: c.Relay.Addr, RelayKey: c.Relay.Key, AgentKey: c.Public, Secret: secret, Name: c.Name}, expires, nil
}

// Revoke removes a paired device. A running agent notices within a few seconds and drops its sessions.
func Revoke(store *Store, id string) error {
	_, err := store.Update(func(c *Config) error {
		for i, p := range c.Phones {
			if p.ID == id {
				c.Phones = append(c.Phones[:i], c.Phones[i+1:]...)
				return nil
			}
		}
		return errors.New("no paired device with that ID")
	})
	return err
}
