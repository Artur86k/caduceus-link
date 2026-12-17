package core

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"caduceus/internal/voicelang"
)

// Speaking while the answer is still being written.
//
// Hermes has a live speech channel: text goes in, audio comes back. The app could give it a whole
// answer through one channel, and at first it did. But the speech service behind Hermes now and
// then refuses a sentence, and Hermes then drops everything that follows: the voice just stops in
// the middle of an answer.
//
// So the answer is cut into pieces here, a sentence or a few short ones each, and every piece gets
// a channel of its own. A piece that is refused is tried once more, and if that fails too it is
// handed to the phone, which speaks it with its own built-in voice; then Hermes's voice carries on
// with the next piece. The pieces are made ahead of the one being played, so there is no gap.
//
// The service refuses in bursts. After two refusals in a row it is left alone for a while and the
// phone speaks, instead of asking again and again and making the listener wait for each "no".
//
// The same path serves people who prefer the phone's voice for everything: it starts at once and
// needs no speech service at all.
//
// Cutting here also lets the first words be spoken sooner: the first piece is sent off as soon as
// a first sentence, or a first long clause, is complete.

// Voice Lock pins the initial profile and refuses substitutions. With
// Voice Lock off, who reads a piece aloud is decided in this order:
//
//  1. the voice made on the PC, when there is one for the language of the piece;
//  2. Hermes's voice, but only when the user allowed it: by default that is a service on the
//     internet, and nothing is sent there unasked;
//  3. the phone's own voice.
const (
	speakLocalPath  = "/caduceus/speak"        // the voice made on the PC, and nobody else
	speakHermesPath = "/caduceus/speak/hermes" // Hermes's voice: asked only when the user allowed it
	speakOncePath   = "/api/audio/speak"       // the same, for a PC whose agent is from before the local voice
	localVoicePath  = "/caduceus/voice"
)

// localVoice is what the phone knows about the voice made on the PC.
type localVoice struct {
	chosen    map[string]string
	modes     bool
	on        bool
	languages []string
	at        time.Time // when it was found out; zero: never
}

// SetOnlineVoice says whether the user allowed Hermes's voice. It is off until they do: Hermes
// speaks through a service on the internet unless it was set up otherwise, and no text leaves
// the user's own devices for the sake of a voice without their say.
func (c *Core) SetOnlineVoice(on bool) {
	c.mu.Lock()
	c.onlineVoice = on
	c.mu.Unlock()
}

// LocalVoice reports whether the PC has a voice of its own switched on, and for which languages.
// The PC is asked when that was not done lately.
func (c *Core) LocalVoice() (on bool, languages []string) {
	c.mu.Lock()
	known := c.localVoice
	c.mu.Unlock()
	if !known.at.IsZero() && time.Since(known.at) < 3*time.Minute {
		return known.on, known.languages
	}
	var out struct {
		On        bool              `json:"on"`
		Languages []string          `json:"languages"`
		Modes     bool              `json:"synthesis_modes"`
		Chosen    map[string]string `json:"chosen"`
	}
	// A PC whose agent knows nothing of a local voice passes the question on to Hermes, which
	// answers that there is no such page. That is a "no" as well.
	if b, err := c.Get(localVoicePath); err == nil {
		json.Unmarshal(b, &out)
	}
	c.setLocalVoice(out.On, out.Languages, out.Modes, out.Chosen)
	return out.On, out.Languages
}

func (c *Core) setLocalVoice(on bool, languages []string, modes bool, chosen map[string]string) {
	c.mu.Lock()
	c.localVoice = localVoice{on: on, languages: languages, modes: modes, chosen: chosen, at: time.Now()}
	c.mu.Unlock()
}

// piece is one stretch of the answer with the sound made for it.
type piece struct {
	lockFailed bool
	text       string
	audio      [][]byte
	rate       int
	finished   bool
	aloud      bool // Hermes's voice is not available for it: the phone speaks it
}

// What NextAudio hands to the player is not always raw sound. A piece that begins with one of
// these marks is something else. No raw sound starts like this.
var (
	sayMark    = []byte{0, 's', 'a', 'y', 0} // text for the phone to speak with its own voice
	mp3Mark    = []byte{0, 'm', 'p', '3', 0} // a whole piece of speech as MP3
	packedMark = []byte{0, 'p', 'k', 'd', 0} // a whole piece of speech in some other packed format
	// textMark goes in front of a piece of sound and carries its words. The player needs them to
	// know, when it is interrupted, how far into the answer the voice had got.
	textMark = []byte{0, 't', 'x', 't', 0}
)

func marked(b, mark []byte) bool { return len(b) > len(mark) && string(b[:len(mark)]) == string(mark) }

// SetSpeakOnPhone chooses who speaks: the phone with its own voice (true), or Hermes's voice with
// the phone only filling in for what the speech service refuses (false).
func (c *Core) SetSpeakOnPhone(on bool) {
	c.mu.Lock()
	c.speakOnPhone = on
	c.mu.Unlock()
}

type speech struct {
	// A non-nil map forbids fallback, even if Desktop has no voices.
	locked   map[string]string
	narrator string                 // set by the single locked worker before the first synthesis
	inline   *voicelang.InlineAudio // short answer delivered in the model stream, guarded by mu
	c        *Core
	id       int64

	mu      sync.Mutex
	cond    *sync.Cond
	pending string   // text that has arrived and is not cut into a piece yet
	pieces  []*piece // in the order they are spoken
	next    int      // the next piece to make sound for
	playing int      // the piece whose sound is being handed to the player
	done    bool     // no more text will come
	stopped bool
	began   time.Time // when the first text arrived
	slow    bool      // the voice is one of the slow ones: start with very short pieces
	mode    string    // early clause boundaries for the local voice
	refused int       // pieces in a row that the speech service would not speak
	avoid   time.Time // do not ask the speech service before this moment
}

type audioQueue struct {
	mu     sync.Mutex
	chunks [][]byte
	signal chan struct{}
}

func newAudioQueue() *audioQueue { return &audioQueue{signal: make(chan struct{}, 1)} }

func (q *audioQueue) push(b []byte) {
	q.mu.Lock()
	q.chunks = append(q.chunks, b)
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

func (q *audioQueue) clear() {
	q.mu.Lock()
	q.chunks = nil
	q.mu.Unlock()
}

func (q *audioQueue) pop(wait time.Duration) ([]byte, bool) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		q.mu.Lock()
		if len(q.chunks) > 0 {
			b := q.chunks[0]
			q.chunks = q.chunks[1:]
			q.mu.Unlock()
			return b, true
		}
		q.mu.Unlock()
		select {
		case <-q.signal:
		case <-t.C:
			return nil, false
		}
	}
}

// NextAudio waits up to wait for the next piece of speech. It is raw sound, 16-bit mono samples at
// the rate named in the "start" event, unless it begins with one of the marks above. The app's
// player thread calls it in a loop.
func (c *Core) NextAudio(wait time.Duration) ([]byte, bool) { return c.audio.pop(wait) }

// SpeakStart gets ready to speak one answer. An answer that is still being spoken is stopped first.
//
// Events that follow, all with "t":"speech":
//
//	{"e":"start","rate":24000,"channels":1}   sound is about to arrive through NextAudio
//	{"e":"piece","wait_ms":900,"chars":42}    the first piece: how long its sound took to come
//	{"e":"phone","chars":35}                  a stretch of text is spoken by the phone's own voice
//	{"e":"end"}                               everything was spoken and delivered
//	{"e":"fallback"}                          nothing at all could be spoken this way
//	{"e":"locked_error"}                      the chosen speaker failed, no substitution
func (c *Core) SpeakStart() error {
	c.SpeakStop()
	c.mu.Lock()
	sess := c.sess
	c.mu.Unlock()
	if sess == nil || sess.Closed() {
		return errors.New("not connected to the PC")
	}
	c.mu.Lock()
	never := c.voiceKnownAt.IsZero()
	online, onPhone := c.onlineVoice && !c.voiceLock, c.speakOnPhone
	c.mu.Unlock()
	local := false
	if !onPhone {
		local, _ = c.LocalVoice() // asked once in a while; otherwise remembered
	}
	if never && online && !onPhone {
		c.voiceForSpeech() // once per start of the app: how to cut the answer depends on the voice
	}
	c.mu.Lock()
	c.speechSeq++
	sp := &speech{c: c, id: c.speechSeq, slow: online && !local && !onPhone && strings.Contains(c.voiceKnown, "Multilingual")}
	sp.locked = c.lockedVoices()
	if local && c.localVoice.modes {
		sp.mode = c.voiceMode
	}
	sp.cond = sync.NewCond(&sp.mu)
	c.speech = sp
	c.mu.Unlock()
	c.audio.clear()
	if online && !onPhone && sp.locked == nil {
		go c.voiceForSpeech() // find out which voice speaks, if that is not known: the pieces depend on it
	}
	go sp.maker()
	if sp.locked == nil {
		go sp.maker() // a locked stream uses one ordered worker and stops on the first failure
	}
	go sp.feeder()
	return nil
}

func (c *Core) currentSpeech(sp *speech) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.speech == sp
}

func (c *Core) openSpeech() *speech {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.speech
}

// SpeakText adds words to the answer being spoken. Pieces of a sentence may come in any size.
func (c *Core) SpeakText(text string) error {
	sp := c.openSpeech()
	if sp == nil {
		return errors.New("nothing is being spoken")
	}
	if text == "" {
		return nil
	}
	sp.mu.Lock()
	if sp.began.IsZero() {
		sp.began = time.Now()
	}
	sp.pending += text
	sp.cut(false)
	sp.mu.Unlock()
	sp.cond.Broadcast()
	return nil
}

// SpeakDone says that the answer is complete. What is left is spoken, then the "end" event follows.
func (c *Core) SpeakDone() error {
	sp := c.openSpeech()
	if sp == nil {
		return errors.New("nothing is being spoken")
	}
	sp.mu.Lock()
	sp.cut(true)
	sp.done = true
	sp.mu.Unlock()
	sp.cond.Broadcast()
	return nil
}

// SpeakStop silences Hermes at once and throws away sound that has not been played yet.
func (c *Core) SpeakStop() {
	c.mu.Lock()
	sp := c.speech
	c.speech = nil
	c.mu.Unlock()
	c.audio.clear()
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.stopped = true
	sp.mu.Unlock()
	sp.cond.Broadcast()
}

// ---- cutting the answer into pieces ----

// How long a piece should be at least, counted in letters, and from which length on a piece
// without a full stop is cut at a comma instead.
//
// The first pieces are short and grow step by step. Some voices are made no faster than they are
// spoken, and Hermes hands a piece over only when all of it is made: a long first piece would mean
// a long silence before the first word, and a long second piece a gap after it. Later there is
// sound in hand, and whole sentences sound better than fragments.
//
// words is the length from which a piece is cut between two words even without any punctuation.
var pieceSizes = []struct{ least, clause, words int }{
	{12, 34, 420}, {28, 70, 420}, {50, 120, 420}, {80, 260, 420},
}

// The multilingual voices are made about as fast as they are spoken (measured: two to five
// seconds for one sentence, where other voices need about one). With them every letter in the
// first piece is time the listener waits, so the first pieces are a few words each, cut between
// words if need be. It costs a little melody at the start and saves seconds.
var slowPieceSizes = []struct{ least, clause, words int }{
	{10, 16, 26}, {20, 40, 55}, {36, 80, 110}, {60, 160, 240}, {80, 260, 420},
}

func pieceSize(n int, slow bool) (least, clause, words int) {
	sizes := pieceSizes
	if slow {
		sizes = slowPieceSizes
	}
	if n >= len(sizes) {
		n = len(sizes) - 1
	}
	return sizes[n].least, sizes[n].clause, sizes[n].words
}

// cut takes whole pieces off the front of the text that has arrived. final means that no more
// text will come, so the rest is a piece too. Called with the lock held.
func (s *speech) cut(final bool) {
	for {
		r := []rune(s.pending)
		n := cutPoint(r, len(s.pieces), s.slow, s.mode)
		if n <= 0 {
			break
		}
		s.add(string(r[:n]))
		s.pending = string(r[n:])
	}
	if final {
		s.add(s.pending)
		s.pending = ""
	}
}

func (s *speech) add(text string) {
	text = strings.TrimSpace(text)
	if !sayable(text) {
		return
	}
	s.pieces = append(s.pieces, &piece{text: text})
}

// sayable reports whether there is anything in the text to pronounce.
func sayable(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func unspaced(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r)
}

// cutPoint returns how many characters from the front make a piece, or 0 when the text has to
// grow first. A piece ends where a sentence ends, once it is long enough.
func cutPoint(r []rune, made int, slow bool, mode string) int {
	if made == 0 && mode == "realtime" && len(r) <= 168 && voicelang.ShortReply(string(r)) {
		return 0
	}
	least, clause, words := pieceSize(made, slow)
	// Begin synthesis before a long opening sentence is complete. Keep later
	// pieces long enough for the voice to preserve its cadence.
	if made == 0 {
		switch mode {
		case "realtime":
			// Keep short, single-sentence answers intact for inline audio.
			least, clause, words = 6, 14, 46
		case "fast":
			least, clause, words = 9, 17, 30
		case "balanced":
			least, clause, words = 12, 24, 48
		}
	}
	weight := 0 // letters so far; a Chinese or Japanese character says as much as two or three letters
	lastClause, lastSpace := 0, 0
	for i, ch := range r {
		if unspaced(ch) {
			weight += 3
		} else {
			weight++
		}
		switch {
		case ch == '\n':
			if weight >= least {
				return i + 1
			}
		case strings.ContainsRune("。！？", ch):
			if weight >= least {
				return i + 1
			}
		case strings.ContainsRune(".!?…", ch):
			// The end of a sentence only if a space follows, and not the dot of "3." or "1.5".
			if i+1 < len(r) && unicode.IsSpace(r[i+1]) && !(ch == '.' && i > 0 && unicode.IsDigit(r[i-1])) && weight >= least {
				return i + 1
			}
		case strings.ContainsRune("，；：、", ch):
			lastClause = i + 1
		case strings.ContainsRune(",;:", ch) || ch == '—' || ch == '–':
			if i+1 < len(r) && unicode.IsSpace(r[i+1]) {
				lastClause = i + 1
			}
		case unicode.IsSpace(ch):
			lastSpace = i
		}
		if weight >= clause && lastClause >= least {
			return lastClause
		}
		if weight >= words && lastSpace >= least {
			return lastSpace
		}
	}
	return 0
}

// ---- making the sound ----

// maker takes one piece after another and has Hermes speak it. It stays only a little ahead of
// the piece being played, so that an answer that is interrupted does not cost much work.
func (s *speech) maker() {
	for {
		s.mu.Lock()
		for !s.stopped && !(s.next < len(s.pieces) && s.next <= s.playing+2) && !(s.done && s.next >= len(s.pieces)) {
			s.cond.Wait()
		}
		if s.stopped || s.next >= len(s.pieces) {
			s.mu.Unlock()
			return
		}
		p := s.pieces[s.next]
		first := s.next == 0
		began := s.began
		s.next++
		s.mu.Unlock()

		s.c.mu.Lock()
		onPhone, online := s.c.speakOnPhone, s.c.onlineVoice
		s.c.mu.Unlock()

		spoken := false
		if s.locked != nil || !onPhone {
			spoken = s.sayLocally(p, first, began) // the voice made on the PC goes first
		}
		if s.locked != nil && !spoken {
			s.mu.Lock()
			p.lockFailed, p.finished = true, true
			s.mu.Unlock()
			s.cond.Broadcast()
			return
		}

		// Hermes's voice is asked only when the user allowed it. A voice does not read every
		// script either: text it cannot read is not even offered to it.
		hermes := !spoken && !onPhone && online
		resting, fits := false, false
		if hermes {
			s.mu.Lock()
			resting = time.Now().Before(s.avoid)
			s.mu.Unlock()
			fits = voiceReads(s.c.voiceForSpeech(), p.text)
		}
		if hermes && !resting && fits {
			spoken = s.say(p, p.text, first, began)
			if !spoken {
				time.Sleep(500 * time.Millisecond) // once more after a breath: sometimes it is only a hiccup
				spoken = s.say(p, p.text, false, began)
			}
		}
		if !spoken && hermes && fits && !s.c.phoneCanSay(p.text) {
			// The service said no, and the phone has no voice for this language. Nobody else can
			// say it, so the service is asked a few more times, with a pause: its refusals pass.
			for try := 0; try < 3 && !spoken; try++ {
				time.Sleep(2 * time.Second)
				s.mu.Lock()
				stopped := s.stopped
				s.mu.Unlock()
				if stopped {
					break
				}
				spoken = s.say(p, p.text, false, began)
			}
		}
		s.mu.Lock()
		if spoken {
			s.refused = 0
		} else {
			p.aloud = true
			if hermes && !resting && fits {
				s.refused++
				if s.refused >= 2 {
					s.avoid = time.Now().Add(30 * time.Second)
					s.refused = 0
				}
			}
		}
		p.finished = true
		stopped := s.stopped
		s.mu.Unlock()
		s.cond.Broadcast()
		if !spoken && !onPhone && !stopped {
			s.c.emit(map[string]any{"t": "speech", "e": "phone", "chars": len([]rune(p.text))})
		}
	}
}

// say has Hermes speak one stretch of text and adds the sound to the piece. It returns false when
// no sound came at all.
//
// The sound is fetched the way the speech service made it, as MP3, and the phone turns it into
// sound itself. Hermes also offers the same speech as raw sound, which needs no decoding, but that
// is eight times as much to send: 2.9 MB for a minute of speech instead of about 0.4. On a mobile
// connection that matters, and it starts no later, since a piece is only handed over when all of
// it has been made either way.
func (s *speech) say(p *piece, text string, report bool, began time.Time) bool {
	body, _ := json.Marshal(map[string]string{"text": text})
	answer, err := s.c.hermesSpeech(body)
	if err != nil {
		return false
	}
	return s.take(p, answer, text, report, began)
}

// hermesSpeech asks Hermes's voice for speech. It is for callers that have made sure the user
// allowed that voice.
func (c *Core) hermesSpeech(body []byte) ([]byte, error) {
	c.mu.Lock()
	path := speakHermesPath
	if c.plainSpeak {
		path = speakOncePath
	}
	c.mu.Unlock()
	answer, err := c.PostJSON(path, body)
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound && path == speakHermesPath {
		// The agent on the PC is from before the local voice and does not know this path:
		// Hermes's voice is asked at its own.
		c.mu.Lock()
		c.plainSpeak = true
		c.mu.Unlock()
		answer, err = c.PostJSON(speakOncePath, body)
	}
	return answer, err
}

func (c *Core) SetVoiceProfiles(profiles map[string]string) {
	c.mu.Lock()
	c.voiceProfiles = profiles
	c.mu.Unlock()
}

func (c *Core) SetVoiceMode(mode string) {
	c.mu.Lock()
	c.voiceMode = mode
	c.mu.Unlock()
}

func (c *Core) SetVoiceLock(on bool) {
	c.mu.Lock()
	c.voiceLock = on
	c.mu.Unlock()
}

// Snapshot at the start of an answer. Missing selections must not silently
// become another speaker. Only the phone's explicit local TTS setting wins.
// Caller holds c.mu.
func (c *Core) lockedVoices() map[string]string {
	if !c.voiceLock || c.speakOnPhone {
		return nil
	}
	voices := make(map[string]string)
	if c.localVoice.on && c.localVoice.modes {
		for lang, id := range c.localVoice.chosen {
			voices[lang] = id
		}
		for lang, id := range c.voiceProfiles {
			voices[lang] = id
		}
	}
	return voices
}

// localSpeech asks the voice made on the PC for speech. It returns nil without an error when
// the PC has no voice for the text.
func (c *Core) localSpeech(text string, binary bool, voices map[string]string, mode string) ([]byte, error) {
	if voices != nil {
		return c.pinnedSpeech(text, binary, voices[voicelang.Narrator(text)], mode)
	}
	if on, _ := c.LocalVoice(); !on {
		return nil, nil
	}
	c.mu.Lock()
	profiles, modes := c.voiceProfiles, c.localVoice.modes
	c.mu.Unlock()
	payload := map[string]any{"text": text}
	if len(profiles) > 0 {
		payload["profiles"] = profiles
	}
	if modes {
		payload["mode"], payload["binary"] = mode, binary
	}
	return c.askLocalVoice(payload)
}

// The preview route already enforces an exact installed profile, without
// splitting foreign words off or using the PC's previous language.
func (c *Core) pinnedSpeech(text string, binary bool, id, mode string) ([]byte, error) {
	if id == "" {
		return nil, ErrNoVoice
	}
	return c.askLocalVoice(map[string]any{"text": text, "preview": id, "mode": mode, "binary": binary})
}

func (c *Core) askLocalVoice(payload map[string]any) ([]byte, error) {
	body, _ := json.Marshal(payload)
	answer, err := c.PostJSON(speakLocalPath, body)
	if err != nil {
		return nil, err
	}
	var out struct {
		None string `json:"none"`
	}
	if json.Unmarshal(answer, &out) == nil && out.None != "" {
		if out.None == "off" {
			c.setLocalVoice(false, nil, false, nil) // switched off on the PC a moment ago: no need to ask again soon
		}
		return nil, nil
	}
	return answer, nil
}

// sayLocally has the voice made on the PC speak a piece. It returns false when the PC has no
// voice for it, which is no failure: somebody else speaks then.
func (s *speech) sayLocally(p *piece, report bool, began time.Time) bool {
	var answer []byte
	var err error
	if s.locked != nil {
		if report {
			s.narrator = s.locked[voicelang.Narrator(p.text)]
			s.mu.Lock()
			a := s.inline
			s.inline = nil
			s.mu.Unlock()
			if a != nil && a.Text == p.text && a.Voice == s.narrator {
				s.c.emit(map[string]any{"t": "speech", "e": "inline"})
				return s.appendSound(p, a.MP3, mp3Mark, p.text, report, began)
			}
		}
		answer, err = s.c.pinnedSpeech(p.text, true, s.narrator, s.mode)
	} else {
		answer, err = s.c.localSpeech(p.text, true, nil, s.mode)
	}
	if err != nil || answer == nil {
		return false
	}
	if len(answer) >= 200 && answer[0] == 0xff && answer[1]&0xe0 == 0xe0 {
		return s.appendSound(p, answer, mp3Mark, p.text, report, began)
	}
	return s.take(p, answer, p.text, report, began)
}

// take adds the sound in an answer to the piece. It returns false when there is none in it.
func (s *speech) take(p *piece, answer []byte, text string, report bool, began time.Time) bool {
	var out struct {
		DataURL string `json:"data_url"`
	}
	if json.Unmarshal(answer, &out) != nil {
		return false
	}
	head, data, found := strings.Cut(out.DataURL, ",")
	if !found || !strings.Contains(head, "base64") {
		return false
	}
	sound, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(sound) < 200 {
		return false
	}
	mark := mp3Mark
	if !strings.Contains(head, "audio/mpeg") && !strings.Contains(head, "audio/mp3") {
		mark = packedMark // some other packed format: the phone finds out which
	}
	return s.appendSound(p, sound, mark, text, report, began)
}

func (s *speech) appendSound(p *piece, sound, mark []byte, text string, report bool, began time.Time) bool {
	c := s.c
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return true // not a failure: nobody wants the sound any more
	}
	p.audio = append(p.audio, append(append([]byte{}, mark...), sound...))
	if p.rate == 0 {
		p.rate = 24000
	}
	s.mu.Unlock()
	s.cond.Broadcast()
	if report && !began.IsZero() {
		c.emit(map[string]any{"t": "speech", "e": "piece", "wait_ms": time.Since(began).Milliseconds(), "chars": len([]rune(text)), "bytes": len(sound)})
	}
	return true
}

// feeder hands the sound to the player, piece after piece in the order of the text.
func (s *speech) feeder() {
	c := s.c
	sent, heard := 0, false
	var pushed time.Duration // how much sound has been handed over
	var since time.Time      // when the first of it was
	for {
		s.mu.Lock()
		for !s.stopped {
			if s.playing < len(s.pieces) {
				if p := s.pieces[s.playing]; sent < len(p.audio) || p.finished {
					break
				}
			} else if s.done {
				break
			}
			s.cond.Wait()
		}
		if s.stopped {
			s.mu.Unlock()
			return
		}
		failed := s.playing < len(s.pieces) && s.pieces[s.playing].lockFailed
		if failed || s.playing >= len(s.pieces) { // every available piece has been handed over
			s.stopped = true
			s.mu.Unlock()
			c.mu.Lock()
			if c.speech != s {
				c.mu.Unlock()
				return
			}
			c.speech = nil
			c.mu.Unlock()
			if failed {
				c.emit(map[string]any{"t": "speech", "e": "locked_error"})
			} else if heard {
				c.emit(map[string]any{"t": "speech", "e": "end"})
			} else {
				c.emit(map[string]any{"t": "speech", "e": "fallback"})
			}
			return
		}
		p := s.pieces[s.playing]
		out := p.audio[sent:]
		announce := sent == 0 && len(out) > 0 // the first sound of this piece: its words go first
		sent = len(p.audio)
		rate := p.rate
		over := p.finished
		words := 0
		if over && p.aloud && len(p.audio) == 0 {
			// Text instead of sound: the player gives it to the phone's own voice, in its turn.
			out = [][]byte{append(append([]byte{}, sayMark...), p.text...)}
			words = len([]rune(p.text))
		}
		if over {
			p.audio = nil // handed over: no need to keep it
			s.playing++
			sent = 0
		}
		s.mu.Unlock()
		if over {
			s.cond.Broadcast() // the makers may go one piece further
		}
		if len(out) == 0 {
			continue
		}
		if !c.currentSpeech(s) {
			return
		}
		if rate <= 0 {
			rate = 24000
		}
		if !heard {
			heard = true
			since = time.Now()
			c.emit(map[string]any{"t": "speech", "e": "start", "rate": rate, "channels": 1})
		}
		if announce && words == 0 {
			c.audio.push(append(append([]byte{}, textMark...), p.text...))
		}
		for _, b := range out {
			c.audio.push(b)
			if words > 0 {
				pushed += time.Duration(words) * time.Second / 14 // about how long the phone takes to say it
			} else if marked(b, mp3Mark) || marked(b, packedMark) {
				pushed += time.Duration(len(b)) * time.Second / 6000 // packed speech: about 6 KB a second
			} else {
				pushed += time.Duration(len(b)/2) * time.Second / time.Duration(rate)
			}
		}
		// Do not run far ahead of what can have been played: a long answer would otherwise sit
		// in memory as sound, and be made for nothing if the user cuts in.
		for pushed-time.Since(since) > 12*time.Second {
			time.Sleep(200 * time.Millisecond)
			s.mu.Lock()
			stopped := s.stopped
			s.mu.Unlock()
			if stopped {
				return
			}
		}
	}
}
