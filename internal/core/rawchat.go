package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"caduceus/internal/voicelang"
)

// A chat with the language model alone, without Hermes around it.
//
// The app keeps such a chat itself and sends the whole conversation each time. The PC agent
// passes it to the model server and streams the answer back. So that the app can show the answer
// with the code it already has, the answer is reported in the same events as an answer of Hermes:
//
//	{"t":"event","e":{"type":"message.start","session_id":S,"admission_id":RUN,"payload":{}}}
//	{"t":"event","e":{"type":"reasoning.delta", ... "payload":{"text":"..."}}}
//	{"t":"event","e":{"type":"message.delta", ... "payload":{"text":"..."}}}
//	{"t":"event","e":{"type":"message.complete", ... "payload":{"text":"the whole answer","error":"","interrupted":false}}}

const rawChatPath = "/caduceus/model/chat"

// RawChat sends a conversation to the model and reports the answer in events. It returns at once.
// session is the app's own name for the chat and run names this one answer; both come back in
// every event. A chat has one answer at a time: asking again stops the one that is running.
// effort says how hard the model is to think ("none", "low", "medium", "high"); "" leaves it to the model.
// model is the model picked in the app, or "": the PC takes it when it runs there, and chooses itself otherwise.
func (c *Core) RawChat(session, run, effort, model string, messages json.RawMessage) {
	c.RawAudioChat(session, run, effort, model, messages, "")
}

func (c *Core) RawAudioChat(session, run, effort, model string, messages json.RawMessage, audioID string) {
	turn := c.takeSpokenTurn(audioID)
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	if c.raw == nil {
		c.raw = map[string]context.CancelFunc{}
	}
	if old := c.raw[session]; old != nil {
		old()
	}
	c.raw[session] = cancel
	sp := c.speech
	c.mu.Unlock()

	event := func(kind string, payload map[string]any) {
		c.emit(map[string]any{"t": "event", "e": map[string]any{
			"type": kind, "session_id": session, "admission_id": run, "payload": payload,
		}})
	}
	go func() {
		defer cancel()
		event("message.start", map[string]any{})
		piece := func(kind, piece string) { event(kind, map[string]any{"text": piece}) }
		var text string
		var tokens int
		var err error
		if audioID != "" {
			text, tokens, err = c.spokenChat(ctx, sp, turn, effort, model, messages, piece)
		} else {
			text, tokens, err = c.rawStream(ctx, sp, effort, model, messages, piece)
		}
		stopped := ctx.Err() != nil
		payload := map[string]any{"text": text, "interrupted": stopped}
		if tokens > 0 {
			payload["turn_tokens"] = tokens // what the model server counted for this answer
		}
		if err != nil && !stopped {
			payload["error"] = err.Error()
		}
		event("message.complete", payload)
	}()
}

// RawStop stops the answer that is being written for a chat, if any.
func (c *Core) RawStop(session string) {
	c.mu.Lock()
	cancel := c.raw[session]
	delete(c.raw, session)
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// rawStream does one request and calls piece for every bit of the answer as it arrives:
// "message.delta" for the answer itself, "reasoning.delta" for the model's thinking.
// It returns the answer and the number of tokens the model server says it wrote, 0 when it does not say.
func (c *Core) rawStream(ctx context.Context, sp *speech, effort, model string, messages json.RawMessage, piece func(kind, text string)) (string, int, error) {
	ask := map[string]any{"messages": messages}
	tag := ""
	if sp != nil && sp.mode == "realtime" && len(sp.locked) > 0 {
		tag = rand.Text()[:26]
		ask["inline_voice"] = voicelang.InlineVoice{Tag: tag, Voices: sp.locked}
	}
	if model != "" {
		ask["model"] = model
	}
	if effort != "" {
		ask["reasoning_effort"] = effort
	}
	body, _ := json.Marshal(ask)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+Service+rawChatPath, bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpc.Do(req)
	if err != nil {
		return "", 0, errors.New("the PC did not answer: " + plainHTTP(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		why := strings.TrimSpace(string(b))
		if resp.StatusCode == http.StatusNotFound {
			why = "Caduceus Link Desktop on the PC is too old for chats with the model alone. Update it."
		}
		if why == "" {
			why = resp.Status
		}
		return "", 0, errors.New(why)
	}
	var full strings.Builder
	tokens := 0
	thought := false // the model's thinking came along in the stream
	rd := bufio.NewReaderSize(resp.Body, 1<<16)
	for {
		line, err := rd.ReadString('\n')
		if tag != "" && len(line) < 180<<10 && strings.HasPrefix(line, ":"+tag+" ") {
			var a voicelang.InlineAudio
			if json.Unmarshal([]byte(line[len(tag)+2:]), &a) == nil && a.Text == strings.TrimSpace(full.String()) &&
				voicelang.ShortReply(a.Text) && a.Voice != "" && a.Voice == sp.locked[voicelang.Narrator(a.Text)] &&
				len(a.MP3) >= 200 && a.MP3[0] == 0xff && a.MP3[1]&0xe0 == 0xe0 {
				sp.mu.Lock()
				if !sp.stopped && sp.next == 0 {
					sp.inline = &a
				}
				sp.mu.Unlock()
			}
		}
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
			data = strings.TrimSpace(data)
			if data == "[DONE]" {
				return full.String(), tokens, nil
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content   string `json:"content"`
						Reasoning string `json:"reasoning_content"`
						Thinking  string `json:"reasoning"`
					} `json:"delta"`
				} `json:"choices"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Usage *struct {
					Written int `json:"completion_tokens"`
					Details struct {
						Thinking int `json:"reasoning_tokens"`
					} `json:"completion_tokens_details"`
				} `json:"usage"`
			}
			if json.Unmarshal([]byte(data), &chunk) == nil {
				if chunk.Error != nil && chunk.Error.Message != "" {
					return full.String(), tokens, errors.New(chunk.Error.Message)
				}
				if chunk.Usage != nil && chunk.Usage.Written > 0 {
					tokens = chunk.Usage.Written
					// Thinking the server kept to itself was written before the first piece came:
					// it is not part of what the app saw being written.
					if !thought && chunk.Usage.Details.Thinking > 0 && chunk.Usage.Details.Thinking < tokens {
						tokens -= chunk.Usage.Details.Thinking
					}
				}
				for _, ch := range chunk.Choices {
					if t := ch.Delta.Reasoning + ch.Delta.Thinking; t != "" {
						thought = true
						piece("reasoning.delta", t)
					}
					if ch.Delta.Content != "" {
						full.WriteString(ch.Delta.Content)
						piece("message.delta", ch.Delta.Content)
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return full.String(), tokens, nil
			}
			return full.String(), tokens, errors.New("the answer broke off")
		}
	}
}
