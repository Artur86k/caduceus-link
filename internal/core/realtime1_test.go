package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestFishTurnBoundToRecording(t *testing.T) {
	events := make(lockEvents, 64)
	c := New(t.TempDir(), events)
	c.setLocalVoice(true, []string{"en"}, true, nil)
	c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected recognition request %s", r.URL.Path)
		return nil, context.Canceled
	})}
	c.ListenStart(ListenOptions{Realtime: true, Realtime1: true, TurnGapMs: 800, EchoOff: true})
	defer c.ListenStop()
	l := c.listener
	l.mu.Lock()
	for _, part := range []struct {
		n int
		v int16
	}{{20, 10}, {38, 4000}, {42, 10}} {
		for range part.n {
			f := make([]int16, frameLen)
			for k := range f {
				f[k] = part.v
			}
			l.frame(f)
		}
	}
	l.mu.Unlock()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("no direct voice turn")
		case ev := <-events:
			var e struct {
				E, Text string
				ID      string `json:"audio_id"`
			}
			if err := json.Unmarshal([]byte(ev), &e); err != nil {
				t.Fatal(err)
			}
			if e.E != "turn" {
				continue
			}
			if e.Text != voicePlaceholder || e.ID == "" || c.takeSpokenTurn("wrong") != nil {
				t.Fatal(ev)
			}
			turn := c.takeSpokenTurn(e.ID)
			if turn == nil || !turn.needsCaption || len(turn.packed) < 100 || c.takeSpokenTurn(e.ID) != nil {
				t.Fatal("missing or replayed audio")
			}
			return
		}
	}
}
func TestFishDirectOrLocalFallback(t *testing.T) {
	for _, mode := range []string{"direct", "fallback", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			c := New(t.TempDir(), make(lockEvents, 8))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				b, _ := io.ReadAll(r.Body)
				reply := ""
				switch r.URL.Path {
				case "/caduceus/realtime1/answer":
					if strings.Contains(string(b), "WRONG") || !strings.Contains(string(b), "earlier") {
						t.Error("wrong history")
					}
					if mode == "cancel" {
						cancel()
						return nil, context.Canceled
					}
					if mode == "fallback" {
						return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
					}
					reply = `{"text":"Paris"}`
				case "/caduceus/transcribe":
					if mode != "fallback" {
						t.Fatal("unexpected whisper")
					}
					reply = `{"ok":true,"transcript":"capital of France?"}`
				case rawChatPath:
					if mode != "fallback" || strings.Contains(string(b), "WRONG") || !strings.Contains(string(b), "capital of France?") {
						t.Fatal(string(b))
					}
					reply = "data: {\"choices\":[{\"delta\":{\"content\":\"Paris\"}}]}\n\ndata: [DONE]\n\n"
				default:
					t.Fatal(r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})}
			msg := json.RawMessage(`[{"role":"assistant","content":"earlier"},{"role":"user","content":"WRONG"}]`)
			got, _, err := c.spokenChat(ctx, nil, &spokenTurn{needsCaption: true, packed: []byte{1, 2}}, "none", "", msg, func(string, string) {})
			if mode == "cancel" {
				if err == nil || calls != 1 {
					t.Fatal(err, calls)
				}
				return
			}
			if err != nil || got != "Paris" {
				t.Fatal(got, err)
			}
		})
	}
}
