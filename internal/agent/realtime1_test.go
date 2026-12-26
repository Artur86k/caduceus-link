package agent

import (
	"bytes"
	"caduceus/internal/voicelang"
	"caduceus/internal/voicepcm"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFishNoBusyUnload(t *testing.T) {
	i := strataVoiceInstance{Status: "ready", Phase: "idle", Model: qwenID}
	i.Metrics.Live.State = "idle"
	if i.canSleep() {
		t.Fatal("missing queue info")
	}
	q := 1
	i.Metrics.Live.Queued = &q
	if i.canSleep() {
		t.Fatal("queued work")
	}
	q = 0
	if !i.canSleep() {
		t.Fatal("idle")
	}
	i.Metrics.Live.State = "generating"
	if i.canSleep() {
		t.Fatal("active")
	}
}
func TestFishLocalOnly(t *testing.T) {
	p := &hermesProxy{}
	req := httptest.NewRequest("POST", "/caduceus/realtime1/answer", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	p.handle(w, req)
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
	req.Header.Set("Origin", "http://example.org")
	w = httptest.NewRecorder()
	p.handle(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
func TestFishLocalAudio(t *testing.T) {
	if os.Getenv("CADUCEUS_TEST_REALTIME1") != "1" {
		t.Skip("requires local model, test clips and idle GPU")
	}
	p := newHermesProxy("", slog.Default())
	defer p.close()
	if p.fish == nil {
		t.Fatal("missing engine")
	}
	names := map[string]string{"en": "en_US-Mira-OmniVoice", "ru": "ru_RU-Mira-OmniVoice"}
	p.voice = newVoiceBox(t.TempDir(), func() VoiceRef { return VoiceRef{On: true, OmniVoices: names} }, slog.Default())
	post := func(path string, data any) []byte {
		b, _ := json.Marshal(data)
		w := httptest.NewRecorder()
		p.handle(w, httptest.NewRequest("POST", "/caduceus/realtime1/"+path, bytes.NewReader(b)))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	post("start", nil)
	p.voice.warm()
	if p.voiceState()["realtime1"] != true {
		t.Fatal("no voice")
	}
	for _, q := range []struct{ name, want string }{
		{"en-city", "paris"}, {"ru-city", "рим"}, {"en-math", "twelve"}, {"ru-math", "семнадцать"}, {"en-color", "yellow"}, {"ru-color", "син"},
	} {
		pcm, err := os.ReadFile(filepath.Join(os.Getenv("CADUCEUS_TEST_CLIPS"), q.name+".pcm"))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		body := post("answer", fishTurn{Audio: voicepcm.Pack(pcm[:len(pcm)/4*4]), Voices: names})
		var got voicelang.InlineAudio
		if err = json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		t.Log(q.name, got.Text, got.Voice, len(got.MP3), time.Since(now))
		if !strings.Contains(strings.ToLower(got.Text), q.want) && !(q.name == "ru-math" && strings.Contains(got.Text, "17")) && !(q.name == "en-math" && strings.Contains(got.Text, "12")) {
			t.Errorf("%s unexpected answer", q.name)
		}
		if voicelang.ShortReply(got.Text) && (got.Voice != names[q.name[:2]] || len(got.MP3) < 200) {
			t.Errorf("%s missing local audio", q.name)
		}
	}
	post("stop", nil)
	if p.fish.cmd != nil {
		t.Fatal("model still running")
	}
}
