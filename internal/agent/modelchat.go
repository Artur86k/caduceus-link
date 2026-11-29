package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// Talking to the language model directly.
//
// Hermes puts a great deal around the model: its instructions, its tools, its notes about the
// user, the skills it has learned. Sometimes the user wants none of that, only the model. For
// such a chat the phone sends the conversation to ModelChatPath, which the agent answers itself.
// The agent looks up which model server Hermes uses and, only if that server is on this PC,
// passes the conversation to it and streams the answer back. Hermes never sees the chat and
// nothing about it is stored on the PC.
//
// The phone can reach this one request of that one server, and nothing else on the PC.

// ModelChatPath is the request the phone sends. It never reaches Hermes.
const ModelChatPath = "/caduceus/model/chat"

// errNoLocalModel is returned when Hermes uses a model that does not run on this PC.
var errNoLocalModel = errors.New("the model Hermes uses does not run on this PC, so it cannot be talked to directly")

// modelServer finds out from the settings of Hermes where its model is served.
func (p *hermesProxy) modelServer(ctx context.Context) (base, model string, local bool, err error) {
	ticket, origin, err := p.t.ticket("native-http")
	if err != nil {
		return "", "", false, errors.New("Hermes is not reachable on the PC")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, origin.String()+"/api/config", nil)
	req.Header.Set(ticketHeader, ticket)
	resp, err := p.client.RoundTrip(req)
	if err != nil {
		p.t.reset()
		return "", "", false, errors.New("Hermes did not answer on the PC")
	}
	config, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	base, model, local = modelEndpoint(config)
	return base, model, local, nil
}

// thinkingLevels are the ways the phone may ask the model to think. Anything else is left out.
var thinkingLevels = map[string]bool{"none": true, "minimal": true, "low": true, "medium": true, "high": true}

// modelChatBody turns what the phone sent into the request for the model server. Only the
// conversation and a few harmless settings are taken over; the model is always the one Hermes uses.
func modelChatBody(fromPhone []byte, model string) ([]byte, error) {
	var in struct {
		Messages    json.RawMessage `json:"messages"`
		MaxTokens   *int            `json:"max_tokens"`
		Temperature *float64        `json:"temperature"`
		Effort      string          `json:"reasoning_effort"`
	}
	if err := json.Unmarshal(fromPhone, &in); err != nil {
		return nil, errors.New("the request is not valid JSON")
	}
	var list []json.RawMessage
	if json.Unmarshal(in.Messages, &list) != nil || len(list) == 0 {
		return nil, errors.New("the request has no messages")
	}
	out := map[string]any{"model": model, "messages": in.Messages, "stream": true}
	if in.MaxTokens != nil && *in.MaxTokens > 0 {
		out["max_tokens"] = *in.MaxTokens
	}
	if in.Temperature != nil {
		out["temperature"] = *in.Temperature
	}
	if thinkingLevels[in.Effort] {
		out["reasoning_effort"] = in.Effort
	}
	return json.Marshal(out)
}

func (p *hermesProxy) handleModelChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	fromPhone, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, "the request could not be read", http.StatusBadRequest)
		return
	}
	look, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	base, model, local, err := p.modelServer(look)
	cancel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if !local {
		http.Error(w, errNoLocalModel.Error(), http.StatusConflict)
		return
	}
	body, err := modelChatBody(fromPhone, model)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The request lives as long as the phone listens: when the user stops the answer, the phone
	// hangs up, and the model server stops writing.
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := p.client.RoundTrip(req)
	if err != nil {
		http.Error(w, "the model server did not answer", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 8192)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush() // every word goes out as it arrives
			}
		}
		if err != nil {
			return
		}
	}
}
