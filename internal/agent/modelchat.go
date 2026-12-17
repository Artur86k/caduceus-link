package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"caduceus/internal/voicelang"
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
// The phone may name the model it wants: the one its user picked in the app. It is taken when
// Hermes has it in its settings as a model on this PC, and never otherwise, so the phone still
// reaches nothing but the model servers Hermes knows on this PC.
//
// When no such model is named and the model Hermes uses by default is one in the cloud, the chat
// still never goes there: the agent then takes a model server on this PC that Hermes has in its
// settings, the first one that answers. Only when there is none is the chat refused.
//
// The phone can reach this one request of that one server, and nothing else on the PC.

// ModelChatPath is the request the phone sends. It never reaches Hermes.
const ModelChatPath = "/caduceus/model/chat"

// errNoLocalModel is returned when Hermes knows no model that runs on this PC.
var errNoLocalModel = errors.New("Hermes has no model in its settings that runs on this PC or in the network at home, so there is no model to talk to directly")

// errNoLocalAnswer is returned when Hermes knows model servers on this PC, but none of them is running.
var errNoLocalAnswer = errors.New("no model server on this PC or in the network at home answers, so there is no model to talk to directly. Start the model server")

// hermesConfig fetches the settings of Hermes.
func (p *hermesProxy) hermesConfig(ctx context.Context) ([]byte, error) {
	return p.profileConfig(ctx, "")
}

// serverAnswers reports whether a model server is running: it is asked for its list of models.
func serverAnswers(ctx context.Context, rt http.RoundTripper, base string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return false
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	return resp.StatusCode/100 == 2
}

// directModel picks the model for a chat with the model alone. want is the model picked on the
// phone, or "": it is taken when Hermes has it in its settings as a model on this PC. It is not
// asked first whether its server runs: when the user picked a model, no other one answers in its
// place. Without it, the model is the one Hermes uses when that runs on this PC, and otherwise
// the first model server on this PC in the settings of Hermes that answers. fallback is true in
// that last case. A model in the cloud is never picked.
func directModel(ctx context.Context, rt http.RoundTripper, config []byte, want string) (base, model string, fallback bool, err error) {
	base, model, local := modelEndpoint(config)
	if want = strings.TrimSpace(want); want != "" && !(local && want == model) {
		for _, s := range localServers(config) {
			if s.model == want {
				return s.base, s.model, false, nil
			}
		}
	}
	if local {
		return base, model, false, nil
	}
	servers := localServers(config)
	if len(servers) == 0 {
		return "", "", false, errNoLocalModel
	}
	asked := map[string]bool{}
	for _, s := range servers {
		if asked[s.base] { // a server is asked once, for its usual model
			continue
		}
		asked[s.base] = true
		if serverAnswers(ctx, rt, s.base) {
			return s.base, s.model, true, nil
		}
	}
	return "", "", false, errNoLocalAnswer
}

// thinkingLevels are the ways the phone may ask the model to think. Anything else is left out.
var thinkingLevels = map[string]bool{"none": true, "minimal": true, "low": true, "medium": true, "high": true}

// modelChatBody turns what the phone sent into the request for the model server. Only the
// conversation and a few harmless settings are taken over; the model is the one directModel chose.
//
// With usage the model server is asked to end its answer with the number of tokens it wrote,
// which the app turns into a speed.
func modelChatBody(fromPhone []byte, model string, usage bool) ([]byte, error) {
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
	if usage {
		out["stream_options"] = map[string]any{"include_usage": true}
	}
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
	config, err := p.hermesConfig(look)
	if err != nil {
		cancel()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var picked struct {
		Model  string                 `json:"model"` // the model picked in the app, if any
		Speech *voicelang.InlineVoice `json:"inline_voice"`
	}
	json.Unmarshal(fromPhone, &picked)
	base, model, fallback, err := directModel(look, p.client, config, picked.Model)
	cancel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if fallback {
		p.t.log.Info("chat with the model alone: the model of Hermes is not on this PC, a local one is used", "model", model)
	}
	body, err := modelChatBody(fromPhone, model, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The request lives as long as the phone listens: when the user stops the answer, the phone
	// hangs up, and the model server stops writing.
	ask := func(body []byte) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		return p.client.RoundTrip(req)
	}
	resp, err := ask(body)
	if err == nil && resp.StatusCode == http.StatusBadRequest {
		// A server that does not know the request for the token count may refuse the whole
		// question over it. Asked once more without, it answers; the app then shows no speed.
		if plain, perr := modelChatBody(fromPhone, model, false); perr == nil {
			resp.Body.Close()
			resp, err = ask(plain)
		}
	}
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
	if opt := picked.Speech; opt != nil && p.voice != nil && resp.StatusCode == 200 && len(opt.Tag) == 26 && !strings.ContainsAny(opt.Tag, " \r\n") {
		streamShortReply(w, resp.Body, *opt, func(text, voice string) []byte {
			if r.Context().Err() != nil {
				return nil
			}
			_, data, mime, err := p.voice.sayWithProfiles(text, nil, voice, "realtime")
			if err != nil || mime != "audio/mpeg" {
				return nil
			}
			return data
		})
		return
	}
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

// Pass text through immediately. For short answers only, insert one SSE
// comment before DONE so the phone need not send the same text back to the PC.
func streamShortReply(w http.ResponseWriter, src io.Reader, opt voicelang.InlineVoice, speak func(string, string) []byte) {
	rd := bufio.NewReaderSize(src, 65536)
	var reply strings.Builder
	flusher, _ := w.(http.Flusher)
	eligible := true
	for {
		line, err := rd.ReadSlice('\n')
		if err != nil {
			eligible = false
		}
		if eligible && bytes.HasPrefix(line, []byte("data:")) {
			data := bytes.TrimSpace(line[5:])
			if bytes.Equal(data, []byte("[DONE]")) {
				eligible = false
				text := strings.TrimSpace(reply.String())
				id := opt.Voices[voicelang.Narrator(text)]
				if id != "" && voicelang.ShortReply(text) {
					if audio := speak(text, id); len(audio) >= 200 && len(audio) <= 128<<10 {
						payload, _ := json.Marshal(voicelang.InlineAudio{Voice: id, Text: text, MP3: audio})
						if _, e := w.Write(append(append([]byte(":"+opt.Tag+" "), payload...), '\n', '\n')); e != nil {
							return
						}
					}
				}
			} else {
				var part struct {
					Choices []struct {
						Delta struct {
							Content string `json:"content"`
						} `json:"delta"`
					} `json:"choices"`
				}
				if json.Unmarshal(data, &part) != nil {
					eligible = false
				}
				for _, c := range part.Choices {
					reply.WriteString(c.Delta.Content)
				}
				if reply.Len() > 168 || reply.Len() > 0 && !voicelang.ShortReply(reply.String()) {
					eligible = false
				}
			}
		}
		if len(line) > 0 {
			if _, e := w.Write(line); e != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil && err != bufio.ErrBufferFull {
			return
		}
	}
}
