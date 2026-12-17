package agent

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSpeakerProfiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CADUCEUS_OMNIVOICE", root)
	for _, file := range []string{".venv-omni-gpu/Scripts/python.exe", "omni-voices/en_US-Mira-OmniVoice.wav", "omni-voices/en_US-Mira-OmniVoice.txt", "omni-voices/en_US-Noah-OmniVoice.wav", "omni-voices/en_US-Noah-OmniVoice.txt", "omni-voices/fr_FR-Incomplete-OmniVoice.wav"} {
		p := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, names := VoicesInstalled(root)
	if len(names) != 2 || names[0] != "en_US-Mira-OmniVoice" {
		t.Fatal(names)
	}
	s := NewStore(root)
	if err := s.write(Config{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"en_US-lessac-medium", names[1]} {
		if err := SetVoice(s, nil, "en", n); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.Load()
	if err != nil || c.Voice.Selected("en", names) != names[1] || c.Voice.Voices["en"] != "en_US-lessac-medium" {
		t.Fatal(c.Voice, err)
	}
	override := phoneVoices(c.Voice, map[string]string{"en": names[0], "ru": names[0]}, names)
	if override["en"] != names[0] || override["ru"] != "" || c.Voice.OmniVoices["en"] != names[1] {
		t.Fatal("phone selection must be scoped to its language and leave desktop settings unchanged")
	}
	if phoneVoices(c.Voice, map[string]string{"en": "missing"}, names)["en"] != names[1] {
		t.Fatal("missing phone profile should fall back to the PC choice")
	}
	box := newVoiceBox(root, func() VoiceRef { return VoiceRef{On: true} }, nil)
	catalog := (&hermesProxy{voice: box}).voiceState()
	if len(catalog["profiles"].(map[string][]string)["en"]) != 2 {
		t.Fatal(catalog)
	}
	if _, _, _, err := box.sayWithProfiles("hello", nil, "unknown", ""); err != errNotLocal {
		t.Fatal(err)
	}
	for _, text := range []string{"I can help with that.", "What would you like to do next?"} {
		parts, _ := plan(text, "en", func(lang string) string { return pick(lang, c.Voice, names) })
		if len(parts) != 1 || parts[0].Voice != names[1] {
			t.Fatal(parts)
		}
	}
}

func TestOmniVoiceGPU(t *testing.T) {
	if os.Getenv("CADUCEUS_OMNIVOICE") == "" {
		t.Skip("requires local CUDA installation")
	}
	v := newVoiceBox(t.TempDir(), func() VoiceRef { return VoiceRef{On: true} }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer v.stop()
	v.warm()
	if v.proc == nil {
		t.Fatal("voice did not warm up")
	}
	// A short final sentence can decode to silence at eight steps. The
	// worker must retry the same speaker and stay ready for the next turn.
	_, names := VoicesInstalled(v.dir)
	ru := pick("ru", VoiceRef{}, names)
	if _, audio, _, err := v.sayWithProfiles("Спокойной ночи.", nil, ru, "fast"); err != nil || len(audio) < 1000 {
		t.Errorf("short Fast ending: %d bytes, %v", len(audio), err)
	}
	for _, q := range []struct{ lang, text string }{
		{"ru", "Да, я здесь. Чем могу помочь?"},
		{"en", "Yes, I can help you with that."},
		{"uk", "Привіт! Як твої справи?"},
		{"fr", "Bonjour, je suis ici pour vous aider."},
		{"de", "Hallo, wie kann ich dir heute helfen?"},
		{"es", "¡Hola! ¿Cómo te puedo ayudar?"},
		{"zh", "你好！今天有什么可以帮你的吗？"},
	} {
		start := time.Now()
		name, a, mime, err := v.say(q.text)
		t.Log(q.lang, name, len(a), mime, time.Since(start))
		if err != nil || VoiceLanguage(name) != q.lang || len(a) < 1000 {
			t.Errorf("%s voice failed: %v", q.lang, err)
		}
	}
}
