// Package relay is the rendezvous server that runs on the user's VPS.
//
// It authenticates agents and phones by their keys, introduces a phone to the agent it asks for,
// and then forwards opaque bytes between them. It never holds a key that can read session content.
package relay

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/flynn/noise"

	"caduceus/internal/keys"
	"caduceus/internal/wire"
)

const (
	stateFile       = "relay.json"
	maxConns        = 4096 // connections being handled at once, including spliced sessions
	maxPending      = 32   // sessions per agent waiting for the agent's data connection
	maxAllowed      = 256  // phones per agent
	controlIdle     = 90 * time.Second
	controlWriteMax = 5 * time.Second
)

// AgentRecord is one enrolled agent in the relay's state file.
type AgentRecord struct {
	Key   string    `json:"key"`
	Name  string    `json:"name,omitempty"`
	Added time.Time `json:"added"`
}

type state struct {
	Private string                 `json:"private"`
	Public  string                 `json:"public"`
	Enroll  string                 `json:"enroll"`
	Agents  map[string]AgentRecord `json:"agents"`
}

// Relay is one relay instance.
type Relay struct {
	log    *slog.Logger
	path   string
	static noise.DHKey

	mu     sync.Mutex
	st     state
	online map[string]*agentConn

	slots chan struct{}
}

type agentConn struct {
	id   string
	pub  []byte
	ctrl *wire.SecureConn

	wmu sync.Mutex // serializes control writes together with their deadline

	mu      sync.Mutex
	allowed map[string]bool
	pairing bool
	pending map[string]chan net.Conn
	gone    bool
}

func (a *agentConn) send(c wire.Ctrl) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	a.ctrl.SetWriteDeadline(time.Now().Add(controlWriteMax))
	defer a.ctrl.SetWriteDeadline(time.Time{})
	return a.ctrl.WriteJSON(c)
}

// Open loads the relay state from dir, creating keys and an enrollment token on first use.
func Open(dir string, log *slog.Logger) (*Relay, error) {
	if log == nil {
		log = slog.Default()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	r := &Relay{log: log, path: filepath.Join(dir, stateFile), online: map[string]*agentConn{}, slots: make(chan struct{}, maxConns)}
	b, err := os.ReadFile(r.path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &r.st); err != nil {
			return nil, errors.New("relay state file is damaged: " + err.Error())
		}
	case os.IsNotExist(err):
		kp, err := keys.Generate()
		if err != nil {
			return nil, err
		}
		tok, err := keys.Token(24)
		if err != nil {
			return nil, err
		}
		r.st = state{Private: keys.Encode(kp.Private), Public: keys.Encode(kp.Public), Enroll: tok}
		if err := r.save(); err != nil {
			return nil, err
		}
		log.Info("created relay keys", "state", r.path)
	default:
		return nil, err
	}
	if r.st.Agents == nil {
		r.st.Agents = map[string]AgentRecord{}
	}
	priv, err := keys.Decode(r.st.Private)
	if err != nil {
		return nil, err
	}
	pub, err := keys.Decode(r.st.Public)
	if err != nil {
		return nil, err
	}
	r.static = noise.DHKey{Private: priv, Public: pub}
	return r, nil
}

// save writes the state file atomically. Callers hold r.mu or are still single-threaded.
func (r *Relay) save() error {
	b, err := json.MarshalIndent(r.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

// PublicKey returns the relay key that agents and phones pin.
func (r *Relay) PublicKey() string { return r.st.Public }

// Invite builds the code an agent needs to enroll. addr is the address agents and phones will dial.
func (r *Relay) Invite(addr string) wire.RelayInvite {
	return wire.RelayInvite{Addr: addr, RelayKey: r.st.Public, Enroll: r.st.Enroll}
}

// Agents lists enrolled agents by ID.
func (r *Relay) Agents() map[string]AgentRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]AgentRecord, len(r.st.Agents))
	for k, v := range r.st.Agents {
		out[k] = v
	}
	return out
}

// Online reports whether an enrolled PC currently holds a control connection.
func (r *Relay) Online(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online[id] != nil
}

// AgentIDs returns the enrolled agent IDs in a stable order.
func (r *Relay) AgentIDs() []string {
	m := r.Agents()
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Serve accepts connections until the listener is closed.
func (r *Relay) Serve(ln net.Listener) error {
	return r.ServeContext(context.Background(), ln)
}

// ServeContext closes accepted sessions as well as the listener on Desktop shutdown.
func (r *Relay) ServeContext(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		select {
		case r.slots <- struct{}{}:
			go func() {
				stopConn := context.AfterFunc(ctx, func() { c.Close() })
				defer stopConn()
				defer func() { <-r.slots }()
				r.handle(c)
			}()
		default:
			c.Close() // full
		}
	}
}

func (r *Relay) handle(c net.Conn) {
	wire.KeepAlive(c)
	var hello wire.Hello
	sc, peer, err := wire.AcceptRelay(c, r.static, &hello)
	if err != nil {
		c.Close() // scanners and clients with the wrong relay key end here
		return
	}
	if hello.V != wire.Version {
		sc.WriteJSON(wire.Reply{Err: "unsupported protocol version"})
		c.Close()
		return
	}
	switch hello.T {
	case "agent":
		r.handleAgent(sc, peer, hello)
	case "phone":
		r.handlePhone(sc, peer, hello)
	case "data":
		r.handleData(sc, peer, hello)
	default:
		c.Close()
	}
}

// admit checks that an agent key is enrolled, enrolling it when it presents the token.
func (r *Relay) admit(id string, pub []byte, hello wire.Hello) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := keys.Encode(pub)
	if rec, ok := r.st.Agents[id]; ok {
		return keys.Equal(rec.Key, key)
	}
	if r.st.Enroll == "" || !keys.Equal(hello.Enroll, r.st.Enroll) {
		return false
	}
	name := hello.Name
	if len(name) > 64 {
		name = name[:64]
	}
	r.st.Agents[id] = AgentRecord{Key: key, Name: name, Added: time.Now().UTC()}
	if err := r.save(); err != nil {
		r.log.Error("cannot save relay state", "err", err)
		delete(r.st.Agents, id)
		return false
	}
	r.log.Info("agent enrolled", "agent", id, "name", name)
	return true
}

func (r *Relay) handleAgent(sc *wire.SecureConn, pub []byte, hello wire.Hello) {
	defer sc.Close()
	id := keys.ID(pub)
	if !r.admit(id, pub, hello) {
		sc.WriteJSON(wire.Reply{Err: "this PC is not enrolled on the relay"})
		return
	}
	a := &agentConn{id: id, pub: pub, ctrl: sc, allowed: map[string]bool{}, pending: map[string]chan net.Conn{}}

	r.mu.Lock()
	old := r.online[id]
	r.online[id] = a
	r.mu.Unlock()
	if old != nil {
		old.ctrl.Close() // a newer connection from the same PC replaces the older one
	}
	defer func() {
		r.mu.Lock()
		if r.online[id] == a {
			delete(r.online, id)
		}
		r.mu.Unlock()
		a.mu.Lock()
		a.gone = true
		a.pending = map[string]chan net.Conn{}
		a.mu.Unlock()
		r.log.Info("agent offline", "agent", id)
	}()

	sc.SetWriteDeadline(time.Now().Add(controlWriteMax))
	err := sc.WriteJSON(wire.Reply{OK: true, ID: id})
	sc.SetWriteDeadline(time.Time{})
	if err != nil {
		return
	}
	r.log.Info("agent online", "agent", id, "from", sc.RemoteAddr().String())

	for {
		var m wire.Ctrl
		sc.SetReadDeadline(time.Now().Add(controlIdle))
		if err := sc.ReadJSON(&m); err != nil {
			return
		}
		switch m.T {
		case "allow":
			if len(m.Phones) > maxAllowed {
				m.Phones = m.Phones[:maxAllowed]
			}
			set := make(map[string]bool, len(m.Phones))
			for _, p := range m.Phones {
				set[p] = true
			}
			a.mu.Lock()
			a.allowed, a.pairing = set, m.Pairing
			a.mu.Unlock()
		case "ping":
			if a.send(wire.Ctrl{T: "pong"}) != nil {
				return
			}
		}
	}
}

func (r *Relay) handlePhone(sc *wire.SecureConn, pub []byte, hello wire.Hello) {
	phone := keys.ID(pub)
	// One answer for every refusal, so a stranger cannot learn which PCs exist or are online.
	refuse := func() {
		sc.WriteJSON(wire.Reply{Err: "unavailable"})
		sc.Close()
	}

	r.mu.Lock()
	a := r.online[hello.Agent]
	r.mu.Unlock()
	if a == nil {
		refuse()
		return
	}
	conn, err := keys.Token(16)
	if err != nil {
		refuse()
		return
	}
	ready := make(chan net.Conn, 1)
	a.mu.Lock()
	ok := !a.gone && (a.pairing || a.allowed[phone]) && len(a.pending) < maxPending
	if ok {
		a.pending[conn] = ready
	}
	a.mu.Unlock()
	if !ok {
		refuse()
		return
	}
	if err := a.send(wire.Ctrl{T: "open", Conn: conn, Phone: phone}); err != nil {
		a.mu.Lock()
		delete(a.pending, conn)
		a.mu.Unlock()
		refuse()
		return
	}

	var agentSide net.Conn
	select {
	case agentSide = <-ready:
	case <-time.After(wire.HandshakeTimeout):
		a.mu.Lock()
		_, waiting := a.pending[conn]
		delete(a.pending, conn)
		a.mu.Unlock()
		if waiting {
			refuse()
			return
		}
		// The agent's data connection claimed this session in the same instant and is about to hand it over.
		select {
		case agentSide = <-ready:
		case <-time.After(controlWriteMax + time.Second):
			refuse()
			return
		}
	}

	if err := sc.WriteJSON(wire.Reply{OK: true}); err != nil {
		sc.Close()
		agentSide.Close()
		return
	}
	r.log.Info("session start", "agent", a.id, "phone", phone)
	start := time.Now()
	wire.Splice(sc.Raw(), agentSide)
	r.log.Info("session end", "agent", a.id, "phone", phone, "seconds", int(time.Since(start).Seconds()))
}

func (r *Relay) handleData(sc *wire.SecureConn, pub []byte, hello wire.Hello) {
	id := keys.ID(pub)
	r.mu.Lock()
	a := r.online[id]
	r.mu.Unlock()
	var ready chan net.Conn
	if a != nil && keys.Equal(keys.Encode(a.pub), keys.Encode(pub)) {
		a.mu.Lock()
		ready = a.pending[hello.Conn]
		delete(a.pending, hello.Conn)
		a.mu.Unlock()
	}
	if ready == nil {
		sc.WriteJSON(wire.Reply{Err: "no such session"})
		sc.Close()
		return
	}
	sc.SetWriteDeadline(time.Now().Add(controlWriteMax))
	err := sc.WriteJSON(wire.Reply{OK: true})
	sc.SetWriteDeadline(time.Time{})
	if err != nil {
		sc.Close()
		return
	}
	ready <- sc.Raw() // the phone's handler owns the connection from here
}
