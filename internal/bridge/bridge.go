// Package bridge is the single doorway between the app's screens and the link code.
//
// The Android app loads this code as a native library and talks to it with two calls only:
// Handle takes one JSON request and returns one JSON answer, and NextEvent hands out what
// happened in the meantime. Keeping the doorway this narrow keeps the native glue to a few
// lines and lets everything behind it be tested on an ordinary computer.
//
// Request:  {"op":"call","method":"session.list","params":{...},"timeout":60}
// Answer:   {"ok":true,"result":...}   or   {"ok":false,"error":"...","code":4001}
package bridge

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"caduceus/internal/aec"
	"caduceus/internal/core"
	"caduceus/internal/wire"
)

// Version of the link code inside the app.
const Version = "0.1.21"

// maxQueued bounds the events waiting for the app. If the app stops reading, the oldest are dropped.
const maxQueued = 50000

type queue struct {
	mu     sync.Mutex
	items  []string
	signal chan struct{}
}

func (q *queue) Event(j string) {
	q.mu.Lock()
	if len(q.items) >= maxQueued {
		q.items = q.items[1:]
	}
	q.items = append(q.items, j)
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

// reset throws away what has not been fetched yet.
func (q *queue) reset() {
	q.mu.Lock()
	q.items = nil
	q.mu.Unlock()
}

func (q *queue) pop(wait time.Duration) (string, bool) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			j := q.items[0]
			q.items = q.items[1:]
			q.mu.Unlock()
			return j, true
		}
		q.mu.Unlock()
		select {
		case <-q.signal:
		case <-t.C:
			return "", false
		}
	}
}

// Bridge holds the one link an app process has.
type Bridge struct {
	mu   sync.Mutex
	core *core.Core
	dir  string
	q    *queue
}

func New() *Bridge {
	return &Bridge{q: &queue{signal: make(chan struct{}, 1)}}
}

// NextAudio waits up to wait for the next piece of speech to play. See core.SpeakStart.
func (b *Bridge) NextAudio(wait time.Duration) ([]byte, bool) {
	b.mu.Lock()
	c := b.core
	b.mu.Unlock()
	if c == nil {
		time.Sleep(wait)
		return nil, false
	}
	return c.NextAudio(wait)
}

// PushAudio takes microphone sound for the conversation being listened to. See core.ListenStart.
func (b *Bridge) PushAudio(pcm []byte) {
	b.mu.Lock()
	c := b.core
	b.mu.Unlock()
	if c != nil {
		c.ListenPush(pcm)
	}
}

// PushPlayed takes the sound the app is giving to the loudspeaker. See core.ListenPlayed.
func (b *Bridge) PushPlayed(pcm []byte, rate int) {
	b.mu.Lock()
	c := b.core
	b.mu.Unlock()
	if c != nil {
		c.ListenPlayed(pcm, rate)
	}
}

// NextEvent waits up to wait for the next link state change or Hermes event:
//
//	{"t":"state","state":"connecting|online|offline|stopped","detail":"..."}
//	{"t":"event","e":{"type":"message.delta","session_id":"...","payload":{...}}}
func (b *Bridge) NextEvent(wait time.Duration) (string, bool) { return b.q.pop(wait) }

type request struct {
	VoiceMode string          `json:"voice_mode"`
	VoiceLock bool            `json:"voice_lock"`
	Op        string          `json:"op"`
	Dir       string          `json:"dir"`
	Code      string          `json:"code"`
	Name      string          `json:"name"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	Timeout   int             `json:"timeout"` // seconds
	Path      string          `json:"path"`
	Body      json.RawMessage `json:"body"`
	Dest      string          `json:"dest"`
	File      string          `json:"file"`
	Mime      string          `json:"mime"`
	Text      string          `json:"text"`
	SessionID string          `json:"session_id"`
	On        bool            `json:"on"`
	Online    bool            `json:"online"`
	Profile   string          `json:"profile"`
	Paths     []string        `json:"paths"`
	Keep      bool            `json:"keep"`
	EchoOff   bool            `json:"echo_off"`
	FastSTT   bool            `json:"fast_stt"`
	Realtime  bool            `json:"realtime"`
	Realtime1 bool            `json:"realtime1"`
	AudioID   string          `json:"audio_id"`
	Language  string          `json:"language"`
	EchoFree  bool            `json:"echo_free"`
	EchoDelay int             `json:"echo_delay_ms"`
	EchoTail  int             `json:"echo_tail_ms"`
	Capture   string          `json:"capture_dir"`
	PhraseGap int             `json:"phrase_gap_ms"`
	TurnGap   int             `json:"turn_gap_ms"`
	Model     string          `json:"model"`
	Direct    bool            `json:"direct"`
}

type answer struct {
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Code   int    `json:"code,omitempty"`
}

func fail(err error) []byte {
	a := answer{Error: err.Error()}
	var re *core.RPCError
	var he *core.HTTPError
	switch {
	case errors.As(err, &re):
		a.Code = re.Code
	case errors.As(err, &he):
		a.Code = he.Status
	}
	b, _ := json.Marshal(a)
	return b
}

func ok(result any) []byte {
	b, err := json.Marshal(answer{OK: true, Result: result})
	if err != nil {
		return fail(err)
	}
	return b
}

// rawOrText passes JSON through untouched and wraps anything else as a string.
func rawOrText(b []byte) any {
	if json.Valid(b) {
		return json.RawMessage(b)
	}
	return string(b)
}

// Handle carries out one request. It blocks for as long as the request takes, so the app calls it
// from a background thread.
func (b *Bridge) Handle(req []byte) []byte {
	var r request
	if err := json.Unmarshal(req, &r); err != nil {
		return fail(errors.New("bad request: " + err.Error()))
	}
	switch r.Op {
	case "version":
		return ok(Version)
	case "describe_code":
		link, err := wire.ParsePairLink(r.Code)
		if err != nil {
			return fail(err)
		}
		return ok(map[string]string{"pc": link.Name, "relay": link.Addr, "agent": core.AgentID(link.AgentKey)})
	case "init":
		if r.Dir == "" {
			return fail(errors.New("init needs the settings folder"))
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.core == nil {
			b.core, b.dir = core.New(r.Dir, b.q), r.Dir
		} else if b.dir != r.Dir {
			return fail(errors.New("already set up with another folder"))
		}
		return ok(b.core.Info())
	case "use":
		// Go over to the pairing kept in another folder, that is to another PC. Whatever ran for
		// the PC that is left is ended first. The same folder may be named again, after it was
		// paired anew. The link is not started here: "start" does that.
		if r.Dir == "" {
			return fail(errors.New("use needs the settings folder"))
		}
		b.mu.Lock()
		old := b.core
		b.core, b.dir = nil, ""
		b.mu.Unlock()
		if old != nil {
			old.Close()
		}
		// News of the PC that was left is of no use any more, and must not be taken for news of
		// the new one. The app starts from a link that is known to be down.
		b.q.reset()
		b.q.Event(`{"t":"state","state":"stopped","detail":""}`)
		c := core.New(r.Dir, b.q)
		b.mu.Lock()
		b.core, b.dir = c, r.Dir
		b.mu.Unlock()
		return ok(c.Info())
	case "pair_in":
		if r.Dir == "" {
			return fail(errors.New("pair_in needs the settings folder"))
		}
		info, err := core.PairIn(r.Dir, r.Code, r.Name)
		if err != nil {
			return fail(err)
		}
		return ok(info)
	case "info_in":
		return ok(core.InfoOf(r.Dir))
	case "forget_in":
		if r.Dir == "" {
			return fail(errors.New("forget_in needs the settings folder"))
		}
		if err := core.ForgetIn(r.Dir); err != nil {
			return fail(err)
		}
		return ok(nil)
	}

	b.mu.Lock()
	c := b.core
	b.mu.Unlock()
	if c == nil {
		return fail(errors.New("not set up yet"))
	}
	switch r.Op {
	case "info":
		return ok(c.Info())
	case "relay_check":
		addr, err := c.CheckRelay(r.Text, r.On)
		if err != nil {
			return fail(err)
		}
		return ok(map[string]string{"address": addr})
	case "state":
		st, detail := c.State()
		return ok(map[string]string{"state": st, "detail": detail})
	case "pair":
		if err := c.Pair(r.Code, r.Name); err != nil {
			return fail(err)
		}
		return ok(c.Info())
	case "forget":
		if err := c.Forget(); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "start":
		if err := c.Start(); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "stop":
		c.Stop()
		return ok(nil)
	case "reconnect":
		c.Reconnect()
		return ok(nil)
	case "call":
		timeout := time.Duration(r.Timeout) * time.Second
		if timeout <= 0 {
			timeout = time.Minute
		}
		out, err := c.Call(r.Method, r.Params, timeout)
		if err != nil {
			return fail(err)
		}
		return ok(out)
	case "voice_get":
		provider, voice, err := c.SpeechVoice()
		if err != nil {
			return fail(err)
		}
		language, _ := c.SpeechLanguage()
		return ok(map[string]string{"provider": provider, "voice": voice, "language": language})
	case "phone_voices":
		c.SetPhoneVoices(strings.Split(r.Text, ","))
		return ok(map[string]string{"languages": r.Text})
	case "raw_chat":
		c.RawAudioChat(r.SessionID, r.Code, r.Text, r.Name, r.Params, r.AudioID)
		return ok(map[string]bool{"asked": true})
	case "raw_stop":
		c.RawStop(r.SessionID)
		return ok(map[string]bool{"stopped": true})
	case "suggest":
		c.Suggest(r.Code, r.Params)
		return ok(map[string]bool{"asked": true})
	case "suggest_stop":
		c.SuggestStop()
		return ok(map[string]bool{"stopped": true})
	case "wake":
		c.Wake(r.Model, r.Direct)
		return ok(map[string]bool{"asked": true})
	case "speak_mode":
		var profiles map[string]string
		if len(r.Body) > 0 {
			if err := json.Unmarshal(r.Body, &profiles); err != nil {
				return fail(err)
			}
		}
		c.SetVoiceProfiles(profiles)
		c.SetVoiceMode(r.VoiceMode)
		c.SetVoiceLock(r.VoiceLock)
		c.SetSpeakOnPhone(r.On)
		c.SetOnlineVoice(r.Online)
		return ok(map[string]bool{"on_phone": r.On, "online": r.Online})
	case "local_voice":
		on, languages := c.LocalVoice()
		return ok(map[string]any{"on": on, "languages": strings.Join(languages, ",")})
	case "speech_language_set":
		if err := c.SetSpeechLanguage(r.Text); err != nil {
			return fail(err)
		}
		return ok(map[string]string{"language": r.Text})
	case "voice_set":
		if err := c.SetSpeechVoice(r.Text); err != nil {
			return fail(err)
		}
		return ok(map[string]string{"voice": r.Text})
	case "post":
		out, err := c.PostJSON(r.Path, r.Body)
		if err != nil {
			return fail(err)
		}
		return ok(rawOrText(out))
	case "get_file":
		ctype, err := c.GetToFile(r.Path, r.Dest)
		if err != nil {
			return fail(err)
		}
		return ok(map[string]string{"content_type": ctype, "file": r.Dest})
	case "attach":
		out, err := c.AttachFile(r.SessionID, r.File, r.Name)
		if err != nil {
			return fail(err)
		}
		return ok(out)
	case "attach_file":
		out, err := c.AttachDocument(r.SessionID, r.File, r.Name, r.Mime, r.Profile)
		if err != nil {
			return fail(err)
		}
		return ok(out)
	case "forget_files":
		if err := c.ForgetFiles(r.Paths); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "transcribe":
		text, err := c.Transcribe(r.File, r.Mime)
		if err != nil {
			return fail(err)
		}
		return ok(map[string]string{"text": text})
	case "speak_start":
		if err := c.SpeakStart(); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "speak_text":
		if err := c.SpeakText(r.Text); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "speak_done":
		if err := c.SpeakDone(); err != nil {
			return fail(err)
		}
		return ok(nil)
	case "speak_stop":
		c.SpeakStop()
		return ok(nil)
	case "listen_start":
		c.ListenStart(core.ListenOptions{PhraseGapMs: r.PhraseGap, TurnGapMs: r.TurnGap,
			FastSTT: r.FastSTT, Language: r.Language, Realtime: r.Realtime, Realtime1: r.Realtime1,
			EchoFree: r.EchoFree, EchoOff: r.EchoOff, EchoDelayMs: r.EchoDelay, EchoTailMs: r.EchoTail, CaptureDir: r.Capture})
		return ok(map[string]any{"rate": core.ListenRate, "echo_canceller": aec.Available && !r.EchoOff})
	case "listen_stop":
		c.ListenStop()
		return ok(nil)
	case "listen_loud":
		c.ListenLoud(r.On, r.Keep)
		return ok(nil)
	case "speak":
		file, err := c.Speak(r.Text, r.Dest)
		if err != nil {
			return fail(err)
		}
		return ok(map[string]string{"file": file})
	}
	return fail(errors.New("unknown request: " + r.Op))
}
