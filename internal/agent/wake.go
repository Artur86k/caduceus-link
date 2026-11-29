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

type waker struct {
	mu      sync.Mutex
	running chan struct{} // closed when the wake in flight has ended
	last    wakeAnswer
	lastAt  time.Time
}

// modelEndpoint reads from the settings of Hermes where its model is served and what it is called.
// local is true when that is a server on this very PC.
//
// Hermes shows its settings in two shapes. Its file has a "model" block with the address in it;
// its API gives the model's name alone and lists the servers under "custom_providers".
func modelEndpoint(config []byte) (base, model string, local bool) {
	var cfg struct {
		Model  json.RawMessage `json:"model"`
		Custom []struct {
			BaseURL string `json:"base_url"`
			Model   string `json:"model"`
		} `json:"custom_providers"`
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
		for _, c := range cfg.Custom {
			if strings.TrimSpace(c.Model) == model {
				base = c.BaseURL
				break
			}
		}
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || base == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return base, model, false
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		return base, model, ip.IsLoopback()
	}
	return base, model, strings.EqualFold(host, "localhost")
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
func (p *hermesProxy) wake(ctx context.Context) wakeAnswer {
	w := &p.waker
	w.mu.Lock()
	if w.running == nil && w.last.Ready && time.Since(w.lastAt) < 30*time.Second {
		a := w.last // it answered a moment ago: still loaded
		a.Ms = 0
		w.mu.Unlock()
		return a
	}
	if w.running == nil {
		done := make(chan struct{})
		w.running = done
		go func() {
			a := p.wakeOnce()
			w.mu.Lock()
			w.last, w.lastAt, w.running = a, time.Now(), nil
			w.mu.Unlock()
			close(done)
		}()
	}
	done := w.running
	w.mu.Unlock()
	select {
	case <-done:
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.last
	case <-ctx.Done():
		return wakeAnswer{Error: "gave up waiting"}
	}
}

func (p *hermesProxy) wakeOnce() wakeAnswer {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	base, model, local, err := p.modelServer(ctx)
	if err != nil {
		return wakeAnswer{Error: err.Error()}
	}
	if !local {
		return wakeAnswer{Ready: true, Local: false} // nothing on this PC to wake
	}
	took, err := wakeModel(ctx, &http.Client{Transport: p.client}, base, model)
	if err != nil {
		return wakeAnswer{Local: true, Error: err.Error()}
	}
	p.t.log.Info("model server answered the wake-up", "ms", took.Milliseconds())
	return wakeAnswer{Ready: true, Local: true, Ms: took.Milliseconds()}
}

func (p *hermesProxy) handleWake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p.wake(r.Context()))
}
