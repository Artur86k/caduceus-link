package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Waking the language model.
//
// A model server on the PC usually puts the model away after a while without use, and loading it
// again takes most of a minute. The first question after a pause then seems to hang. So the phone
// asks for the model as soon as its user opens the app, long before the first question: it sends
// a request to WakePath, which the agent answers itself. The agent looks up in the settings of
// Hermes which model server Hermes uses and, if that server is on this PC, asks it for a single
// word. That is enough to make it load the model. No chat is created in Hermes for it.
//
// The phone may say which model the chat on its screen needs: the one picked in the app, or the
// model alone. Then that model is woken when it is on this PC, also when the model Hermes uses by
// default is a cloud one.
//
// A model in the cloud needs no waking, and nothing is sent anywhere for it.

// WakePath is the request the phone sends. It never reaches Hermes.
const WakePath = "/caduceus/wake"

// wakeAnswer is what the phone is told.
type wakeAnswer struct {
	Ready bool   `json:"ready"`           // the model answered
	Ms    int64  `json:"ms"`              // how long that took: long means it had to be loaded
	Local bool   `json:"local"`           // the model runs on this PC
	Error string `json:"error,omitempty"` // why it could not be woken
}

// wakeWant is what the phone says about the chat on its screen. A phone that says nothing gets
// the model Hermes uses by default.
type wakeWant struct {
	Model  string `json:"model"`  // the model picked in the app for that chat
	Direct bool   `json:"direct"` // the chat goes to the model alone, past Hermes
}

type waker struct {
	mu           sync.Mutex
	running      chan struct{} // closed when the wake in flight has ended
	runningFor   wakeWant
	runningSince time.Time
	last         wakeAnswer
	lastFor      wakeWant
	lastAt       time.Time
}

// wakeTarget picks the model server to wake. ok is false when nothing on this PC is to be woken.
func wakeTarget(ctx context.Context, rt http.RoundTripper, config []byte, want wakeWant) (base, model string, ok bool) {
	base, model, local := modelEndpoint(config)
	if want.Model != "" && !(local && want.Model == model) {
		for _, s := range localServers(config) {
			if s.model == want.Model {
				return s.base, s.model, true
			}
		}
	}
	if local {
		return base, model, true
	}
	if want.Direct {
		if b, m, _, err := directModel(ctx, rt, config, want.Model); err == nil {
			return b, m, true
		}
	}
	return "", "", false
}

// modelEndpoint reads from the settings of Hermes where its model is served and what it is called.
// local is true when that is a server on this PC or in the network at home.
//
// Hermes shows its settings in two shapes. Its file has a "model" block with the address in it;
// its API gives the model's name alone and lists the servers under "custom_providers".
func modelEndpoint(config []byte) (base, model string, local bool) {
	var cfg struct {
		Model json.RawMessage `json:"model"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return "", "", false
	}
	var block struct {
		BaseURL string `json:"base_url"`
		Default string `json:"default"`
	}
	if json.Unmarshal(cfg.Model, &block) == nil && (block.BaseURL != "" || block.Default != "") {
		base, model = block.BaseURL, block.Default
	} else {
		json.Unmarshal(cfg.Model, &model)
	}
	model = strings.TrimSpace(model)
	if base == "" && model != "" {
	find:
		for _, s := range hermesServers(config) {
			for _, m := range s.models {
				if m == model {
					base = s.base
					break find
				}
			}
		}
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	return base, model, atHome(base)
}

// onThisPC reports whether the address of a model server points at this very PC.
func onThisPC(base string) bool {
	u, err := url.Parse(base)
	if err != nil || base == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

// atHome reports whether the address of a model server points at this PC or at another computer
// of the network at home: a private address, or a name that ends in .local. It is the rule the
// app uses for the word "local" next to a model. Any other address counts as the cloud.
func atHome(base string) bool {
	if onThisPC(base) {
		return true
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local")
}

// modelAt is a model and the server it is asked at.
type modelAt struct{ base, model string }

// hermesServer is a model server of the user's own in the settings of Hermes. models holds its
// models, the one Hermes takes by default first.
type hermesServer struct {
	base   string
	models []string
}

// hermesServers lists the model servers of the user's own that Hermes has in its settings.
// Hermes keeps them in two places: the older list "custom_providers", and the newer "providers",
// which is keyed by a name for the server. A server names its address as base_url, url or api,
// its usual model as model or default_model, and may list more models as names or as keys.
func hermesServers(config []byte) []hermesServer {
	var cfg struct {
		Custom    json.RawMessage `json:"custom_providers"`
		Providers json.RawMessage `json:"providers"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return nil
	}
	var entries []map[string]json.RawMessage
	json.Unmarshal(cfg.Custom, &entries)
	var keyed map[string]map[string]json.RawMessage
	if json.Unmarshal(cfg.Providers, &keyed) == nil {
		keys := make([]string, 0, len(keyed))
		for k := range keyed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			entries = append(entries, keyed[k])
		}
	}
	text := func(e map[string]json.RawMessage, names ...string) string {
		for _, n := range names {
			var s string
			if json.Unmarshal(e[n], &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	var out []hermesServer
	for _, e := range entries {
		s := hermesServer{base: strings.TrimRight(text(e, "base_url", "url", "api"), "/")}
		if s.base == "" {
			continue
		}
		seen := map[string]bool{}
		add := func(m string) {
			if m = strings.TrimSpace(m); m != "" && !seen[m] {
				seen[m] = true
				s.models = append(s.models, m)
			}
		}
		add(text(e, "model", "default_model"))
		var list []json.RawMessage
		var byName map[string]json.RawMessage
		if json.Unmarshal(e["models"], &list) == nil {
			for _, item := range list {
				var name string
				var row struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(item, &name) == nil {
					add(name)
				} else if json.Unmarshal(item, &row) == nil {
					add(row.ID)
				}
			}
		} else if json.Unmarshal(e["models"], &byName) == nil {
			names := make([]string, 0, len(byName))
			for n := range byName {
				if !strings.HasPrefix(n, "__") {
					names = append(names, n)
				}
			}
			sort.Strings(names)
			for _, n := range names {
				add(n)
			}
		}
		if len(s.models) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// localServers lists the models on this PC and in the network at home that Hermes has in its
// settings: those on this PC first, each group in the order of the settings, and for each server
// its usual model first. A server without a model named for it is left out.
func localServers(config []byte) []modelAt {
	var out, near []modelAt
	for _, s := range hermesServers(config) {
		for _, m := range s.models {
			switch {
			case onThisPC(s.base):
				out = append(out, modelAt{s.base, m})
			case atHome(s.base):
				near = append(near, modelAt{s.base, m})
			}
		}
	}
	return append(out, near...)
}

// wakeModel asks an OpenAI-style model server for one word and reports how long the answer took.
func wakeModel(ctx context.Context, client *http.Client, base, model string) (time.Duration, error) {
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "Hi"}},
		"max_tokens": 1,
		"stream":     false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	began := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, errors.New("the model server did not answer")
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return 0, errors.New("the model server answered " + resp.Status)
	}
	return time.Since(began), nil
}

// wake makes sure the model is loaded, once for everybody who asks at the same time.
func (p *hermesProxy) wake(ctx context.Context, want wakeWant) wakeAnswer {
	w := &p.waker
	for {
		w.mu.Lock()
		if w.running == nil && w.lastFor == want && w.last.Ready && time.Since(w.lastAt) < 30*time.Second {
			a := w.last // it answered a moment ago: still loaded
			a.Ms = 0
			w.mu.Unlock()
			return a
		}
		if w.running == nil {
			done := make(chan struct{})
			w.running, w.runningFor, w.runningSince = done, want, time.Now()
			go func() {
				a := p.wakeOnce(want)
				w.mu.Lock()
				w.last, w.lastFor, w.lastAt, w.running = a, want, time.Now(), nil
				w.mu.Unlock()
				close(done)
			}()
		}
		done, mine := w.running, w.runningFor == want
		w.mu.Unlock()
		select {
		case <-done:
			if mine {
				w.mu.Lock()
				defer w.mu.Unlock()
				return w.last
			}
			// A wake for another chat was in flight. It has ended: now this one is asked for.
		case <-ctx.Done():
			return wakeAnswer{Error: "gave up waiting"}
		}
	}
}

func (p *hermesProxy) wakeOnce(want wakeWant) wakeAnswer {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	config, err := p.hermesConfig(ctx)
	if err != nil {
		return wakeAnswer{Error: err.Error()}
	}
	base, model, local := wakeTarget(ctx, p.client, config, want)
	if !local {
		return wakeAnswer{Ready: true, Local: false} // nothing on this PC to wake
	}
	took, err := wakeModel(ctx, &http.Client{Transport: p.client}, base, model)
	if err != nil {
		return wakeAnswer{Local: true, Error: err.Error()}
	}
	p.t.log.Info("model server answered the wake-up", "model", model, "ms", took.Milliseconds())
	return wakeAnswer{Ready: true, Local: true, Ms: took.Milliseconds()}
}

func (p *hermesProxy) handleWake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var want wakeWant
	if b, err := io.ReadAll(io.LimitReader(r.Body, 4096)); err == nil {
		json.Unmarshal(b, &want) // a phone that says nothing sends {}
	}
	want.Model = strings.TrimSpace(want.Model)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p.wake(r.Context(), want))
}
