package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Only the desktop selects executables, GPU settings and loopback addresses.
// The phone can request one bounded voice turn, never a command or URL.
const (
	fishExe     = "llama/llama-server.exe"
	fishWeights = "models/Realtime1-Mini-Thinker-Q4_K_M.gguf"
	fishAudio   = "models/mmproj-Realtime1-Mini-Thinker-Q8_0.gguf"
	strataAPI   = "http://127.0.0.1:47831/api/native"
	qwenID      = "qwen4-35b-a3b-ud-q4_k_xl"
)

type fishServer struct {
	root         string
	mu           sync.Mutex
	closed       bool
	cmd          *exec.Cmd
	done         chan struct{}
	idle         *time.Timer
	address, key string
}

// Realtime1Installed reports whether the configured runtime is present.
func Realtime1Installed() bool { return newFishServer() != nil }

func newFishServer() *fishServer {
	root := os.Getenv("CADUCEUS_REALTIME1")
	if !filepath.IsAbs(root) {
		return nil
	}
	for _, f := range []string{fishExe, fishWeights, fishAudio} {
		if info, err := os.Stat(filepath.Join(root, f)); err != nil || !info.Mode().IsRegular() {
			return nil
		}
	}
	return &fishServer{root: root}
}

var fishClient = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 45 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func fishHTTP(ctx context.Context, method, url, key string, result any) error {
	if method == "GET" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
	}
	var body io.Reader
	if method == "POST" {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := fishClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("local model HTTP %d", res.StatusCode)
	}
	if result == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(result)
}

type strataVoiceInstance struct {
	ID, Model, Phase, Status string
	Port                     int
	Metrics                  struct {
		Live struct {
			State  string
			Queued *int
		}
	}
}

func currentStrata(ctx context.Context) (*strataVoiceInstance, error) {
	var s struct{ Instances []strataVoiceInstance }
	if err := fishHTTP(ctx, "GET", strataAPI, "", &s); err != nil {
		// Strata may be stopped. GPU capacity is checked separately.
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" && ctx.Err() == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(s.Instances) == 0 {
		return nil, nil
	}
	if len(s.Instances) != 1 || s.Instances[0].Model != qwenID {
		return nil, errors.New("another local model is running")
	}
	return &s.Instances[0], nil
}

func (i *strataVoiceInstance) asleep() bool { return i == nil || i.Phase == "unloaded" }
func (i *strataVoiceInstance) canSleep() bool {
	live := i.Metrics.Live
	return i.Model == qwenID && i.Status == "ready" && i.Phase == "idle" && live.State == "idle" && live.Queued != nil && *live.Queued == 0
}

// Use the engine's own idle sleep. The Strata instance remains registered
// and wakes up on the next ordinary text request.
func sleepQwen(ctx context.Context) error {
	i, err := currentStrata(ctx)
	if err != nil || i.asleep() {
		return err
	}
	if !i.canSleep() || !regexp.MustCompile("^[0-9a-f-]{36}$").MatchString(i.ID) {
		return errors.New("Qwen is busy")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(home, ".strata", "data", "native-instances", i.ID+".json"))
	if err != nil {
		return err
	}
	var cfg struct {
		Key   string `json:"api_key"`
		Port  int
		Model string `json:"model_name"`
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &cfg) != nil || cfg.Key == "" || cfg.Port != i.Port || cfg.Port < 1024 || cfg.Model != qwenID {
		return errors.New("unexpected local instance")
	}
	if err = fishHTTP(ctx, "POST", fmt.Sprintf("http://127.0.0.1:%d/v1/unload", cfg.Port), cfg.Key, nil); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
		s, e := currentStrata(ctx)
		if e != nil {
			return e
		}
		if s.asleep() {
			return nil
		}
		if s.ID != i.ID {
			return errors.New("model changed")
		}
	}
}

func (s *fishServer) stopLocked() {
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	if s.cmd == nil {
		return
	}
	_ = s.cmd.Process.Kill()
	<-s.done
	s.cmd = nil
	s.key = ""
}
func (s *fishServer) releaseIdle() {
	// Wait for any in-flight turn before letting the text model use the GPU.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}
func (s *fishServer) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.stopLocked()
}
func (s *fishServer) expireLocked() {
	if s.idle != nil {
		s.idle.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(90*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.idle == timer {
			s.stopLocked()
		}
	})
	s.idle = timer
}

func (s *fishServer) ensure(ctx context.Context) error {
	if s.closed {
		return errors.New("desktop closed")
	}
	if s.cmd != nil {
		select {
		case <-s.done:
			s.stopLocked()
		default:
			i, err := currentStrata(ctx)
			if err != nil || !i.asleep() {
				s.stopLocked()
				return errors.New("another model is active")
			}
			return nil
		}
	}
	if err := sleepQwen(ctx); err != nil {
		return err
	}
	gpu := exec.CommandContext(ctx, "nvidia-smi", "--id=0", "--query-gpu=memory.free", "--format=csv,noheader,nounits")
	hideWindow(gpu)
	free, err := gpu.Output()
	if err != nil {
		return err
	}
	if n, err := strconv.Atoi(strings.TrimSpace(string(free))); err != nil || n < 7700 {
		return errors.New("insufficient free GPU memory")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.address = listener.Addr().String()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	s.key = rand.Text()
	cmd := exec.Command(filepath.Join(s.root, fishExe), "--host", "127.0.0.1", "--port", port, "--no-ui", "--cors-origins", "localhost", "--parallel", "1", "-c", "4096", "-t", "7", "-tb", "8", "-b", "512", "-ub", "256", "-fa", "on", "--temp", "0", "--seed", "42", "-m", fishWeights, "--mmproj", fishAudio, "-ngl", "all", "-ncmoe", "35", "--fit", "off", "--load-mode", "none")
	cmd.Dir = s.root
	cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+s.key)
	hideWindow(cmd)
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	s.done = done
	s.cmd = cmd
	go func() { _ = cmd.Wait(); close(done) }()
	for {
		select {
		case <-done:
			s.stopLocked()
			return errors.New("voice model exited during startup")
		case <-ctx.Done():
			s.stopLocked()
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
			var health struct{ Status string }
			e := fishHTTP(ctx, "GET", "http://"+s.address+"/health", s.key, &health)
			if e == nil && health.Status == "ok" {
				return nil
			}
		}
	}
}
