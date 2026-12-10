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
		{`{"model":{"base_url":"http://192.168.1.20:8080/v1","default":"m"}}`, "http://192.168.1.20:8080/v1", "m", true},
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

func TestLocalServers(t *testing.T) {
	config := `{"model":"cloud-big","custom_providers":[
		{"base_url":"http://127.0.0.1:11434/v1/","model":"small"},
		{"base_url":"https://api.example.com/v1","model":"far"},
		{"base_url":"http://127.0.0.1:47831/v1","model":""},
		{"base_url":"http://localhost:8080/v1","model":"q4"}]}`
	got := localServers([]byte(config))
	if len(got) != 2 || got[0] != (modelAt{"http://127.0.0.1:11434/v1", "small"}) || got[1] != (modelAt{"http://localhost:8080/v1", "q4"}) {
		t.Fatalf("got %v", got)
	}
	home := `{"model":"cloud-big","custom_providers":[
		{"base_url":"http://192.168.1.20:47831/v1","model":"big"},
		{"base_url":"http://8.8.8.8:80/v1","model":"far"},
		{"base_url":"http://server.local:8080/v1","model":"named"},
		{"base_url":"http://127.0.0.1:11434/v1","model":"small"}]}`
	got = localServers([]byte(home))
	if len(got) != 3 || got[0].model != "small" || got[1].model != "big" || got[2].model != "named" {
		t.Fatalf("this PC first, then the network at home: got %v", got)
	}
	for base, want := range map[string]bool{
		"http://10.0.0.5:1/v1": true, "http://172.16.3.4/v1": true, "http://172.32.0.1/v1": false,
		"http://169.254.1.1/v1": true, "http://[::1]:5/v1": true, "http://localhost/v1": true,
		"https://api.example.com/v1": false, "http://100.64.0.1/v1": false, "ftp://192.168.1.2/": false, "": false,
	} {
		if atHome(base) != want {
			t.Errorf("atHome(%q) = %v", base, !want)
		}
	}
	if b, m, local := modelEndpoint([]byte(`{"model":{"default":"big","base_url":"http://192.168.1.20:47831/v1"}}`)); !local || m != "big" || b == "" {
		t.Fatalf("a default model in the network at home is local: %q %q %v", b, m, local)
	}
	keyed := `{"model":"q6","providers":{"10-0-0-9-8080":{"name":"Server","api":"http://10.0.0.9:8080/v1/","default_model":"q8",
		"models":{"q6":{},"q8":{},"__discovered_model_catalog__":true}},"far":{"base_url":"https://api.example.com/v1","model":"big"}},
		"custom_providers":[{"base_url":"http://127.0.0.1:11434/v1","model":"small","models":["tiny","small",{"id":"mid"}]}]}`
	got = localServers([]byte(keyed))
	want := []modelAt{{"http://127.0.0.1:11434/v1", "small"}, {"http://127.0.0.1:11434/v1", "tiny"}, {"http://127.0.0.1:11434/v1", "mid"},
		{"http://10.0.0.9:8080/v1", "q8"}, {"http://10.0.0.9:8080/v1", "q6"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("at %d: got %v", i, got)
		}
	}
	if b, m, local := modelEndpoint([]byte(keyed)); b != "http://10.0.0.9:8080/v1" || m != "q6" || !local {
		t.Fatalf("the default model is found among a server's models: %q %q %v", b, m, local)
	}
	if b, m, _, err := directModel(context.Background(), http.DefaultTransport, []byte(keyed), "mid"); err != nil || m != "mid" || b != "http://127.0.0.1:11434/v1" {
		t.Fatalf("a picked model from a server's list: %q %q %v", b, m, err)
	}
	if localServers([]byte("not json")) != nil {
		t.Fatal("bad settings must give no servers")
	}
}

func TestDirectModel(t *testing.T) {
	asked := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/v1/models" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	defer up.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close() // nothing listens there any more
	rt := http.DefaultTransport
	ctx := context.Background()

	// The model of Hermes is on this PC: it is taken as it is, and nobody is asked.
	base, model, fallback, err := directModel(ctx, rt, []byte(`{"model":{"base_url":"`+up.URL+`/v1","default":"mine"}}`), "")
	if err != nil || base != up.URL+"/v1" || model != "mine" || fallback || asked != 0 {
		t.Fatalf("local default: %q %q %v %v, asked %d", base, model, fallback, err, asked)
	}

	// The model of Hermes is in the cloud: the first local server that answers is taken.
	config := `{"model":{"base_url":"https://api.example.com/v1","default":"cloud-big"},"custom_providers":[
		{"base_url":"` + downURL + `/v1","model":"asleep"},
		{"base_url":"` + up.URL + `/v1","model":"q4"}]}`
	base, model, fallback, err = directModel(ctx, rt, []byte(config), "")
	if err != nil || base != up.URL+"/v1" || model != "q4" || !fallback {
		t.Fatalf("fallback: %q %q %v %v", base, model, fallback, err)
	}

	// The phone picked a model on this PC: it is taken, also when another server comes first in
	// the settings, and also when its server does not answer now. Nobody else answers in its place.
	asked = 0
	base, model, fallback, err = directModel(ctx, rt, []byte(config), "q4")
	if err != nil || base != up.URL+"/v1" || model != "q4" || fallback || asked != 0 {
		t.Fatalf("picked on the phone: %q %q %v %v, asked %d", base, model, fallback, err, asked)
	}
	base, model, fallback, err = directModel(ctx, rt, []byte(config), "asleep")
	if err != nil || base != downURL+"/v1" || model != "asleep" || fallback {
		t.Fatalf("picked, its server is down: %q %q %v %v", base, model, fallback, err)
	}

	// The phone picked a cloud model, or one Hermes does not know: the pick is not obeyed.
	for _, pick := range []string{"cloud-big", "unknown"} {
		base, model, fallback, err = directModel(ctx, rt, []byte(config), pick)
		if err != nil || base != up.URL+"/v1" || model != "q4" || !fallback {
			t.Fatalf("pick %q: %q %q %v %v", pick, base, model, fallback, err)
		}
	}

	// Hermes uses a model on this PC and the phone picked another one on this PC.
	both := `{"model":{"base_url":"http://127.0.0.1:47831/v1","default":"mine"},"custom_providers":[{"base_url":"` + up.URL + `/v1","model":"q4"}]}`
	if base, model, _, err = directModel(ctx, rt, []byte(both), "q4"); err != nil || base != up.URL+"/v1" || model != "q4" {
		t.Fatalf("local default, other local pick: %q %q %v", base, model, err)
	}
	if base, model, _, err = directModel(ctx, rt, []byte(both), "mine"); err != nil || base != "http://127.0.0.1:47831/v1" || model != "mine" {
		t.Fatalf("local default picked: %q %q %v", base, model, err)
	}

	// Local servers are known, but none runs.
	config = `{"model":"cloud-big","custom_providers":[{"base_url":"` + downURL + `/v1","model":"asleep"}]}`
	if _, _, _, err = directModel(ctx, rt, []byte(config), ""); err != errNoLocalAnswer {
		t.Fatalf("no server runs: %v", err)
	}

	// Hermes knows nothing on this PC: the chat is refused, and the cloud is never picked.
	config = `{"model":{"base_url":"https://api.example.com/v1","default":"cloud-big"},"custom_providers":[{"base_url":"https://other.example.com/v1","model":"far"}]}`
	if _, _, _, err = directModel(ctx, rt, []byte(config), ""); err != errNoLocalModel {
		t.Fatalf("nothing local: %v", err)
	}
	if _, _, _, err = directModel(ctx, rt, []byte(config), "far"); err != errNoLocalModel {
		t.Fatalf("a pick that is not on this PC: %v", err)
	}
}

func TestWakeTarget(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) }))
	defer up.Close()
	rt := http.DefaultTransport
	ctx := context.Background()
	cloud := `{"model":{"base_url":"https://api.example.com/v1","default":"cloud-big"},"custom_providers":[
		{"base_url":"http://127.0.0.1:1/v1","model":"asleep"},
		{"base_url":"` + up.URL + `/v1","model":"q4"}]}`

	// A phone that says nothing, and a cloud model in Hermes: nothing is woken.
	if _, _, ok := wakeTarget(ctx, rt, []byte(cloud), wakeWant{}); ok {
		t.Fatal("a cloud default must wake nothing")
	}
	// The phone names the model of its chat: that one is woken, wherever it stands in the settings.
	if base, model, ok := wakeTarget(ctx, rt, []byte(cloud), wakeWant{Model: "q4"}); !ok || base != up.URL+"/v1" || model != "q4" {
		t.Fatalf("named model: %q %q %v", base, model, ok)
	}
	// A model that is not on this PC is not woken.
	if _, _, ok := wakeTarget(ctx, rt, []byte(cloud), wakeWant{Model: "cloud-big"}); ok {
		t.Fatal("a cloud model must not be woken")
	}
	// A chat with the model alone: the server such a chat would use.
	if base, model, ok := wakeTarget(ctx, rt, []byte(cloud), wakeWant{Direct: true}); !ok || base != up.URL+"/v1" || model != "q4" {
		t.Fatalf("model alone: %q %q %v", base, model, ok)
	}
	// The model of Hermes is on this PC: it is woken as before, whatever the phone says.
	local := `{"model":{"base_url":"http://127.0.0.1:47831/v1","default":"mine"},"custom_providers":[{"base_url":"` + up.URL + `/v1","model":"q4"}]}`
	for _, want := range []wakeWant{{}, {Model: "mine"}, {Model: "unknown"}, {Direct: true}} {
		if base, model, ok := wakeTarget(ctx, rt, []byte(local), want); !ok || base != "http://127.0.0.1:47831/v1" || model != "mine" {
			t.Fatalf("local default with %+v: %q %q %v", want, base, model, ok)
		}
	}
	// Unless the phone picked another model on this PC.
	if base, model, ok := wakeTarget(ctx, rt, []byte(local), wakeWant{Model: "q4"}); !ok || base != up.URL+"/v1" || model != "q4" {
		t.Fatalf("another local model: %q %q %v", base, model, ok)
	}
}
