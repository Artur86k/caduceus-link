package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

type voiceTransport func(*http.Request) (*http.Response, error)

func (f voiceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOfflineRecognitionAudio(t *testing.T) {
	c := &Core{}
	c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		data, err := io.ReadAll(r.Body)
		if err != nil || len(data) != 8000 || r.Header.Get("Content-Type") != "audio/x-caduceus-ima16" {
			t.Fatalf("one second of microphone audio: %d bytes, %v", len(data), err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(`{"ok":true,"transcript":"Paris"}`))}, nil
	})}
	if got, err := c.fastTranscript(make([]byte, 32000), ""); err != nil || got != "Paris" {
		t.Fatalf("offline transcript %q, err=%v", got, err)
	}
	if _, err := c.fastTranscript(make([]byte, 3), ""); err == nil {
		t.Fatal("sent truncated microphone frame")
	}
}

func TestLocalVoiceNegotiation(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		c := &Core{}
		c.setLocalVoice(true, []string{"en"}, enabled, nil)
		c.SetVoiceMode("fast")
		c.SetVoiceProfiles(map[string]string{"en": "en_US-Mira-OmniVoice"})
		c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
			var in struct {
				Text, Mode string
				Binary     bool
				Profiles   map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Fatal(err)
			}
			if r.URL.Path != speakLocalPath || in.Text != "Hello" || in.Profiles["en"] != "en_US-Mira-OmniVoice" || in.Binary != enabled || (in.Mode == "fast") != enabled {
				t.Fatalf("request %+v", in)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(`{"none":"language"}`))}, nil
		})}
		if b, err := c.localSpeech("Hello", true, nil, c.voiceMode); err != nil || b != nil {
			t.Fatalf("unavailable voice returned %q, %v", b, err)
		}
	}
}

func TestOfflineRecognitionHandshake(t *testing.T) {
	c := &Core{}
	n := 0
	c.httpc = &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		n++
		if r.Method != "POST" || r.URL.Path != "/caduceus/transcribe" || r.URL.Query().Get("language") != "ru" || r.Header.Get("Content-Type") != "audio/x-caduceus-ima16" {
			t.Fatal("unexpected route")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || len(data) != 0 {
			t.Fatal("audio sent to an unconfirmed receiver")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(`{"ok":false}`))}, nil
	})}
	c.ListenStart(ListenOptions{FastSTT: true, Language: "ru"})
	defer c.ListenStop()
	l := c.listener
	done := make(chan error, 1)
	l.queue(func() { _, err := l.hear(wav(make([]int16, 16000))); done <- err })
	if err := <-done; err == nil || n != 1 {
		t.Fatalf("handshake failure must not send or retry audio, n=%d err=%v", n, err)
	}
}
