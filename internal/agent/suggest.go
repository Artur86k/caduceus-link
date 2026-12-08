package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Messages the user might send next.
//
// When an answer is complete, the app may ask for a few short messages its user could send next,
// and offers them above the place where messages are typed. The phone sends the user's last
// message and the answer to SuggestPath, which the agent answers itself: it asks the language
// model for the messages, in a short request of its own. Hermes is not asked and never sees it,
// so nothing is added to the chat.
//
// Only the model that wrote the answer is asked, and only when it runs on this PC. An answer
// written by a model in the cloud gets no suggestions: nothing of the chat is sent anywhere for
// them, and no model is loaded on the PC for their sake.

// SuggestPath is the request the phone sends. It never reaches Hermes.
const SuggestPath = "/caduceus/model/suggest"

const (
	suggestMost    = 4                // suggestions in one answer, at most
	suggestUser    = 1500             // letters of the user's message that are passed on
	suggestHead    = 1000             // letters of the answer's beginning
	suggestTail    = 2000             // and of its end, which says most about what comes next
	suggestLine    = 90               // a longer line is no short message
	suggestWait    = 30 * time.Second // the model may be busy with a request of somebody else
	suggestPerLine = 40               // tokens the model may write for one suggestion
)

// suggestRules tells the model what to write. %d is the number of messages.
const suggestRules = `You suggest what the user of a chat with an AI assistant might write next. You are given the user's last message and the assistant's answer. Write %d short messages the user might send next.

Rules:
- Write each one as the user would type it, addressed to the assistant.
- One per line, at most 8 words each.
- No numbers, bullets or quotation marks.
- Write in the language of the user's message.
- If the answer ends with a question to the user, the suggestions are possible replies to it.
- Write nothing else.`

// suggestAsk is what the phone sends.
type suggestAsk struct {
	Model  string `json:"model"`  // the model the chat runs on, as Hermes names it
	Direct bool   `json:"direct"` // the chat goes to the model alone, past Hermes
	User   string `json:"user"`   // the user's last message
	Answer string `json:"answer"` // the answer to it
	Count  int    `json:"count"`  // how many suggestions are wanted
}

// suggestAnswer is what the phone is told.
type suggestAnswer struct {
	Suggestions []string `json:"suggestions"`
	Local       bool     `json:"local"` // the chat's model runs on this PC, so it was asked
}

// suggestTarget finds the model that wrote the answer. ok is false when that model does not run
// on this PC, or when the phone did not say which one it is: then nobody is asked.
func suggestTarget(ctx context.Context, rt http.RoundTripper, config []byte, ask suggestAsk) (base, model string, ok bool) {
	if ask.Direct {
		b, m, _, err := directModel(ctx, rt, config, ask.Model)
		return b, m, err == nil
	}
	if ask.Model == "" {
		return "", "", false
	}
	base, model, local := modelEndpoint(config)
	if local && model == ask.Model {
		return base, model, true
	}
	for _, s := range localServers(config) {
		if s.model == ask.Model {
			return s.base, s.model, true
		}
	}
	return "", "", false
}

// clip shortens a text to its first head and last tail letters.
func clip(s string, head, tail int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= head+tail {
		return string(r)
	}
	if head == 0 {
		return "[...] " + string(r[len(r)-tail:])
	}
	if tail == 0 {
		return string(r[:head]) + " [...]"
	}
	return string(r[:head]) + "\n[...]\n" + string(r[len(r)-tail:])
}

// suggestBody is the request for the model server. The model is asked not to think it over:
// the suggestions are wanted at once, and they are a small thing.
func suggestBody(model string, ask suggestAsk, count int) []byte {
	body, _ := json.Marshal(map[string]any{
		"model":            model,
		"stream":           true,
		"max_tokens":       suggestPerLine * count,
		"reasoning_effort": "none",
		"messages": []map[string]string{
			{"role": "system", "content": fmt.Sprintf(suggestRules, count)},
			{"role": "user", "content": "The user's message:\n" + clip(ask.User, suggestUser, 0) +
				"\n\nThe assistant's answer:\n" + clip(ask.Answer, suggestHead, suggestTail)},
		},
	})
	return body
}

var (
	suggestMark   = regexp.MustCompile(`^(?:[-*•–—]+|\d{1,2}[.):])\s*`)
	suggestLabel  = regexp.MustCompile(`(?i)^suggestions?\b:?\s*`)
	suggestThinks = regexp.MustCompile(`(?s)<think>.*?(?:</think>|$)`)
)

// suggestLines takes the suggestions out of what the model wrote: one to a line. Models add
// numbers, quotation marks or a heading now and then, however clearly they are asked not to.
func suggestLines(text string, count int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(suggestThinks.ReplaceAllString(text, ""), "\n") {
		line = strings.TrimSpace(line)
		line = suggestMark.ReplaceAllString(line, "")
		line = strings.Trim(line, "\"'`«»“”„ ")
		line = strings.TrimSpace(strings.Trim(suggestLabel.ReplaceAllString(line, ""), "*"))
		if line == "" || strings.HasSuffix(line, ":") || len([]rune(line)) > suggestLine {
			continue
		}
		if key := strings.ToLower(line); !seen[key] {
			seen[key] = true
			out = append(out, line)
		}
		if len(out) == count {
			break
		}
	}
	return out
}

// streamedText reads an answer that a model server sends piece by piece, and returns the whole of it.
func streamedText(body io.Reader) string {
	var full strings.Builder
	rd := bufio.NewReaderSize(io.LimitReader(body, 1<<20), 1<<16)
	for {
		line, err := rd.ReadString('\n')
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(data)), &chunk) == nil {
				for _, ch := range chunk.Choices {
					full.WriteString(ch.Delta.Content)
				}
			}
		}
		if err != nil {
			return full.String()
		}
	}
}

func (p *hermesProxy) handleSuggest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var ask suggestAsk
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || json.Unmarshal(b, &ask) != nil {
		http.Error(w, "the request is not valid JSON", http.StatusBadRequest)
		return
	}
	ask.Model = strings.TrimSpace(ask.Model)
	if strings.TrimSpace(ask.Answer) == "" {
		http.Error(w, "the request has no answer to go by", http.StatusBadRequest)
		return
	}
	count := ask.Count
	if count < 1 {
		count = 3
	}
	if count > suggestMost {
		count = suggestMost
	}
	// The request lives as long as the phone listens: when the user sends a message of their own
	// meanwhile, the phone hangs up and the model is free for it at once.
	ctx, cancel := context.WithTimeout(r.Context(), suggestWait)
	defer cancel()
	config, err := p.hermesConfig(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	answer := suggestAnswer{Suggestions: []string{}}
	base, model, ok := suggestTarget(ctx, p.client, config, ask)
	if ok {
		answer.Local = true
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(suggestBody(model, ask, count)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		resp, err := p.client.RoundTrip(req)
		if err != nil {
			http.Error(w, "the model server did not answer", http.StatusBadGateway)
			return
		}
		if resp.StatusCode/100 != 2 {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
			resp.Body.Close()
			http.Error(w, "the model server answered "+resp.Status, http.StatusBadGateway)
			return
		}
		answer.Suggestions = suggestLines(streamedText(resp.Body), count)
		resp.Body.Close()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(answer)
}
