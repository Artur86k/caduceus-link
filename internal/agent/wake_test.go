package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestModelEndpoint(t *testing.T) {
	cases := []struct {
		config string
		base   string
		model  string
		local  bool
	}{
		{`{"model":{"base_url":"http://127.0.0.1:47831/v1","default":"iq3_s"}}`, "http://127.0.0.1:47831/v1", "iq3_s", true},
		{`{"model":{"base_url":"http://localhost:11434/v1/","default":"qwen"}}`, "http://localhost:11434/v1", "qwen", true},
		{`{"model":{"base_url":"http://[::1]:8080/v1","default":"m"}}`, "http://[::1]:8080/v1", "m", true},
		{`{"model":{"base_url":"https://api.example.com/v1","default":"big"}}`, "https://api.example.com/v1", "big", false},
		{`{"model":{"base_url":"http://192.168.1.20:8080/v1","default":"m"}}`, "http://192.168.1.20:8080/v1", "m", false},
		{`{"model":{"default":"cloud-model"}}`, "", "cloud-model", false},
		{`{"model":"iq3_s","custom_providers":[{"base_url":"http://127.0.0.1:11434/v1","model":"other"},{"base_url":"http://127.0.0.1:47831/v1","model":"iq3_s"}]}`, "http://127.0.0.1:47831/v1", "iq3_s", true},
		{`{"model":"gpt-big","custom_providers":[{"base_url":"http://127.0.0.1:47831/v1","model":"iq3_s"}]}`, "", "gpt-big", false},
		{`not json`, "", "", false},
	}
	for _, c := range cases {
		base, model, local := modelEndpoint([]byte(c.config))
		if base != c.base || model != c.model || local != c.local {
			t.Errorf("%s: got %q %q %v", c.config, base, model, local)
		}
	}
}

func TestWakeModelAsksForOneWord(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		json.NewDecoder(r.Body).Decode(&got)
		time.Sleep(30 * time.Millisecond)
		w.Write([]byte(`{"choices":[{"message":{"content":"Hi"}}]}`))
	}))
	defer srv.Close()
	took, err := wakeModel(context.Background(), srv.Client(), srv.URL+"/v1", "iq3_s")
	if err != nil {
		t.Fatal(err)
	}
	if took < 30*time.Millisecond {
		t.Fatalf("took %v, which is less than the server needed", took)
	}
	if got["model"] != "iq3_s" || got["max_tokens"] != float64(1) || got["stream"] != false {
		t.Fatalf("request: %v", got)
	}
}

func TestWakeModelReportsARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	if _, err := wakeModel(context.Background(), srv.Client(), srv.URL+"/v1", "m"); err == nil {
		t.Fatal("a refusal must be an error")
	}
}
