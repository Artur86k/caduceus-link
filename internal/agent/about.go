package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a phone can ask about the PC itself.
//
// Two small requests, both answered by the agent and never passed on to Hermes. The first tells
// which version of the PC program the phone talks to, so that the app can say when the PC needs
// an update. The second tells how the language model on this PC is doing: whether it is in
// memory, whether it is answering somebody right now, and how full the graphics card is. For the
// second the model server is only asked for its state. Nothing is sent to the model, so asking
// neither loads it nor disturbs an answer that is being written.

// Version is the version of the program this agent runs in. That program sets it when it starts.
var Version = ""

// AboutPath is the request for the version of the PC program.
const AboutPath = "/caduceus/about"

// ModelStatusPath is the request for the state of the model on this PC.
const ModelStatusPath = "/caduceus/model/status"

type aboutAnswer struct {
	Version string `json:"version"`
	OS      string `json:"os"`
}

func (p *hermesProxy) handleAbout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(aboutAnswer{Version: Version, OS: runtime.GOOS})
}

// gpuState is one graphics card and how much of its memory is in use.
type gpuState struct {
	Name    string `json:"name"`
	UsedMB  int    `json:"used_mb"`
	TotalMB int    `json:"total_mb"`
}

// modelStatus is what the phone is told about the model of the chat on its screen.
type modelStatus struct {
	Local   bool       `json:"local"`            // the model runs on this PC
	Model   string     `json:"model,omitempty"`  // its name
	Server  string     `json:"server,omitempty"` // the kind of model server, when it could be told
	State   string     `json:"state"`            // loaded, asleep, loading, off or unknown
	Running int        `json:"running"`          // requests being answered now; -1 when the server does not say
	Waiting int        `json:"waiting"`          // requests waiting for their turn; -1 when the server does not say
	GPUs    []gpuState `json:"gpus,omitempty"`   // the graphics cards of this PC
}

const statusWait = 2 * time.Second

// getJSON fetches a small JSON answer from a server on this PC. It reports whether that worked.
func getJSON(ctx context.Context, client *http.Client, address string, into any) bool {
	ctx, cancel := context.WithTimeout(ctx, statusWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return err == nil && json.Unmarshal(b, into) == nil
}

// stateWord turns a server's own word for the state of a model into one of ours.
func stateWord(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "loaded", "ready", "running":
		return "loaded"
	case "loading", "starting":
		return "loading"
	case "unloaded", "unloading", "sleeping", "asleep", "idle", "stopped":
		return "asleep"
	}
	return "unknown"
}

// sameModel compares a name a server lists with the name Hermes uses. Ollama adds ":latest".
func sameModel(listed, wanted string) bool {
	listed, wanted = strings.TrimSpace(listed), strings.TrimSpace(wanted)
	return listed != "" && (listed == wanted || listed == wanted+":latest" || listed+":latest" == wanted)
}

// probeModel asks a model server on this PC how the model is doing. Model servers differ in what
// they tell. All of them list their models, and some say there whether a model is in memory.
// Beyond that each kind is asked in its own way, and what a server does not tell stays unknown.
func probeModel(ctx context.Context, client *http.Client, base, model string) modelStatus {
	st := modelStatus{Local: true, Model: model, State: "unknown", Running: -1, Waiting: -1}
	root := strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")

	var list struct {
		Data []struct {
			ID     string `json:"id"`
			Status struct {
				Value string `json:"value"`
			} `json:"status"`
			Meta struct {
				Aliases []string `json:"aliases"`
			} `json:"meta"`
		} `json:"data"`
	}
	answered := getJSON(ctx, client, base+"/models", &list)
	for _, m := range list.Data {
		named := sameModel(m.ID, model)
		for _, a := range m.Meta.Aliases {
			named = named || sameModel(a, model)
		}
		if named {
			st.State = stateWord(m.Status.Value)
			break
		}
	}

	// Strata counts the requests it is answering and those that wait for their turn.
	var serving struct {
		Stats *struct {
			Running int `json:"running"`
			Waiting int `json:"waiting"`
		} `json:"stats"`
	}
	if getJSON(ctx, client, root+"/api/serving", &serving) && serving.Stats != nil {
		st.Server, st.Running, st.Waiting = "strata", serving.Stats.Running, serving.Stats.Waiting
		// Strata's list goes on calling a model loaded after it has been put away to free memory.
		// Its page of state knows better: there the phase of that model is "unloaded".
		var native struct {
			Instances []struct {
				Model   string   `json:"model"`
				APIName string   `json:"apiModelId"`
				Aliases []string `json:"aliases"`
				Phase   string   `json:"phase"`
			} `json:"instances"`
		}
		if getJSON(ctx, client, root+"/api/native", &native) {
			for _, in := range native.Instances {
				named := sameModel(in.Model, model) || sameModel(in.APIName, model)
				for _, a := range in.Aliases {
					named = named || sameModel(a, model)
				}
				if !named {
					continue
				}
				switch strings.ToLower(in.Phase) {
				case "unloaded":
					st.State = "asleep"
				case "loading", "reloading", "starting":
					st.State = "loading"
				}
				break
			}
		}
		// A request that waits while none is being answered waits for the model to come back.
		if st.State != "off" && st.Running == 0 && st.Waiting > 0 {
			st.State = "loading"
		}
		return st
	}

	// Ollama lists the models it holds in memory.
	var held struct {
		Models *[]struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if getJSON(ctx, client, root+"/api/ps", &held) && held.Models != nil {
		st.Server, st.State = "ollama", "asleep"
		for _, m := range *held.Models {
			if sameModel(m.Name, model) || sameModel(m.Model, model) {
				st.State = "loaded"
			}
		}
		return st
	}

	// The server of llama.cpp tells for each of its places whether it is writing.
	var slots []struct {
		Busy bool `json:"is_processing"`
	}
	if getJSON(ctx, client, root+"/slots", &slots) && len(slots) > 0 {
		st.Server, st.Running = "llama.cpp", 0
		for _, s := range slots {
			if s.Busy {
				st.Running++
			}
		}
		if st.State == "unknown" {
			st.State = "loaded" // it holds its model for as long as it runs
		}
		return st
	}

	if !answered {
		st.State = "off" // nothing answers at the address Hermes has for the model
	}
	return st
}

var gpuSeen struct {
	mu   sync.Mutex
	at   time.Time
	list []gpuState
}

// findNvidiaSMI locates the tool that comes with the driver of NVIDIA cards.
func findNvidiaSMI() string {
	if p, err := exec.LookPath("nvidia-smi"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		if root := os.Getenv("SystemRoot"); root != "" {
			p := filepath.Join(root, "System32", "nvidia-smi.exe")
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// parseGPUs reads the lines "name, used, total" that nvidia-smi writes, with memory in MiB.
func parseGPUs(text string) []gpuState {
	var out []gpuState
	for _, line := range strings.Split(text, "\n") {
		parts := strings.Split(line, ",")
		if len(parts) != 3 {
			continue
		}
		used, err1 := strconv.Atoi(strings.TrimSpace(parts[1]))
		total, err2 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err1 != nil || err2 != nil || total <= 0 {
			continue
		}
		out = append(out, gpuState{Name: strings.TrimSpace(parts[0]), UsedMB: used, TotalMB: total})
	}
	return out
}

// gpuStates tells how full the graphics cards are. Only NVIDIA cards are known, through the tool
// their driver brings. A PC without it has nothing to tell. The answer is kept for two seconds,
// so that a phone that asks often does not start the tool as often.
func gpuStates(ctx context.Context) []gpuState {
	gpuSeen.mu.Lock()
	defer gpuSeen.mu.Unlock()
	if !gpuSeen.at.IsZero() && time.Since(gpuSeen.at) < 2*time.Second {
		return gpuSeen.list
	}
	gpuSeen.at, gpuSeen.list = time.Now(), nil
	exe := findNvidiaSMI()
	if exe == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--query-gpu=name,memory.used,memory.total", "--format=csv,noheader,nounits")
	hideWindow(cmd)
	if out, err := cmd.Output(); err == nil {
		gpuSeen.list = parseGPUs(string(out))
	}
	return gpuSeen.list
}

// wakeIsLoading is how long a wake-up may take before the model counts as being loaded.
const wakeIsLoading = 1500 * time.Millisecond

// handleModelStatus tells a phone how the model of its chat is doing: in memory or not, busy or
// idle, and how full the graphics cards are. Only the state of the model server is read.
func (p *hermesProxy) handleModelStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var want wakeWant
	if b, err := io.ReadAll(io.LimitReader(r.Body, 4096)); err == nil {
		json.Unmarshal(b, &want)
	}
	want.Model = strings.TrimSpace(want.Model)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	st := modelStatus{State: "unknown", Running: -1, Waiting: -1}
	config, err := p.hermesConfig(ctx)
	if err != nil {
		json.NewEncoder(w).Encode(st)
		return
	}
	base, model, local := wakeTarget(ctx, p.client, config, want)
	if !local {
		json.NewEncoder(w).Encode(st) // the model runs elsewhere: this PC has nothing to tell about it
		return
	}
	st = probeModel(ctx, &http.Client{Transport: p.client}, base, model)
	// A wake-up that is on its way means the model is being read into memory. A model that is in
	// memory answers the wake-up at once, so one that has waited for a while is taken as proof,
	// whatever the server says about the model.
	p.waker.mu.Lock()
	waking := p.waker.running != nil
	long := waking && time.Since(p.waker.runningSince) > wakeIsLoading
	p.waker.mu.Unlock()
	if waking && (st.State != "loaded" || long) {
		st.State = "loading"
	}
	st.GPUs = gpuStates(ctx)
	json.NewEncoder(w).Encode(st)
}
