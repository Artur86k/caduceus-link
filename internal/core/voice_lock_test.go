package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockEvents chan string

func (e lockEvents) Event(msg string) { e <- msg }

func TestVoiceLockStream(t *testing.T) {
	for _, fail := range []bool{false, true} {
		events := make(lockEvents, 12)
		c := New(t.TempDir(), events)
		c.SetOnlineVoice(true)
		c.SetVoiceLock(true)
		c.setLocalVoice(true, []string{"en", "ru"}, true, map[string]string{"en": "en_US-Mira-OmniVoice", "ru": "ru_RU-Mira-OmniVoice"})
		c.SetVoiceProfiles(map[string]string{"en": "en_US-Tess-OmniVoice"})
		s := &speech{c: c, locked: c.lockedVoices(), mode: "fast", done: true}
		s.cond = sync.NewCond(&s.mu)
		c.speech = s
		for _, text := range []string{"A small boat drifted slowly", "repeat a short passage they've provided.", "Спокойной ночи."} {
			s.add(text)
		}
		c.SetVoiceProfiles(map[string]string{"en": "en_US-Sofia-OmniVoice"})
		calls := 0
		c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			var req struct {
				Preview, Mode string
				Binary        bool
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || r.URL.Path != speakLocalPath || req.Preview != "en_US-Tess-OmniVoice" || req.Mode != "fast" || !req.Binary {
				t.Errorf("wrong voice route %s %+v, %v", r.URL.Path, req, err)
			}
			data := append([]byte{0xff, 0xf3}, make([]byte, 200)...)
			if fail && calls == 2 {
				data = []byte(`{"none":"failed"}`)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
		})}
		go s.maker()
		go s.feeder()
		want, n := "end", 3
		if fail {
			want, n = "locked_error", 2
		}
	selectEvent:
		for {
			select {
			case event := <-events:
				if strings.Contains(event, `"e":"start"`) {
					continue
				}
				if !strings.Contains(event, `"e":"`+want+`"`) {
					t.Fatalf("unexpected event %s", event)
				}
				break selectEvent
			case <-time.After(3 * time.Second):
				t.Fatal("stream did not finish")
			}
		}
		if calls != n {
			t.Fatal("synthesis continued after failure", calls)
		}
		for _, b := range c.audio.chunks {
			if marked(b, sayMark) {
				t.Fatal("switched to phone TTS")
			}
		}
	}
}

func TestVoiceLockNoFallback(t *testing.T) {
	c := New(t.TempDir(), nil)
	c.SetVoiceLock(true)
	c.SetOnlineVoice(true)
	c.setLocalVoice(true, []string{"ru"}, true, map[string]string{"ru": "ru_RU-Mira-OmniVoice"})
	c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected fallback %s", r.URL.Path)
		return nil, nil
	})}
	if _, err := c.Speak("I felt cold.", t.TempDir()+"/test"); err != ErrNoVoice {
		t.Fatalf("missing locked voice: %v", err)
	}
	c.SetSpeakOnPhone(true)
	if c.lockedVoices() != nil {
		t.Fatal("explicit phone TTS should win")
	}
	c.SetSpeakOnPhone(false)
	c.SetVoiceLock(false)
	if c.lockedVoices() != nil {
		t.Fatal("lock still active")
	}
}
