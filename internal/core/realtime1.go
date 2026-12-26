package core

import (
	"caduceus/internal/voicelang"
	"caduceus/internal/voicepcm"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const voicePlaceholder = "[Voice message]"

// A single-use reference keeps recordings out of Kotlin, chat storage and
// diagnostic messages. An old event can never consume a newer recording.
type spokenTurn struct {
	id, language string
	packed       []byte
	needsCaption bool
}

func (c *Core) takeSpokenTurn(id string) *spokenTurn {
	if id == "" {
		return nil
	}
	c.mu.Lock()
	l := c.listener
	c.mu.Unlock()
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || l.pendingAudio == nil || l.pendingAudio.id != id {
		return nil
	}
	turn := l.pendingAudio
	l.pendingAudio = nil
	return turn
}

type voiceMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Only previous turns supply text context. The current question arrives
// exclusively as audio. Bound history independently of the size of the chat.
func voiceHistory(messages []voiceMessage) []voiceMessage {
	history := messages[:len(messages)-1]
	if len(history) > 8 {
		history = history[len(history)-8:]
	}
	out := make([]voiceMessage, 0, len(history))
	for _, m := range history {
		if m.Content == voicePlaceholder || (m.Role != "user" && m.Role != "assistant") {
			continue
		}
		if len(m.Content) > 512 {
			m.Content = strings.ToValidUTF8(m.Content[:512], "")
		}
		out = append(out, m)
	}
	return out
}

func (c *Core) spokenChat(ctx context.Context, sp *speech, turn *spokenTurn, effort, model string, raw json.RawMessage, piece func(string, string)) (string, int, error) {
	var messages []voiceMessage
	if turn == nil || json.Unmarshal(raw, &messages) != nil || len(messages) == 0 || messages[len(messages)-1].Role != "user" {
		return "", 0, errors.New("voice turn expired, please repeat")
	}
	var voices map[string]string
	if sp != nil && sp.mode == "realtime" {
		voices = sp.locked
	}
	payload, _ := json.Marshal(map[string]any{"audio": turn.packed, "history": voiceHistory(messages), "voices": voices})
	resp, err := c.doContext(ctx, http.MethodPost, "/caduceus/realtime1/answer", payload, "application/json")
	if err == nil {
		var a voicelang.InlineAudio
		err = json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&a)
		resp.Body.Close()
		if err == nil && strings.TrimSpace(a.Text) != "" && ctx.Err() == nil {
			if sp != nil && voicelang.ShortReply(a.Text) && a.Voice != "" && a.Voice == voices[voicelang.Narrator(a.Text)] && len(a.MP3) >= 200 && len(a.MP3) <= 128<<10 && a.MP3[0] == 0xff && a.MP3[1]&0xe0 == 0xe0 {
				sp.mu.Lock()
				if !sp.stopped && sp.next == 0 {
					sp.inline = &a
				}
				sp.mu.Unlock()
			}
			piece("message.delta", a.Text)
			return a.Text, 0, nil
		}
	}
	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}
	// The only fallback for audio is local Whisper. The ordinary local
	// text route receives no recording, even when the desktop is offline.
	if turn.needsCaption {
		rec, e := c.recognizeLocal(ctx, voicepcm.Unpack(turn.packed), turn.language, true)
		if e != nil || strings.TrimSpace(rec.Transcript) == "" {
			return "", 0, errors.New("Realtime1-Mini and local recognition unavailable")
		}
		messages[len(messages)-1].Content = rec.Transcript
		raw, _ = json.Marshal(messages)
	}
	c.emit(map[string]any{"t": "voice", "e": "realtime1_fallback"})
	return c.rawStream(ctx, sp, effort, model, raw, piece)
}
