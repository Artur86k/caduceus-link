package core

import (
	"bytes"
	"caduceus/internal/voicelang"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdaptiveTurnTiming(t *testing.T) {
	l := listener{opts: ListenOptions{Realtime: true, TurnGapMs: 800}}
	if ms := l.turnFrames() * frameMs; ms != 460 {
		t.Fatal(ms)
	}
	l.hesitation = l.frames(340)
	if ms := l.turnFrames() * frameMs; ms != 640 {
		t.Fatal(ms)
	}
	l.floor = 200
	if ms := l.turnFrames() * frameMs; ms != 800 {
		t.Fatal(ms)
	}
	l.floor = 20
	l.opts.TurnGapMs = 1600
	if ms := l.turnFrames() * frameMs; ms != 1600 {
		t.Fatal(ms)
	}
	l.opts = ListenOptions{TurnGapMs: 800}
	if ms := l.turnFrames() * frameMs; ms != 800 {
		t.Fatal(ms)
	}
}

func TestRealtimeFinalReplacesPreview(t *testing.T) {
	for _, device := range []string{"cuda", "cpu"} {
		t.Run(device, func(t *testing.T) {
			events := make(lockEvents, 32)
			c := New(t.TempDir(), events)
			c.setLocalVoice(true, []string{"en"}, true, nil)
			n := 0
			c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/caduceus/transcribe" || r.URL.Query().Get("realtime") != "1" {
					t.Errorf("unexpected route %s", r.URL)
				}
				data, _ := io.ReadAll(r.Body)
				if (n == 0) != (len(data) == 0) {
					t.Error("wrong preflight order")
				}
				n++
				text := "final answer"
				if device == "cuda" && n == 2 {
					text = "tentative"
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"device":"` + device + `","transcript":"` + text + `"}`))}, nil
			})}
			c.ListenStart(ListenOptions{Realtime: true, TurnGapMs: 800, EchoOff: true})
			defer c.ListenStop()
			l := c.listener
			flush := func() {
				done := make(chan struct{})
				l.queue(func() { close(done) })
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("recognizer blocked")
				}
			}
			feed := func(ms int, v int16) {
				f := make([]int16, frameLen)
				for i := range f {
					f[i] = v
				}
				l.mu.Lock()
				defer l.mu.Unlock()
				for range l.frames(ms) {
					l.frame(f)
				}
			}
			flush()
			feed(400, 10)
			feed(2200, 2400)
			flush()
			feed(520, 10)
			flush()
			var preview, turns []string
			for len(events) > 0 {
				var e struct{ E, Text string }
				if err := json.Unmarshal([]byte(<-events), &e); err != nil {
					t.Fatal(err)
				}
				switch e.E {
				case "preview":
					preview = append(preview, e.Text)
				case "turn":
					turns = append(turns, e.Text)
				}
			}
			if len(turns) != 1 || turns[0] != "final answer" {
				t.Fatal(turns)
			}
			if device == "cuda" && (len(preview) != 1 || preview[0] != "tentative") || device == "cpu" && len(preview) != 0 {
				t.Fatal(preview)
			}
		})
	}
}

func TestRealtimeFirstClause(t *testing.T) {
	r := []rune("Paris, the capital of France")
	if got := cutPoint(r, 0, false, "realtime"); got != 6 {
		t.Fatal(got)
	}
	if got := cutPoint(r, 0, false, "fast"); got != 0 {
		t.Fatal(got)
	}
}

func TestSlowCaptionCancelledBeforeFinal(t *testing.T) {
	c := New(t.TempDir(), nil)
	c.setLocalVoice(true, []string{"en"}, true, nil)
	started := make(chan struct{})
	var n int
	c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		n++
		if n == 2 {
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"device":"cuda","transcript":"yes"}`))}, nil
	})}
	c.ListenStart(ListenOptions{Realtime: true, TurnGapMs: 800, EchoOff: true})
	defer c.ListenStop()
	l := c.listener
	preloaded := make(chan struct{})
	l.queue(func() { close(preloaded) })
	<-preloaded
	tone := make([]int16, frameLen)
	for i := range tone {
		tone[i] = 1800
	}
	l.mu.Lock()
	l.floor = 10
	for range l.frames(2020) {
		l.frame(tone)
	}
	l.mu.Unlock()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("preview not scheduled")
	}
	done := make(chan struct{})
	l.mu.Lock()
	for range l.frames(520) {
		l.frame(make([]int16, frameLen))
	}
	l.queue(func() { close(done) })
	l.mu.Unlock()
	select {
	case <-done:
		if n != 3 {
			t.Fatalf("expected handshake, preview, final, got %d calls", n)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatal("caption delayed final recognition")
	}
}

func TestInlineAudioBoundToReply(t *testing.T) {
	for _, variant := range []string{"valid", "other speaker", "wrong text", "wrong tag", "stopped"} {
		c := New(t.TempDir(), nil)
		sp := &speech{mode: "realtime", locked: map[string]string{"en": "Mira"}, stopped: variant == "stopped"}
		c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
			var in struct {
				Opt voicelang.InlineVoice `json:"inline_voice"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Opt.Tag) != 26 {
				t.Fatal(err)
			}
			a := voicelang.InlineAudio{Text: "Paris.", Voice: "Mira", MP3: bytes.Repeat([]byte{0xff}, 220)}
			switch variant {
			case "other speaker":
				a.Voice = "Other"
			case "wrong text":
				a.Text = "London."
			case "wrong tag":
				in.Opt.Tag = "wrong"
			}
			data, _ := json.Marshal(a)
			stream := "data: {\"choices\":[{\"delta\":{\"content\":\"Paris.\"}}]}\n\n:" + in.Opt.Tag + " " + string(data) + "\n\ndata: [DONE]\n\n"
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(stream))}, nil
		})}
		text, _, err := c.rawStream(context.Background(), sp, "none", "local", json.RawMessage("[]"), func(string, string) {})
		if err != nil || text != "Paris." || (sp.inline != nil) != (variant == "valid") {
			t.Fatal(variant, text, err)
		}
	}
}
