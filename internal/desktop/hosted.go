package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"caduceus/internal/agent"
	"caduceus/internal/relay"
	"caduceus/internal/wire"
)

type hostedRelay struct {
	ln     net.Listener
	cancel context.CancelFunc
	done   chan struct{}
}

func (h *hostedRelay) close() {
	h.cancel()
	h.ln.Close()
	<-h.done
}

func (a *App) openHosted(ref agent.RelayRef) (*hostedRelay, error) {
	if !strings.HasPrefix(ref.Embedded, "home-relay-") || filepath.Base(ref.Embedded) != ref.Embedded {
		return nil, errors.New("invalid local relay directory")
	}
	dir := filepath.Join(a.Dir, ref.Embedded)
	if _, err := os.Stat(filepath.Join(dir, "relay.json")); err != nil {
		return nil, errors.New("local relay keys are missing, restore the original relay folder")
	}
	r, err := relay.Open(dir, a.log)
	if err != nil {
		return nil, err
	}
	if r.PublicKey() != ref.Key {
		return nil, errors.New("the local relay key does not match the paired key")
	}
	return a.listenHosted(r, ref.Addr)
}

func (a *App) listenHosted(r *relay.Relay, addr string) (*hostedRelay, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	bind := hostedBind(host)
	ln, err := net.Listen("tcp", net.JoinHostPort(bind, port))
	if err != nil {
		return nil, fmt.Errorf("cannot listen on TCP port %s: %w", port, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &hostedRelay{ln, cancel, make(chan struct{})}
	go func() {
		defer close(h.done)
		if err := r.ServeContext(ctx, ln); err != nil && ctx.Err() == nil {
			a.log.Error("local relay stopped", "err", err)
		}
	}()
	return h, nil
}

func hostedBind(host string) string {
	if host == "::1" {
		return host
	}
	if strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback() {
		return "127.0.0.1"
	}
	return ""
}

func (a *App) handleHostRelay(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host, Name string
		Port       int
		Update     bool
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	addr, err := wire.RelayAddress(in.Host, in.Port)
	if err != nil {
		fail(w, err)
		return
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if in.Update {
		_, err = a.store.Update(func(c *agent.Config) error {
			if c.Relay.Embedded == "" {
				return errors.New("this PC does not host its relay")
			}
			before, p, _ := net.SplitHostPort(c.Relay.Addr)
			after, q, _ := net.SplitHostPort(addr)
			if p != q || hostedBind(before) != hostedBind(after) {
				return errors.New("keep the same listening port and network scope")
			}
			c.Relay.Addr = addr
			return nil
		})
		if err == nil {
			a.refreshAgent()
		}
	} else {
		err = a.createHosted(addr, in.Name)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]string{"address": addr})
}

func (a *App) createHosted(addr, name string) error {
	if a.store.Exists() {
		return errors.New("this PC is already configured")
	}
	dir, err := os.MkdirTemp(a.Dir, "home-relay-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(filepath.Join(dir, "relay.json"))
			os.Remove(dir)
		}
	}()
	r, err := relay.Open(dir, a.log)
	if err != nil {
		return err
	}
	h, err := a.listenHosted(r, addr)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = hostName()
	}
	_, err = agent.InitWithRelay(a.store, r.Invite(addr), name, map[string]string{"hermes": agent.HermesTarget}, filepath.Base(dir))
	if err != nil {
		h.close()
		return err
	}
	keep = true
	a.mu.Lock()
	a.prefs.Paused = false
	a.savePrefs()
	a.hosted = h
	a.mu.Unlock()
	a.startAgent()
	return nil
}
