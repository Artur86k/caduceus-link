package core

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"time"

	"caduceus/internal/aec"
	"caduceus/internal/voicepcm"
)

// Listening without a button.
//
// The app hands over what the microphone hears, 16-bit mono samples at 16 kHz. This code decides
// where speech starts and stops. Every time the speaker pauses, the phrase just finished is sent
// to the PC to be turned into text, while the speaker carries on. When the pause is long enough
// to mean "your turn", the text of the whole turn is reported, and most of it is already there.
//
// Recognition uses the service configured in Hermes unless the user selects
// the PC's offline recognizer. The offline path never falls back to Hermes.

const (
	ListenRate = 16000 // samples per second the listener expects
	frameMs    = 20
	frameLen   = ListenRate * frameMs / 1000 // samples in one frame
)

// ListenOptions tune when a pause counts. Zero values mean the defaults.
type ListenOptions struct {
	Realtime1   bool   `json:"realtime1"`
	Realtime    bool   `json:"realtime"`
	FastSTT     bool   `json:"fast_stt"`
	Language    string `json:"language"`
	PhraseGapMs int    `json:"phrase_gap_ms"` // silence that ends a phrase and sends it off, default 500
	TurnGapMs   int    `json:"turn_gap_ms"`   // silence that ends the speaker's turn, default 1100

	// EchoFree says that the microphone itself already takes out what the loudspeaker plays,
	// as a phone's "voice communication" microphone does. The listener then stays as alert while
	// the app speaks as it is in silence.
	EchoFree bool `json:"echo_free"`

	// The echo canceller, which lets the app listen while it speaks.
	EchoOff     bool `json:"echo_off"`      // do without it
	EchoDelayMs int  `json:"echo_delay_ms"` // how long sound takes from the app through loudspeaker and microphone back to the app
	EchoTailMs  int  `json:"echo_tail_ms"`  // how long a sound keeps arriving after that, default 200

	CaptureDir string `json:"capture_dir"` // development only: write what is heard to files there
}

type segment struct {
	text string
	done bool
}

type listener struct {
	audio        []int16
	tooLong      bool
	pendingAudio *spokenTurn
	c            *Core
	opts         ListenOptions

	mu        sync.Mutex
	stopped   bool
	loud      bool      // the app is playing speech itself, so be harder to trigger
	rest      []int16   // samples that did not fill a frame yet
	history   [][]int16 // the last frames, kept so the start of a word is not cut off
	floor     float64   // what silence sounds like here
	votes     []bool    // whether each of the last frames sounded like speech
	inSpeech  bool
	overVoice bool    // the current phrase began while the app was speaking
	current   []int16 // the phrase being spoken
	voiced    int     // frames of actual speech in the current phrase
	silence   int     // frames of silence in a row
	turnOpen  bool
	deaf      time.Time // nothing counts as speech before this moment
	lastLvl   time.Time
	spokeEnd  time.Time // when the speaker last stopped

	segments          []*segment
	previewEnabled    bool
	cancelPreview     context.CancelFunc
	cancelRecognition context.CancelFunc
	phraseID          int
	hesitation        int // longest pause within this turn, in frames
	work              chan func()
	usual             []float64 // how loud the speaker's last phrases were, see loudness.go
	// Turns a phrase into text. Nil means Hermes on the PC; tests put their own in.
	hear func(wav []byte) (string, error)

	leakRuns int            // answers in a row during which the microphone was loud from the start
	played   playedSound    // what the loudspeaker is being given
	aec      *aec.Canceller // nil when there is none
	cap      *capture       // nil unless switched on for development
}

func rms(frame []int16) float64 {
	var sum float64
	for _, s := range frame {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(len(frame)))
}

// wav wraps samples in the file format Hermes accepts for a recording.
func wav(samples []int16) []byte {
	data := len(samples) * 2
	b := make([]byte, 44+data)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+data))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1) // plain samples
	binary.LittleEndian.PutUint16(b[22:], 1) // one channel
	binary.LittleEndian.PutUint32(b[24:], ListenRate)
	binary.LittleEndian.PutUint32(b[28:], ListenRate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(data))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(s))
	}
	return b
}

// ListenStart begins a conversation's listening. Sound then comes in through ListenPush.
//
// Events that follow, all with "t":"voice":
//
//	{"e":"speech"}                     the speaker started talking
//	{"e":"level","v":0.0-1.0}          how loud the microphone is, a few times a second
//	{"e":"partial","text":"..."}       the turn so far, as far as it has been turned into text
//	{"e":"turn","text":"...","wait_ms":N}   the speaker's turn is over; wait_ms is how long the text took after the last word
//	{"e":"quiet"}                      a turn ended with nothing understandable in it
func (c *Core) ListenStart(o ListenOptions) {
	c.ListenStop()
	if !o.Realtime {
		o.Realtime1 = false
	}
	if o.Realtime && !o.Realtime1 {
		o.FastSTT = true
	}
	if o.PhraseGapMs <= 0 {
		o.PhraseGapMs = 500
	}
	if o.TurnGapMs <= o.PhraseGapMs {
		o.TurnGapMs = max(1100, o.PhraseGapMs+300)
	}
	if o.EchoTailMs <= 0 {
		o.EchoTailMs = 200
	}
	l := &listener{c: c, opts: o, work: make(chan func(), 64)}
	if o.Realtime1 && !o.FastSTT {
		// In direct mode the model hears audio. A local caption is optional.
		l.hear = func([]byte) (string, error) { return voicePlaceholder, nil }
	}
	if o.Realtime {
		// Resolve the narrator while the caller is still speaking. Otherwise
		// the first model request waits behind SpeakStart's PC lookup.
		go c.LocalVoice()
	}
	if o.FastSTT {
		ctx, cancel := context.WithCancel(context.Background())
		l.cancelRecognition = cancel
		l.work <- func() {
			// A zero-length request preloads the local model. Require a positive
			// reply before sending a phrase, even after a Desktop downgrade.
			ready, readyErr := c.recognizeLocal(ctx, nil, o.Language, o.Realtime)
			l.mu.Lock()
			l.previewEnabled = o.Realtime && readyErr == nil && ready.Device == "cuda"
			l.mu.Unlock()
			l.hear = func(wav []byte) (string, error) {
				if readyErr != nil {
					return "", readyErr
				}
				started := time.Now()
				result, err := c.recognizeLocal(ctx, wav[44:], o.Language, o.Realtime)
				if o.Realtime {
					l.mu.Lock()
					if !l.stopped {
						c.emit(map[string]any{"t": "voice", "e": "recognition", "wait_ms": time.Since(started).Milliseconds(), "device": result.Device})
					}
					l.mu.Unlock()
				}
				if o.Realtime && result.Device != "cuda" {
					l.mu.Lock()
					l.previewEnabled = false
					l.mu.Unlock()
				}
				return result.Transcript, err
			}
		}
	}
	l.aec, l.cap = newCanceller(o), openCapture(o.CaptureDir)
	c.mu.Lock()
	c.listener = l
	c.mu.Unlock()
	go func() { // phrases are turned into text one after another, in the order they were spoken
		for f := range l.work {
			f()
		}
	}()
}

// ListenStop ends the listening and drops whatever was not finished.
func (c *Core) ListenStop() {
	c.mu.Lock()
	l := c.listener
	c.listener = nil
	c.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.stopped {
		l.stopped = true
		l.audio = nil
		l.pendingAudio = nil
		if l.cancelPreview != nil {
			l.cancelPreview()
		}
		if l.cancelRecognition != nil {
			l.cancelRecognition()
		}
		close(l.work)
		if l.aec != nil {
			l.aec.Close()
			l.aec = nil
		}
		l.cap.close()
		l.cap = nil
	}
	l.mu.Unlock()
}

// How long the listener ignores the microphone after the app's own voice starts or stops. In
// those moments the phone's echo removal lets a burst of that voice through, and the room is
// still ringing; without the pause the app hears itself and answers its own answer.
const deafAfterOwnVoice = 600 * time.Millisecond

// ListenLoud tells the listener that the app itself is making sound, or has stopped. While it
// does, only clearly louder and longer speech counts, so the app does not interrupt itself.
//
// keep says that the app fell silent because the speaker cut in. What the speaker has said so far
// is then kept, and nothing is ignored: those words are the start of the next turn.
func (c *Core) ListenLoud(on, keep bool) {
	c.mu.Lock()
	l := c.listener
	c.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.opts.EchoFree {
		// Nothing of the app's own voice is in what was heard, so nothing needs forgetting. Only
		// when the loudspeaker starts does the phone's echo removal need a moment to settle: for
		// most of a second the voice comes through nearly as loud as a person. That holds for
		// every start, also when the app never said that the answer before had ended.
		if on {
			// A rustle that happens to be going on is not somebody speaking. Left alone, it would
			// take the unsettled start of the voice into its phrase.
			if usual := usualOf(l.usual); l.inSpeech && usual > 0 && !loudEnough(loudest(l.current), usual, true) {
				l.inSpeech, l.current, l.voiced, l.silence = false, nil, 0, 0
				l.votes = l.votes[:0]
				if l.turnOpen && len(l.segments) == 0 {
					l.endTurn()
				}
			}
			if !l.inSpeech {
				l.deaf = time.Now().Add(1800 * time.Millisecond)
			}
		}
		l.loud = on
		return
	}
	if l.loud == on {
		return
	}
	l.loud = on
	if keep {
		return
	}
	l.deaf = time.Now().Add(deafAfterOwnVoice)
	// Forget what was half heard: it was the app's own voice or its tail.
	l.votes, l.history = l.votes[:0], nil
	if l.inSpeech {
		l.inSpeech, l.current, l.voiced, l.silence = false, nil, 0, 0
	}
}

// ListenPush takes microphone sound: little-endian 16-bit mono samples at ListenRate.
func (c *Core) ListenPush(pcm []byte) {
	c.mu.Lock()
	l := c.listener
	c.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return
	}
	for i := 0; i+1 < len(pcm); i += 2 {
		l.rest = append(l.rest, int16(binary.LittleEndian.Uint16(pcm[i:])))
	}
	deaf := time.Now().Before(l.deaf)
	for len(l.rest) >= frameLen {
		frame := append([]int16(nil), l.rest[:frameLen]...)
		l.rest = l.rest[frameLen:]
		frame = l.cancel(frame) // every frame goes through, so the canceller never loses its place
		l.judgeEcho(frame)
		if l.cap != nil && l.played.on {
			continue // recording for tuning: only listen, do not react
		}
		if !deaf {
			l.frame(frame)
		}
	}
}

func (l *listener) frames(ms int) int { return ms / frameMs }

// frame looks at 20 ms of sound. Called with the lock held.
func (l *listener) frame(f []int16) {
	level := rms(f)
	if l.floor == 0 {
		l.floor = math.Max(level, 30)
	}
	// What counts as speech: clearly above the room's own noise. While the app is talking, the
	// microphone also hears the loudspeaker, so the bar is higher.
	// The limits are low on purpose: the app uses the phone's plain microphone, which does not
	// amplify quiet speech the way the "call" microphone does. What mostly matters is the distance
	// from the room's own noise. A sound that passes but holds no words costs one wasted lookup.
	factor, least, need := 3.5, 130.0, 8
	// Some microphones deliver everything quietly, speech included. Where silence is very quiet,
	// the lowest level that can be speech is lower too.
	if quiet := l.floor * 6; quiet < least {
		least = math.Max(quiet, 45)
	}
	keepMs := 300
	if l.loud {
		// Harder to trigger, but once triggered take a long look back: the first words of someone
		// cutting in are often softer than the voice they are talking over.
		factor, least, need, keepMs = 6.0, 400.0, 10, 1500
		if l.opts.EchoFree {
			// The phone has removed its own voice already. What is left are short bursts that slip
			// through now and then.
			// The limits are lower than in silence, because the phone also turns down whoever talks
			// over its loudspeaker.
			factor, least, need, keepMs = 3.0, 50.0, 6, 600
			// Those bursts are far quieter than the person the app is talking with.
			if usual := usualOf(l.usual); usual > 0 {
				least = math.Max(least, usual*shareOfFrame)
			}
		}
	}
	isSpeech := level > math.Max(l.floor*factor, least)

	if !l.inSpeech {
		// Learn the room: follow quiet quickly, follow noise slowly.
		if level < l.floor {
			l.floor = l.floor*0.7 + level*0.3
		} else if !isSpeech {
			l.floor += (level - l.floor) * 0.02
		}
		l.floor = math.Max(l.floor, 4)
	}

	if now := time.Now(); now.Sub(l.lastLvl) > 120*time.Millisecond {
		l.lastLvl = now
		l.c.emit(map[string]any{"t": "voice", "e": "level", "v": math.Min(1, level/6000)})
	}

	l.history = append(l.history, f)
	for len(l.history) > l.frames(keepMs) {
		l.history = l.history[1:]
	}
	l.votes = append(l.votes, isSpeech)
	if len(l.votes) > 16 {
		l.votes = l.votes[1:]
	}

	if !l.inSpeech {
		yes := 0
		for _, v := range l.votes {
			if v {
				yes++
			}
		}
		if yes >= need {
			l.phraseID++
			if l.turnOpen {
				l.hesitation = max(l.hesitation, l.silence)
			} else {
				l.hesitation = 0
			}
			// Speech has begun. Take the last moments along, so the first sound is not lost.
			l.inSpeech, l.silence, l.voiced = true, 0, yes
			l.overVoice = l.loud && l.opts.EchoFree
			l.current = l.current[:0]
			for _, h := range l.history {
				l.current = append(l.current, h...)
			}
			if !l.turnOpen {
				l.turnOpen = true
				l.segments = nil
			}
			l.c.emit(map[string]any{"t": "voice", "e": "speech"})
		} else if l.turnOpen {
			l.silence++
			if l.silence >= l.turnFrames() && (!l.opts.Realtime || yes < 3) {
				l.endTurn()
			}
		}
		return
	}

	l.current = append(l.current, f...)
	if isSpeech {
		l.voiced++
		l.hesitation = max(l.hesitation, l.silence)
		l.silence = 0
		l.spokeEnd = time.Now()
		if l.previewEnabled && l.voiced <= l.frames(6000) && l.voiced%l.frames(1800) == 0 {
			l.preview()
		}
	} else {
		l.silence++
	}
	tooLong := len(l.current) >= ListenRate*20
	gap := l.frames(l.opts.PhraseGapMs)
	if l.opts.Realtime && !l.overVoice && l.floor < 180 && l.hesitation < l.frames(160) {
		gap = min(gap, l.frames(280))
	}
	if l.silence >= gap || tooLong {
		if l.cancelPreview != nil {
			l.cancelPreview()
		}
		l.inSpeech = false
		l.votes = l.votes[:0]
		samples := l.current
		if !tooLong && l.silence > l.frames(160) && len(samples) > l.silence*frameLen {
			samples = samples[:len(samples)-(l.silence-l.frames(160))*frameLen] // keep a short tail of the pause
		}
		least := l.frames(240) // shorter than that is a click or a cough, not a word
		if l.overVoice {
			least = l.frames(160) // a word spoken over the app's voice arrives clipped: "stop" must still count
		}
		level, usual := loudest(samples), usualOf(l.usual)
		if l.voiced >= least && !loudEnough(level, usual, l.overVoice) {
			// Long enough to be a word, but far too quiet to be the speaker: what the phone left
			// of the app's own voice, or the room. It is not looked up, because the lookup is
			// what turns such a sound into words nobody said.
			l.c.emit(map[string]any{"t": "voice", "e": "faint", "level": int(level), "usual": int(usual)})
			l.voiced = 0
		}
		if l.voiced >= least {
			l.sendPhrase(append([]int16(nil), samples...), level, l.overVoice)
		} else if l.turnOpen && len(l.segments) == 0 {
			// Only a click so far: say so now, instead of waiting out the rest of a turn.
			l.endTurn()
		}
		l.current = nil
		if tooLong {
			l.silence = 0
		}
	}
}

// Only shorten the Short preset. Leave space for slower speakers and noisy rooms.
func (l *listener) turnFrames() int {
	gap := l.frames(l.opts.TurnGapMs)
	if !l.opts.Realtime || l.opts.TurnGapMs != 800 || l.floor >= 180 || l.overVoice {
		return gap
	}
	return min(gap, max(l.frames(460), l.hesitation+l.frames(300)))
}

// Provisional words only update the live caption. Always decode the full phrase
// again for the chat. Bound the work to three snapshots and one outstanding call.
func (l *listener) preview() {
	if l.cancelPreview != nil || l.loud || l.overVoice || len(l.current) > 8*ListenRate ||
		!loudEnough(loudest(l.current), usualOf(l.usual), false) {
		return
	}
	id := l.phraseID
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	samples := append([]int16(nil), l.current...)
	valid := func() bool { return !l.stopped && l.previewEnabled && l.inSpeech && !l.loud && l.phraseID == id }
	select {
	case l.work <- func() {
		defer cancel()
		l.mu.Lock()
		if !valid() {
			l.cancelPreview = nil
			l.mu.Unlock()
			return
		}
		l.mu.Unlock()
		// A slow caption must never hold up the final transcript. Abort its
		// HTTP request as soon as the phrase ends, including on relay links.
		result, err := l.c.recognizeLocal(ctx, wav(samples)[44:], l.opts.Language, true)
		l.mu.Lock()
		defer l.mu.Unlock()
		l.cancelPreview = nil
		if ctx.Err() == context.Canceled {
			return
		}
		if err != nil || result.Device != "cuda" {
			l.previewEnabled = false
			return
		}
		if text := withoutMishearings(strings.TrimSpace(result.Transcript)); valid() && text != "" {
			l.c.emit(map[string]any{"t": "voice", "e": "preview", "text": strings.TrimSpace(joined(l.segments) + " " + text)})
		}
	}:
		l.cancelPreview = cancel
	default:
		cancel()
	}
}

// sendPhrase queues one phrase to be turned into text. Called with the lock held.
func (l *listener) sendPhrase(samples []int16, level float64, overVoice bool) {
	if l.opts.Realtime1 && !l.tooLong {
		if len(l.audio)+len(samples) <= 60*ListenRate {
			l.audio = append(l.audio, samples...)
		} else {
			l.tooLong = true
			l.audio = nil
		}
	}
	seg := &segment{}
	l.segments = append(l.segments, seg)
	segs := l.segments
	l.queue(func() {
		hear := l.hear
		if hear == nil {
			hear = func(b []byte) (string, error) { return l.c.TranscribeBytes(b, "audio/wav") }
		}
		text, err := hear(wav(samples))
		if l.opts.Realtime1 && (err != nil || strings.TrimSpace(text) == "") {
			text, err = voicePlaceholder, nil
		}
		l.mu.Lock()
		seg.done = true
		if err == nil {
			seg.text = withoutMishearings(strings.TrimSpace(text))
		}
		// Words spoken while the app was silent show how loud the speaker is. Words over the
		// app's voice do not count: the phone may have turned them down.
		if seg.text != "" && !overVoice {
			l.usual = append(l.usual, level)
			if len(l.usual) > usualKept {
				l.usual = l.usual[1:]
			}
		}
		so := joined(segs)
		stopped := l.stopped
		// The sound held no words and nobody is speaking now: say so at once, instead of making
		// the app wait out the rest of a turn that never was one.
		nothing := so == "" && l.turnOpen && !l.inSpeech && len(l.segments) == len(segs) && l.segments[0] == segs[0]
		if nothing {
			l.segments, l.turnOpen, l.silence = nil, false, 0
			l.audio, l.tooLong = nil, false
		}
		l.mu.Unlock()
		if !stopped && err != nil && l.opts.FastSTT {
			l.c.emit(map[string]any{"t": "voice", "e": "recognizer_error"})
		}
		if !stopped && so != "" {
			l.c.emit(map[string]any{"t": "voice", "e": "partial", "text": so})
		}
		if !stopped && nothing {
			l.c.emit(map[string]any{"t": "voice", "e": "quiet"})
		}
	})
}

// queue hands a job to the worker. If the worker is hopelessly behind, the job is dropped
// instead of blocking the microphone. Called with the lock held.
func (l *listener) queue(f func()) {
	select {
	case l.work <- f:
	default:
	}
}

func joined(segs []*segment) string {
	var parts []string
	for _, s := range segs {
		if s.done && s.text != "" {
			parts = append(parts, s.text)
		}
	}
	return strings.Join(parts, " ")
}

// endTurn reports the turn once every phrase of it has its text. Called with the lock held.
func (l *listener) endTurn() {
	l.turnOpen, l.silence = false, 0
	audio, tooLong := l.audio, l.tooLong
	l.audio, l.tooLong = nil, false
	segs, ended := l.segments, l.spokeEnd
	l.segments = nil
	if len(segs) == 0 {
		// Only a click or a cough: say so, or the app would wait for words that never come.
		l.c.emit(map[string]any{"t": "voice", "e": "quiet"})
		return
	}
	// The report is queued behind the phrases, so it runs when their texts have all arrived.
	l.queue(func() {
		l.mu.Lock()
		text, stopped := joined(segs), l.stopped
		l.mu.Unlock()
		if stopped {
			return
		}
		if text == "" {
			l.c.emit(map[string]any{"t": "voice", "e": "quiet"})
			return
		}
		event := map[string]any{"t": "voice", "e": "turn", "text": text, "wait_ms": time.Since(ended).Milliseconds()}
		if l.opts.Realtime1 {
			if tooLong && strings.Contains(text, voicePlaceholder) {
				l.c.emit(map[string]any{"t": "voice", "e": "recognizer_error"})
				l.c.emit(map[string]any{"t": "voice", "e": "quiet"})
				return
			}
			if len(audio) > 0 {
				turn := &spokenTurn{id: rand.Text(), packed: voicepcm.Pack(wav(audio)[44:]), language: l.opts.Language}
				if strings.Contains(text, voicePlaceholder) {
					event["text"] = voicePlaceholder
					turn.needsCaption = true
				}
				l.mu.Lock()
				if l.stopped {
					l.mu.Unlock()
					return
				}
				l.pendingAudio = turn
				l.mu.Unlock()
				event["audio_id"] = turn.id
			}
		}
		l.c.emit(event)
	})
}
