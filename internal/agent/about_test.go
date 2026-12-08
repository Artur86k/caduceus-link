package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// server answers each path in routes with its JSON text, and everything else with 404.
func statusServer(t *testing.T, routes map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the model server was asked with %s %s: only its state may be read", r.Method, r.URL.Path)
		}
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProbeModel(t *testing.T) {
	cases := []struct {
		name    string
		routes  map[string]string
		model   string
		server  string
		state   string
		running int
		waiting int
	}{
		{
			name: "strata, loaded and busy",
			routes: map[string]string{
				"/v1/models":   `{"data":[{"id":"q4","status":{"value":"loaded"}}]}`,
				"/api/serving": `{"stats":{"running":1,"waiting":2}}`,
				"/slots":       `not json`,
			},
			model: "q4", server: "strata", state: "loaded", running: 1, waiting: 2,
		},
		{
			name: "strata, a request waits for the model to come back",
			routes: map[string]string{
				"/v1/models":   `{"data":[{"id":"q4","status":{"value":"loaded"}}]}`,
				"/api/serving": `{"stats":{"running":0,"waiting":1}}`,
			},
			model: "q4", server: "strata", state: "loading", running: 0, waiting: 1,
		},
		{
			name: "strata, put away although its list says loaded",
			routes: map[string]string{
				"/v1/models":   `{"data":[{"id":"q4","status":{"value":"loaded"}}]}`,
				"/api/serving": `{"stats":{"running":0,"waiting":0}}`,
				"/api/native":  `{"instances":[{"model":"other","phase":"idle"},{"model":"q4-file","apiModelId":"q4","phase":"unloaded"}]}`,
			},
			model: "q4", server: "strata", state: "asleep", running: 0, waiting: 0,
		},
		{
			name: "strata, in memory by its page of state",
			routes: map[string]string{
				"/v1/models":   `{"data":[{"id":"q4","status":{"value":"loaded"}}]}`,
				"/api/serving": `{"stats":{"running":0,"waiting":0}}`,
				"/api/native":  `{"instances":[{"model":"q4","aliases":["q4"],"phase":"idle"}]}`,
			},
			model: "q4", server: "strata", state: "loaded", running: 0, waiting: 0,
		},
		{
			name: "strata, asleep, found by another name",
			routes: map[string]string{
				"/v1/models":   `{"data":[{"id":"other","status":{"value":"loaded"}},{"id":"long-name","status":{"value":"unloaded"},"meta":{"aliases":["q4"]}}]}`,
				"/api/serving": `{"stats":{"running":0,"waiting":0}}`,
			},
			model: "q4", server: "strata", state: "asleep", running: 0, waiting: 0,
		},
		{
			name: "ollama holds the model",
			routes: map[string]string{
				"/v1/models": `{"data":[{"id":"qwen:latest"}]}`,
				"/api/ps":    `{"models":[{"name":"qwen:latest","model":"qwen:latest"}]}`,
			},
			model: "qwen", server: "ollama", state: "loaded", running: -1, waiting: -1,
		},
		{
			name: "ollama holds nothing",
			routes: map[string]string{
				"/v1/models": `{"data":[{"id":"qwen:latest"}]}`,
				"/api/ps":    `{"models":[]}`,
			},
			model: "qwen", server: "ollama", state: "asleep", running: -1, waiting: -1,
		},
		{
			name: "llama.cpp, one of two places writing",
			routes: map[string]string{
				"/v1/models": `{"data":[{"id":"m"}]}`,
				"/slots":     `[{"is_processing":true},{"is_processing":false}]`,
			},
			model: "m", server: "llama.cpp", state: "loaded", running: 1, waiting: -1,
		},
		{
			name:   "a server that only lists its models",
			routes: map[string]string{"/v1/models": `{"data":[{"id":"m"}]}`},
			model:  "m", server: "", state: "unknown", running: -1, waiting: -1,
		},
		{
			name:   "nothing answers",
			routes: map[string]string{},
			model:  "m", server: "", state: "off", running: -1, waiting: -1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := statusServer(t, c.routes)
			got := probeModel(context.Background(), srv.Client(), srv.URL+"/v1", c.model)
			if !got.Local || got.Model != c.model || got.Server != c.server || got.State != c.state || got.Running != c.running || got.Waiting != c.waiting {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestParseGPUs(t *testing.T) {
	got := parseGPUs("NVIDIA GeForce RTX 3080 Ti, 10706, 12288\r\nSecond Card, 12, 8192\n\nbroken line\nname, x, 5\n")
	if len(got) != 2 || got[0].Name != "NVIDIA GeForce RTX 3080 Ti" || got[0].UsedMB != 10706 || got[0].TotalMB != 12288 || got[1].UsedMB != 12 {
		t.Fatalf("got %+v", got)
	}
	if parseGPUs("") != nil {
		t.Fatal("no lines must give no cards")
	}
}

func TestStateWord(t *testing.T) {
	for in, want := range map[string]string{"loaded": "loaded", " Loading ": "loading", "unloaded": "asleep", "sleeping": "asleep", "": "unknown", "odd": "unknown"} {
		if got := stateWord(in); got != want {
			t.Errorf("stateWord(%q) = %q, want %q", in, got, want)
		}
	}
}
