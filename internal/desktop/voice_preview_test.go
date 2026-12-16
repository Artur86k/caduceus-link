package desktop

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVoicePreviewMediaPolicy(t *testing.T) {
	w := httptest.NewRecorder()
	new(App).handlePage(w, httptest.NewRequest("GET", "/", nil))
	policy := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(w.Body.String(), "data:audio/wav;base64,") {
		t.Fatal("expected an embedded WAV preview")
	}
	for _, rule := range strings.Split(policy, ";") {
		if strings.TrimSpace(rule) == "media-src data:" {
			return
		}
	}
	t.Fatalf("preview policy must allow embedded audio only, got %q", policy)
}
