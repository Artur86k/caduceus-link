package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"caduceus/internal/voicelang"
)

func TestLanguageOfText(t *testing.T) {
	for text, want := range map[string]string{
		"Столица Франции — Париж.":                                         "ru",
		"The capital of France is Paris.":                                  "en",
		"Сегодня я читал про Python и Linux.":                              "ru",
		"Привіт! Як справи? Це їжак.":                                      "uk",
		"42, 17:30 — 100%":                                                 "",
		"Paris":                                                            "", // a name: no hint
		"法国的首都是巴黎。":                                                        "zh",
		"フランスの首都はパリです。":                                                    "ja",
		"I had a coffee at the café.":                                      "en",
		"Die Hauptstadt von Frankreich ist Paris.":                         "de",
		"Die Straße führt über die Brücke nach Köln, schön für Fußgänger.": "de",
		"La capital de Francia es París. Hoy hace muy buen tiempo.":        "es",
		"La capitale de la France est Paris. Il fait très beau.":           "fr",
		"La capitale della Francia è Parigi. Oggi il tempo è molto bello.": "it",
		"A capital da França é Paris. Hoje o tempo está muito bom.":        "pt",
		"Hyvää huomenta, tänään sää näyttää hyvältä.":                      "?",
	} {
		if got := voicelang.Detect(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestVoiceIsChosenByLanguage(t *testing.T) {
	names := []string{"en_US-lessac-medium", "ru_RU-denis-medium", "ru_RU-irina-medium"}
	v := newVoiceBox("", func() VoiceRef { return VoiceRef{} }, nil)
	ref := VoiceRef{On: true, Voices: map[string]string{"ru": "ru_RU-irina-medium"}}
	ru, en := "ru_RU-irina-medium", "en_US-lessac-medium"
	for text, want := range map[string][]part{
		"Привет, как дела?":                        {{ru, "Привет, как дела?"}}, // the chosen one, not the first
		"Hello, how are you?":                      {{en, "Hello, how are you?"}},
		"你好":                                       nil, // no voice for it here
		"Привіт, їжаче":                            nil, // Ukrainian is not read by a Russian voice
		"Die Hauptstadt von Frankreich ist Paris.": nil, // nor German by an English one
		// Foreign words go to the voice of their language, and numbers stay where they are.
		"Я открыл файл README и запустил Docker на Windows 11, версия 3.12.": {
			{ru, "Я открыл файл"}, {en, "README"}, {ru, "и запустил"}, {en, "Docker"}, {ru, "на"}, {en, "Windows"}, {ru, "11, версия 3.12."},
		},
		"Запусти Visual Studio Code 2 раза":                {{ru, "Запусти"}, {en, "Visual Studio Code"}, {ru, "2 раза"}},
		"The city of Нижний Новгород stands on the Volga.": {{en, "The city of"}, {ru, "Нижний Новгород"}, {en, "stands on the Volga."}},
		"Это язык C и буква я":                             {{ru, "Это язык C и буква я"}}, // one letter is not worth another voice
	} {
		if got, _ := v.plan(text, ref, names); !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got  %v\n want %v", text, got, want)
		}
	}
	// Text without letters, and a name, are read in the language spoken last.
	v.last = "ru"
	if got, _ := v.plan("17:30", ref, names); len(got) != 1 || got[0].Voice != ru {
		t.Errorf("numbers after Russian: got %v", got)
	}
	v.last = "en"
	if got, _ := v.plan("Paris", ref, names); len(got) != 1 || got[0].Voice != en {
		t.Errorf("a name after English: got %v", got)
	}
}

// A request for speech is never passed on to Hermes unless the phone asks at the path that says
// its user allowed Hermes's voice.
func TestSpeechIsNotPassedOnUnasked(t *testing.T) {
	t.Setenv("CADUCEUS_OMNIVOICE", "") // This case simulates a PC without local voices.
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := &hermesProxy{voice: newVoiceBox(t.TempDir(), func() VoiceRef { return VoiceRef{On: true} }, log)}
	ask := func(method, path string) (*httptest.ResponseRecorder, map[string]any) {
		w := httptest.NewRecorder()
		p.handle(w, httptest.NewRequest(method, path, bytes.NewReader([]byte(`{"text":"Hello there"}`))))
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w, out
	}
	// Hermes's own path: there is no local voice in this test, so the request is refused. Had it
	// been passed on, the answer would be "Hermes is not reachable" (502).
	for _, path := range []string{SpeakPath, SpeakPath + "-stream"} {
		if w, _ := ask(http.MethodPost, path); w.Code != http.StatusForbidden {
			t.Errorf("%s: got status %d, want %d", path, w.Code, http.StatusForbidden)
		}
	}
	if w, out := ask(http.MethodPost, LocalSpeakPath); w.Code != http.StatusOK || out["none"] != "off" {
		t.Errorf("the local voice, not installed: got %d %v", w.Code, out)
	}
	if w, out := ask(http.MethodGet, LocalVoicePath); w.Code != http.StatusOK || out["on"] != false {
		t.Errorf("the state of the local voice: got %d %v", w.Code, out)
	}
}
