package agent

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"caduceus/internal/voicelang"
)

func TestInlineSpeech(t *testing.T) {
	opt := voicelang.InlineVoice{Tag: strings.Repeat("x", 26), Voices: map[string]string{"en": "Mira"}}
	for _, text := range []string{"Paris.", "**Paris**", "Here is an answer with a longer explanation that requires multiple parts."} {
		response := httptest.NewRecorder()
		input := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"private\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"" + text + "\"}}]}\n\ndata: [DONE]\n\n"
		count := 0
		streamShortReply(response, strings.NewReader(input), opt, func(s, id string) []byte {
			count++
			if s != "Paris." || id != "Mira" || !strings.Contains(response.Body.String(), text) {
				t.Fatalf("synthesized %q, voice %q before text", s, id)
			}
			return bytes.Repeat([]byte{0xff}, 201)
		})
		body := response.Body.String()
		if text == "Paris." {
			if count != 1 || !strings.Contains(body, ":"+opt.Tag+" ") || !strings.HasSuffix(body, "data: [DONE]\n\n") {
				t.Fatal(body)
			}
		} else if count != 0 || body != input {
			t.Fatal("unexpected synthesis or modified answer")
		}
	}
}

func TestInlineMetadataStaysOnPC(t *testing.T) {
	b, err := modelChatBody([]byte(`{"messages":[{"role":"user","content":"hi"}],"inline_voice":{"tag":"private","voices":{"en":"Mira"}}}`), "local", true)
	if err != nil || bytes.Contains(b, []byte("private")) || bytes.Contains(b, []byte("Mira")) {
		t.Fatal(string(b), err)
	}
}
