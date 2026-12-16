package e2etest

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"caduceus/internal/core"
)

// spokenBy has the core speak one sentence and reports who got it: "pc" for sound that came from
// the PC (with its first bytes), "phone" for text handed to the phone's own voice.
func spokenBy(t *testing.T, c *core.Core, text string) (who, sound string) {
	t.Helper()
	if err := c.SpeakStart(); err != nil {
		t.Fatal(err)
	}
	c.SpeakText(text)
	c.SpeakDone()
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
		b, ok := c.NextAudio(100 * time.Millisecond)
		if !ok || len(b) < 5 || b[0] != 0 || b[4] != 0 {
			continue
		}
		switch string(b[1:4]) {
		case "say":
			return "phone", string(b[5:])
		case "mp3", "pkd":
			return "pc", string(b[5:min(len(b), 40)])
		}
	}
	t.Fatalf("%q was not spoken at all", text)
	return "", ""
}

// Hermes's voice is a service on the internet unless it was set up otherwise. No text goes to it
// for the sake of a voice until the user allowed that.
func TestSpeechStaysOffTheInternetUnasked(t *testing.T) {
	t.Run("no voice on the PC", func(t *testing.T) {
		f := newFakeHermes(t)
		c, _, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
		waitState(t, c, core.StateOnline)
		if who, _ := spokenBy(t, c, "Hello there, how are you today?"); who != "phone" {
			t.Errorf("without leave: spoken by %s, want the phone", who)
		}
		if n := f.hermesSpoke(); n != 0 {
			t.Fatalf("Hermes's voice was asked %d times without leave", n)
		}
		c.SetOnlineVoice(true)
		if who, sound := spokenBy(t, c, "Hello there, how are you today?"); who != "pc" || !strings.HasPrefix(sound, "AUDIO:") {
			t.Errorf("with leave: spoken by %s %q, want Hermes's voice", who, sound)
		}
	})
	t.Run("a voice on the PC", func(t *testing.T) {
		f := newFakeHermes(t)
		f.localVoice = true
		c, _, _ := startCore(t, strings.TrimPrefix(f.srv.URL, "http://"))
		waitState(t, c, core.StateOnline)
		if on, languages := c.LocalVoice(); !on || len(languages) != 1 {
			t.Fatalf("the local voice: %v %v", on, languages)
		}
		c.SetVoiceProfiles(map[string]string{"en": "en_US-Mira-OmniVoice"})
		if _, sound := spokenBy(t, c, "How are you today?"); !strings.HasPrefix(sound, "LOCAL:en_US-Mira-OmniVoice") {
			t.Fatalf("missing phone speaker in streamed reply: %q", sound)
		}
		c.SetVoiceProfiles(nil)
		if _, sound := spokenBy(t, c, "Welcome back to the chat."); !strings.HasPrefix(sound, "LOCAL:Welcome") {
			t.Fatalf("did not return to desktop default: %q", sound)
		}
		if who, sound := spokenBy(t, c, "Hello there, how are you today?"); who != "pc" || !bytes.HasPrefix([]byte(sound), []byte("LOCAL:")) {
			t.Errorf("English: spoken by %s %q, want the voice of the PC", who, sound)
		}
		// The PC has no voice for Russian: the phone reads it, and Hermes's voice is left alone.
		if who, _ := spokenBy(t, c, "Привет, как у тебя сегодня дела?"); who != "phone" {
			t.Errorf("Russian without leave: spoken by %s, want the phone", who)
		}
		if n := f.hermesSpoke(); n != 0 {
			t.Fatalf("Hermes's voice was asked %d times without leave", n)
		}
		c.SetOnlineVoice(true)
		if who, sound := spokenBy(t, c, "Привет, как у тебя сегодня дела?"); who != "pc" || !strings.HasPrefix(sound, "AUDIO:") {
			t.Errorf("Russian with leave: spoken by %s %q, want Hermes's voice", who, sound)
		}
		if who, sound := spokenBy(t, c, "Hello again, my friend."); who != "pc" || !strings.HasPrefix(sound, "LOCAL:") {
			t.Errorf("English with leave: spoken by %s %q, want the voice of the PC still", who, sound)
		}
	})
}
