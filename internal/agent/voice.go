package agent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"caduceus/internal/voicepcm"
)

// A voice made on the PC.
//
// Hermes speaks through a speech service, by default one on the internet. Every sentence goes
// there and comes back, which takes two to three seconds before the first word is heard, and
// needs the internet. A voice that runs on the PC itself answers in a tenth of a second.
//
// The agent can be that voice. When it is switched on, the agent answers the phone's request to
// speak a piece of text itself and Hermes is not asked.
//
// A speech service on the internet is used only when the user of the phone allowed it. So the
// agent never passes a request for speech on to Hermes by itself. The phone asks in one of three
// places:
//
//	/caduceus/speak          the local voice, and nobody else: the answer is sound, or "none"
//	/caduceus/speak/hermes   Hermes's voice: the phone asks here only when its user allowed it
//	/api/audio/speak         Hermes's own path, as apps before this asked: the local voice
//	                         answers when it can, and otherwise the request is refused
//
// What nobody on the PC reads, the phone reads with its own voice.
//
// The engine is Piper, a free program. It is not part of Caduceus Link: it lives in a folder "voice"
// next to the agent's settings, with a Python of its own ("venv") and the voices ("voices", one
// ".onnx" file and one ".onnx.json" file each, named like "ru_RU-irina-medium").

const (
	SpeakPath       = "/api/audio/speak"       // Hermes's own request for speech
	LocalSpeakPath  = "/caduceus/speak"        // the voice made on this PC
	HermesSpeakPath = "/caduceus/speak/hermes" // Hermes's voice, allowed by the user of the phone
	LocalVoicePath  = "/caduceus/voice"        // whether there is a local voice, and its languages
)

//go:embed voice_worker.py
var voiceWorker []byte

const (
	voiceWait = 30 * time.Second
	voiceRest = time.Minute // after a failure the local voice is left alone this long
)

// VoiceRef is the choice of voice in the agent's settings.
type VoiceRef struct {
	On bool `json:"on,omitempty"`
	// Voices names the voice for a language, "ru" or "en". A language without a choice gets the
	// first voice found for it.
	Voices     map[string]string `json:"voices,omitempty"`
	OmniVoices map[string]string `json:"omnivoice,omitempty"`
}

var omniName = regexp.MustCompile(`^(en_US|uk_UA|de_DE|fr_FR|es_ES|ru_RU|zh_CN)-[a-zA-Z0-9_]{1,32}-OmniVoice$`)

func (ref VoiceRef) Selected(lang string, names []string) string {
	return pick(lang, ref, names)
}

// VoiceDir is where the local voice lives for an agent whose settings are in dir.
func VoiceDir(dir string) string { return filepath.Join(dir, "voice") }

// VoicesInstalled returns the Python that runs the voice and the names of the voices found.
// Without both there is no local voice.
func VoicesInstalled(dir string) (python string, names []string) {
	if root := os.Getenv("CADUCEUS_OMNIVOICE"); filepath.IsAbs(root) {
		py := filepath.Join(root, ".venv-omni-gpu", "Scripts", "python.exe")
		if _, err := os.Stat(py); err == nil {
			folder := filepath.Join(root, "omni-voices")
			files, _ := os.ReadDir(folder)
			for _, f := range files {
				n, ok := strings.CutSuffix(f.Name(), ".wav")
				if !ok || f.IsDir() || !omniName.MatchString(n) {
					continue
				}
				if info, err := os.Stat(filepath.Join(folder, n+".txt")); err == nil && info.Size() > 0 && !info.IsDir() {
					names = append(names, n)
				}
			}
			// Default for ambiguous first fragments is English.
			sort.SliceStable(names, func(i, j int) bool { return VoiceLanguage(names[i]) == "en" && VoiceLanguage(names[j]) != "en" })
			return py, names
		}
	}
	python = filepath.Join(dir, "venv", "bin", "python")
	if runtime.GOOS == "windows" {
		python = filepath.Join(dir, "venv", "Scripts", "python.exe")
	}
	if _, err := os.Stat(python); err != nil {
		return "", nil
	}
	found, _ := filepath.Glob(filepath.Join(dir, "voices", "*.onnx"))
	for _, f := range found {
		if _, err := os.Stat(f + ".json"); err == nil {
			names = append(names, strings.TrimSuffix(filepath.Base(f), ".onnx"))
		}
	}
	sort.Strings(names)
	return python, names
}

// VoiceLanguage is the language a voice speaks, taken from its name: "ru_RU-irina-medium" is "ru".
func VoiceLanguage(name string) string {
	lang, _, _ := strings.Cut(name, "_")
	return strings.ToLower(lang)
}

// voiceBox is the local voice: one running helper and what it needs.
type voiceBox struct {
	dir string
	log *slog.Logger
	cfg func() VoiceRef

	mu      sync.Mutex
	proc    *exec.Cmd
	stdin   io.WriteCloser
	out     *bufio.Reader
	nextID  int
	last    string    // the language spoken last, for text that has no letters
	avoid   time.Time // after a failure: not before this
	ffmpeg  string
	looked  bool
	fastSTT atomic.Bool
}

func newVoiceBox(dir string, cfg func() VoiceRef, log *slog.Logger) *voiceBox {
	return &voiceBox{dir: dir, cfg: cfg, log: log}
}

// pick returns the voice for a language: the one chosen in the settings, or the first one found.
func pick(lang string, ref VoiceRef, names []string) string {
	if lang == "" || lang == "?" {
		return ""
	}
	want := ref.Voices[lang]
	if len(names) > 0 && omniName.MatchString(names[0]) {
		want = ref.OmniVoices[lang]
	}
	if want != "" {
		for _, n := range names {
			if n == want && VoiceLanguage(n) == lang {
				return n
			}
		}
	}
	for _, n := range names {
		if VoiceLanguage(n) == lang {
			return n
		}
	}
	return ""
}

// VoiceLanguages lists the languages the given voices speak, each once.
func VoiceLanguages(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		if l := VoiceLanguage(n); !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// plan divides a piece of text among the voices installed here. It returns nil when there is no
// voice for the language of the text.
func (v *voiceBox) plan(text string, ref VoiceRef, names []string) ([]part, string) {
	v.mu.Lock()
	last := v.last
	v.mu.Unlock()
	if last == "" && len(names) > 0 {
		last = VoiceLanguage(names[0])
	}
	return plan(text, last, func(lang string) string { return pick(lang, ref, names) })
}

func (v *voiceBox) stopLocked() {
	if v.proc == nil {
		return
	}
	v.stdin.Close()
	v.proc.Process.Kill()
	go v.proc.Wait()
	v.proc, v.stdin, v.out = nil, nil, nil
}

func (v *voiceBox) stop() {
	v.mu.Lock()
	v.stopLocked()
	v.mu.Unlock()
}

type voiceLine struct {
	Device     string `json:"device"`
	FastSTT    bool   `json:"fast_stt"`
	Transcript string `json:"transcript"`
	Encoding   string `json:"encoding"`
	Type       string `json:"type"`
	ID         int    `json:"id"`
	OK         bool   `json:"ok"`
	Rate       int    `json:"rate"`
	Bytes      int    `json:"bytes"`
	Error      string `json:"error"`
}

// readLocked reads one line of the helper and the sound after it. A helper that does not answer
// in time is ended, which ends the read.
func (v *voiceBox) readLocked(wait time.Duration) (voiceLine, []byte, error) {
	var hl voiceLine
	proc := v.proc
	timer := time.AfterFunc(wait, func() { proc.Process.Kill() })
	defer timer.Stop()
	line, err := v.out.ReadBytes('\n')
	if err != nil {
		return hl, nil, errors.New("the local voice ended")
	}
	if err := json.Unmarshal(line, &hl); err != nil {
		return hl, nil, errors.New("unexpected output from the local voice")
	}
	if hl.Bytes < 0 || hl.Bytes > 64<<20 {
		return hl, nil, errors.New("unexpected output from the local voice")
	}
	sound := make([]byte, hl.Bytes)
	if _, err := io.ReadFull(v.out, sound); err != nil {
		return hl, nil, errors.New("the local voice ended")
	}
	return hl, sound, nil
}

func (v *voiceBox) startLocked(python string) error {
	// A standalone OmniVoice setup has no Piper installation to create this folder.
	if err := os.MkdirAll(v.dir, 0700); err != nil {
		return err
	}
	script := filepath.Join(v.dir, "worker.py")
	wait := voiceWait
	if strings.Contains(python, ".venv-omni-gpu") {
		script = filepath.Join(v.dir, "worker-omni.py")
		wait = 120 * time.Second // only the initial CUDA load, never a spoken turn
	}
	if old, err := os.ReadFile(script); err != nil || !bytes.Equal(old, voiceWorker) {
		if err := os.WriteFile(script, voiceWorker, 0o600); err != nil {
			return err
		}
	}
	// -I: the Python looks at nothing but its own folder, whatever the user's settings say.
	cmd := exec.Command(python, "-I", script, filepath.Join(v.dir, "voices"))
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return errors.New("cannot start the local voice: " + err.Error())
	}
	v.proc, v.stdin, v.out = cmd, stdin, bufio.NewReaderSize(stdout, 256<<10)
	hello, _, err := v.readLocked(wait)
	if err == nil && hello.Type != "hello" {
		err = errors.New("unexpected first line from the local voice")
	}
	if err != nil {
		v.stopLocked()
		return err
	}
	v.fastSTT.Store(hello.FastSTT)
	v.log.Info("the local voice is running")
	return nil
}

// askLocked sends one request to the helper and returns its answer.
func (v *voiceBox) askLocked(python string, ask map[string]any) (voiceLine, []byte, error) {
	if v.proc == nil {
		if err := v.startLocked(python); err != nil {
			return voiceLine{}, nil, err
		}
	}
	v.nextID++
	ask["id"] = v.nextID
	req, _ := json.Marshal(ask)
	if _, err := v.stdin.Write(append(req, '\n')); err != nil {
		v.stopLocked()
		return voiceLine{}, nil, errors.New("the local voice ended")
	}
	hl, sound, err := v.readLocked(voiceWait)
	if err != nil {
		v.stopLocked()
		return hl, nil, err
	}
	if hl.ID != v.nextID {
		v.stopLocked()
		return hl, nil, errors.New("unexpected output from the local voice")
	}
	if !hl.OK {
		return hl, nil, errors.New("the local voice refused: " + hl.Error)
	}
	return hl, sound, nil
}

// warm reads the chosen voices from disk ahead of the first question, so that it is not the
// first sentence of an answer that waits for them.
func (v *voiceBox) warm() {
	ref := v.cfg()
	python, names := VoicesInstalled(v.dir)
	if !ref.On || python == "" || len(names) == 0 {
		return
	}
	var load []string
	for _, lang := range VoiceLanguages(names) {
		if n := pick(lang, ref, names); n != "" {
			load = append(load, n)
		}
	}
	v.mu.Lock()
	_, _, err := v.askLocked(python, map[string]any{"load": load})
	v.mu.Unlock()
	if err != nil {
		v.log.Warn("the local voice did not start", "err", err)
	}
}

// Why the local voice does not read a text. Neither is a failure.
var (
	errVoiceOff = errors.New("the local voice is off")
	errNotLocal = errors.New("no local voice for this language")
)

// say makes the sound for a piece of text: the name of the voice, the sound packed for sending
// and its kind.
func (v *voiceBox) say(text string) (name string, sound []byte, mime string, err error) {
	return v.sayWithProfiles(text, nil, "", "")
}

func (v *voiceBox) sayWithProfiles(text string, profiles map[string]string, preview, mode string) (name string, sound []byte, mime string, err error) {
	ref := v.cfg()
	python, names := VoicesInstalled(v.dir)
	if !ref.On || python == "" || len(names) == 0 {
		return "", nil, "", errVoiceOff
	}
	// Never modify the PC configuration or accept a path supplied by a phone.
	var parts []part
	var lang string
	if preview != "" {
		for _, n := range names {
			if n == preview && omniName.MatchString(n) {
				name = n
				break
			}
		}
		if name == "" {
			return "", nil, "", errNotLocal
		}
		parts = []part{{Voice: name, Text: text}}
	} else {
		if len(profiles) > 0 {
			ref.OmniVoices = phoneVoices(ref, profiles, names)
		}
		parts, lang = v.plan(text, ref, names)
		if len(parts) == 0 {
			return "", nil, "", errNotLocal
		}
		name = pick(lang, ref, names)
	}
	ask := map[string]any{"voice": parts[0].Voice, "text": parts[0].Text}
	if len(parts) > 1 {
		ask = map[string]any{"parts": parts}
	}
	if omniName.MatchString(parts[0].Voice) {
		ask["pack"] = true
		if mode == "fast" || mode == "balanced" || mode == "realtime" {
			ask["mode"] = mode
		}
	}
	v.mu.Lock()
	if time.Now().Before(v.avoid) {
		v.mu.Unlock()
		return "", nil, "", errors.New("the local voice failed a moment ago and is left alone for now")
	}
	hl, raw, err := v.askLocked(python, ask)
	if err != nil {
		// A refused phrase does not mean the worker is down. Back off only
		// after a transport/startup failure, never for a valid worker reply.
		if v.proc == nil {
			v.avoid = time.Now().Add(voiceRest)
		}
		v.mu.Unlock()
		return "", nil, "", err
	}
	if preview == "" {
		v.last = lang
	}
	if hl.Encoding == "mp3" {
		v.mu.Unlock()
		return name, raw, "audio/mpeg", nil
	}
	ffmpeg := v.ffmpegLocked()
	v.mu.Unlock()
	if ffmpeg != "" {
		if mp3, err := packMP3(ffmpeg, raw, hl.Rate); err == nil {
			return name, mp3, "audio/mpeg", nil
		}
	}
	return name, wavOf(raw, hl.Rate), "audio/wav", nil
}

func phoneVoices(ref VoiceRef, profiles map[string]string, names []string) map[string]string {
	selected := make(map[string]string)
	for lang, n := range ref.OmniVoices {
		selected[lang] = n
	}
	for _, n := range names {
		lang := VoiceLanguage(n)
		if omniName.MatchString(n) && profiles[lang] == n {
			selected[lang] = n
		}
	}
	return selected
}

func (v *voiceBox) ffmpegLocked() string {
	if !v.looked {
		v.looked = true
		v.ffmpeg, _ = exec.LookPath("ffmpeg")
	}
	return v.ffmpeg
}

// packMP3 packs raw sound as MP3, an eighth of the size, which matters on a mobile connection.
// It is made exactly like the sound of Hermes's default voice, which every phone is known to play:
// 24000 samples a second, one channel, and nothing in front of the sound itself.
func packMP3(ffmpeg string, raw []byte, rate int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "s16le", "-ar", itoa(rate), "-ac", "1",
		"-i", "pipe:0", "-c:a", "libmp3lame", "-b:a", "48k", "-ar", "24000", "-id3v2_version", "0", "-write_xing", "0", "-f", "mp3", "pipe:1")
	hideWindow(cmd)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil || len(out) < 200 {
		return nil, errors.New("the sound could not be packed")
	}
	return out, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// wavOf wraps raw sound, 16-bit samples of one channel, as a WAV file.
func wavOf(raw []byte, rate int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(raw)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(rate))
	binary.Write(&b, binary.LittleEndian, uint32(rate*2))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(raw)))
	b.Write(raw)
	return b.Bytes()
}

// speakLocally has the local voice read the text of a request. It returns the answer for the
// phone, or the reason there is none: "off", "language", "empty" or "failed".
func (p *hermesProxy) speakLocally(r *http.Request, binaryWriter http.ResponseWriter) (reply map[string]string, none string) {
	if p.voice == nil {
		return nil, "off"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body.Close()
	var in struct {
		Text     string            `json:"text"`
		Profiles map[string]string `json:"profiles"`
		Preview  string            `json:"preview"`
		Mode     string            `json:"mode"`
		Binary   bool              `json:"binary"`
	}
	if err != nil || json.Unmarshal(body, &in) != nil || strings.TrimSpace(in.Text) == "" {
		return nil, "empty"
	}
	began := time.Now()
	name, sound, mime, err := p.voice.sayWithProfiles(in.Text, in.Profiles, in.Preview, in.Mode)
	switch {
	case err == errVoiceOff:
		return nil, "off"
	case err == errNotLocal:
		return nil, "language"
	case err != nil && strings.Contains(err.Error(), "nothing to say"):
		return nil, "empty"
	case err != nil:
		p.voice.log.Warn("the local voice failed", "err", err)
		return nil, "failed"
	}
	p.voice.log.Debug("spoken by the local voice", "voice", name, "letters", len([]rune(in.Text)), "ms", time.Since(began).Milliseconds())
	if in.Binary && binaryWriter != nil && mime == "audio/mpeg" {
		binaryWriter.Header().Set("Content-Type", mime)
		binaryWriter.Header().Set("Content-Length", itoa(len(sound)))
		binaryWriter.Write(sound)
		return nil, ""
	}
	return map[string]string{
		"data_url":  "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(sound),
		"mime_type": mime,
		"voice":     name,
	}, ""
}

// voiceState is what a phone is told about the local voice.
func (p *hermesProxy) voiceState() map[string]any {
	on, languages := false, []string{}
	profiles := map[string][]string{}
	chosen := map[string]string{}
	if p.voice != nil {
		python, names := VoicesInstalled(p.voice.dir)
		ref := p.voice.cfg()
		on = ref.On && python != "" && len(names) > 0
		if on {
			languages = VoiceLanguages(names)
			for _, n := range names {
				if omniName.MatchString(n) {
					lang := VoiceLanguage(n)
					profiles[lang] = append(profiles[lang], n)
				}
			}
			for lang, list := range profiles {
				chosen[lang] = pick(lang, ref, list)
			}
		}
	}
	fast := on && p.voice.fastSTT.Load()
	return map[string]any{"on": on, "languages": languages, "profiles": profiles, "chosen": chosen, "synthesis_modes": len(profiles) > 0, "fast_stt": fast, "realtime": fast && len(profiles) > 0, "realtime1": on && len(profiles) > 0 && p.fish != nil}
}

// An explicit request from a paired phone. Never forward a local-only recording
// to another service, even if the cached model or the voice worker is missing.
func (p *hermesProxy) handleFastSTT(w http.ResponseWriter, r *http.Request) {
	v := p.voice
	if v == nil || !v.cfg().On || !v.fastSTT.Load() {
		http.Error(w, "local recognition unavailable", http.StatusServiceUnavailable)
		return
	}
	language := r.URL.Query().Get("language")
	if language != "" && (len(language) != 2 || strings.Trim(language, "abcdefghijklmnopqrstuvwxyz") != "") {
		http.Error(w, "invalid language", http.StatusBadRequest)
		return
	}
	const maxPCM = 21 * 16000 * 2
	limit := int64(maxPCM)
	media := r.Header.Get("Content-Type")
	switch media {
	case voicepcm.MediaType:
		limit /= 4
	case "application/octet-stream": // uncompressed PCM from earlier Android builds
	default:
		http.Error(w, "unsupported microphone format", http.StatusUnsupportedMediaType)
		return
	}
	pcm, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || media != voicepcm.MediaType && len(pcm)%2 != 0 {
		http.Error(w, "invalid audio", http.StatusBadRequest)
		return
	}
	if media == voicepcm.MediaType {
		pcm = voicepcm.Unpack(pcm)
	}
	python, _ := VoicesInstalled(v.dir)
	v.mu.Lock()
	defer v.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	hl, _, err := v.askLocked(python, map[string]any{"pcm": base64.StdEncoding.EncodeToString(pcm), "language": language, "realtime": r.URL.Query().Get("realtime") == "1"})
	if err != nil {
		http.Error(w, "local recognition failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"transcript": hl.Transcript, "ok": true, "device": hl.Device})
}

func (p *hermesProxy) handleVoiceState(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p.voiceState())
}

// handleLocalSpeak answers a request for speech with the local voice, or says that it has none.
// Nobody else is asked.
func (p *hermesProxy) handleLocalSpeak(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	reply, none := p.speakLocally(r, w)
	if none != "" {
		state := p.voiceState()
		state["none"] = none
		json.NewEncoder(w).Encode(state)
		return
	}
	if reply != nil {
		json.NewEncoder(w).Encode(reply)
	}
}

// handleDirectSpeak answers a request for speech made at Hermes's own path, as apps before this
// one made it. The local voice reads what it can. The rest is refused and not passed on: Hermes's
// voice may be a service on the internet, and a request at this path does not say that the user
// allowed one.
func (p *hermesProxy) handleDirectSpeak(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost && r.URL.Path == SpeakPath {
		if reply, none := p.speakLocally(r, nil); none == "" {
			json.NewEncoder(w).Encode(reply)
			return
		}
	}
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]string{
		"error": "This PC has no voice of its own for this text, and a voice from the internet is used only when that is allowed in the settings of the app.",
	})
}

// VoiceSample makes a short piece of speech with one voice, for the window where a voice is chosen.
func VoiceSample(dir, name, text string) ([]byte, error) {
	v := newVoiceBox(dir, func() VoiceRef { return VoiceRef{On: true} }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer v.stop()
	return v.sample(name, text)
}

// Preview through the live worker. A second model would exhaust GPU memory.
func (a *Agent) VoiceSample(name, text string) ([]byte, error) {
	return a.hermesProxyFor().voice.sample(name, text)
}

func (v *voiceBox) sample(name, text string) ([]byte, error) {
	python, names := VoicesInstalled(v.dir)
	found := false
	for _, n := range names {
		found = found || n == name
	}
	if python == "" || !found {
		return nil, errors.New("this voice is not installed")
	}
	v.mu.Lock()
	hl, raw, err := v.askLocked(python, map[string]any{"voice": name, "text": text})
	v.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return wavOf(raw, hl.Rate), nil
}
