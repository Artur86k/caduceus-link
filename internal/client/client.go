// Package client is the phone side of the link. The Android app will use this same code through
// a Go mobile binding. On a computer it backs the "caduceus client" commands used for testing.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
	"github.com/hashicorp/yamux"

	"caduceus/internal/keys"
	"caduceus/internal/wire"
)

const configFile = "client.json"

// Config is everything a paired device remembers.
type Config struct {
	Private string `json:"private"`
	Public  string `json:"public"`
	Name    string `json:"name,omitempty"`

	RelayAddr string `json:"relay_addr"`
	RelayKey  string `json:"relay_key"`
	AgentKey  string `json:"agent_key"`
	AgentName string `json:"agent_name,omitempty"`
}

func path(dir string) string { return filepath.Join(dir, configFile) }

// Load reads a paired device's settings.
func Load(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return c, errors.New("this device is not paired yet: run \"caduceus client pair\" first")
		}
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func save(dir string, c Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path(dir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(dir))
}

// Remove deletes a paired device's settings, including its private key.
func Remove(dir string) error {
	err := os.Remove(path(dir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// DeviceID is the short ID under which the PC lists this device.
func DeviceID(c Config) string {
	pub, err := keys.Decode(c.Public)
	if err != nil {
		return ""
	}
	return keys.ID(pub)
}

// CheckAddress verifies both pinned keys with a fresh connection, even if a
// previous session is still up. A failed check never replaces the saved route.
func CheckAddress(ctx context.Context, dir, address string, update bool) (string, error) {
	c, err := Load(dir)
	if err != nil {
		return "", err
	}
	if address == "" {
		address = c.RelayAddr
	}
	host, p, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		return "", errors.New("enter the relay address as host:port")
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return "", errors.New("invalid relay port")
	}
	addr, err := wire.RelayAddress(host, port)
	if err != nil {
		return "", err
	}
	previous := c
	c.RelayAddr = addr
	s, err := Connect(ctx, c, "")
	if err != nil {
		return "", err
	}
	s.Close()
	if update && previous.RelayAddr != addr {
		current, err := Load(dir)
		if err != nil || current != previous {
			return "", errors.New("pairing changed during check")
		}
		if err := save(dir, c); err != nil {
			return "", err
		}
	}
	return addr, nil
}

// Session is one live encrypted connection to the PC, carrying any number of streams.
type Session struct {
	mux      *yamux.Session
	Paired   bool     // this connection added the device on the PC
	Services []string // services the PC offers
}

// Open starts a stream to a named service on the PC.
func (s *Session) Open(service string) (net.Conn, error) {
	st, err := s.mux.OpenStream()
	if err != nil {
		return nil, err
	}
	st.SetDeadline(time.Now().Add(20 * time.Second))
	if err := wire.WriteLine(st, wire.StreamReq{Svc: service}); err != nil {
		st.Close()
		return nil, err
	}
	var resp wire.StreamResp
	if err := wire.ReadLine(st, &resp); err != nil {
		st.Close()
		return nil, err
	}
	if !resp.OK {
		st.Close()
		return nil, errors.New(resp.Err)
	}
	st.SetDeadline(time.Time{})
	return st, nil
}

// fastStream is a stream whose "ok" line from the PC has not been read yet.
type fastStream struct {
	net.Conn
	once sync.Once
	err  error
}

func (f *fastStream) Read(p []byte) (int, error) {
	f.once.Do(func() {
		var resp wire.StreamResp
		f.Conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		err := wire.ReadLine(f.Conn, &resp)
		f.Conn.SetReadDeadline(time.Time{})
		switch {
		case err != nil:
			f.err = err
		case !resp.OK:
			f.err = errors.New(resp.Err)
		}
	})
	if f.err != nil {
		return 0, f.err
	}
	return f.Conn.Read(p)
}

// OpenFast starts a stream without waiting for the PC to confirm it, which saves one network
// round trip per stream. A refusal by the PC shows up as the error of the first Read.
func (s *Session) OpenFast(service string) (net.Conn, error) {
	st, err := s.mux.OpenStream()
	if err != nil {
		return nil, err
	}
	if err := wire.WriteLine(st, wire.StreamReq{Svc: service}); err != nil {
		st.Close()
		return nil, err
	}
	return &fastStream{Conn: st}, nil
}

// Closed reports whether the session has ended.
func (s *Session) Closed() bool { return s.mux.IsClosed() }

func (s *Session) Close() error { return s.mux.Close() }

// Connect dials the relay, asks for the PC, and runs the end-to-end handshake.
// secret is the one-time pairing secret, or empty for a device that is already paired.
func Connect(ctx context.Context, c Config, secret string) (*Session, error) {
	priv, err := keys.Decode(c.Private)
	if err != nil {
		return nil, errors.New("settings: bad private key")
	}
	pub, err := keys.Decode(c.Public)
	if err != nil {
		return nil, errors.New("settings: bad public key")
	}
	relayPub, err := keys.Decode(c.RelayKey)
	if err != nil {
		return nil, errors.New("settings: bad relay key")
	}
	agentPub, err := keys.Decode(c.AgentKey)
	if err != nil {
		return nil, errors.New("settings: bad PC key")
	}
	static := noise.DHKey{Private: priv, Public: pub}

	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", c.RelayAddr)
	if err != nil {
		return nil, errors.New("cannot reach the relay: " + err.Error())
	}
	wire.KeepAlive(conn)
	sc, err := wire.DialRelay(conn, static, relayPub, wire.Hello{T: "phone", V: wire.Version, Agent: keys.ID(agentPub)})
	if err != nil {
		conn.Close()
		return nil, err
	}
	rep, err := wire.ReadReply(sc)
	if err != nil {
		conn.Close()
		return nil, errors.New("the relay closed the connection")
	}
	if !rep.OK {
		conn.Close()
		return nil, errors.New("the PC is offline or this device is not paired with it")
	}

	payload, _ := json.Marshal(wire.PairRequest{Secret: secret, Name: c.Name})
	e2e, reply, err := wire.DialE2E(sc.Raw(), static, agentPub, payload)
	if err != nil {
		conn.Close()
		return nil, err
	}
	var pr wire.PairReply
	if err := json.Unmarshal(reply, &pr); err != nil || !pr.OK {
		conn.Close()
		return nil, errors.New("the PC refused this device")
	}
	mux, err := yamux.Client(e2e, wire.MuxConfig())
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Session{mux: mux, Paired: pr.Paired, Services: pr.Services}, nil
}

// Pair uses a pairing code once: it creates this device's key, proves the secret to the PC,
// and saves the settings in dir.
func Pair(ctx context.Context, dir, code, name string) (Config, *Session, error) {
	link, err := wire.ParsePairLink(code)
	if err != nil {
		return Config{}, nil, err
	}
	kp, err := keys.Generate()
	if err != nil {
		return Config{}, nil, err
	}
	c := Config{
		Private: keys.Encode(kp.Private), Public: keys.Encode(kp.Public), Name: name,
		RelayAddr: link.Addr, RelayKey: link.RelayKey, AgentKey: link.AgentKey, AgentName: link.Name,
	}
	s, err := Connect(ctx, c, link.Secret)
	if err != nil {
		return Config{}, nil, err
	}
	if err := save(dir, c); err != nil {
		s.Close()
		return Config{}, nil, err
	}
	return c, s, nil
}

// Forwarder exposes one PC service on a local port, the way the Android app will expose it to its own UI.
type Forwarder struct {
	Config  Config
	Service string
	Log     *slog.Logger

	mu sync.Mutex
	s  *Session
}

func (f *Forwarder) session(ctx context.Context) (*Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.s != nil && !f.s.Closed() {
		return f.s, nil
	}
	s, err := Connect(ctx, f.Config, "")
	if err != nil {
		return nil, err
	}
	f.s = s
	return s, nil
}

// Serve accepts local connections until the listener is closed.
func (f *Forwarder) Serve(ctx context.Context, ln net.Listener) error {
	if f.Log == nil {
		f.Log = slog.Default()
	}
	defer func() {
		f.mu.Lock()
		if f.s != nil {
			f.s.Close()
		}
		f.mu.Unlock()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func() {
			s, err := f.session(ctx)
			if err != nil {
				f.Log.Warn("cannot connect", "err", err)
				c.Close()
				return
			}
			st, err := s.OpenFast(f.Service)
			if err != nil {
				f.Log.Warn("cannot open stream", "service", f.Service, "err", err)
				c.Close()
				return
			}
			wire.Pipe(c, st)
		}()
	}
}
