package core

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func steady(level float64, ms int) []int16 {
	out := make([]int16, ListenRate*ms/1000)
	for i := range out {
		out[i] = int16(level * math.Sqrt2 * math.Sin(float64(i)*2*math.Pi*220/ListenRate))
	}
	return out
}

func TestLoudest(t *testing.T) {
	// A short loud word in a long quiet phrase: the word decides, not the average.
	sound := append(steady(20, 1500), steady(3000, 300)...)
	sound = append(sound, steady(20, 1500)...)
	if got := loudest(sound); got < 2800 || got > 3200 {
		t.Errorf("loudest = %.0f, want about 3000", got)
	}
	if got := loudest(steady(500, 60)); got < 450 || got > 550 {
		t.Errorf("loudest of a sound shorter than the window = %.0f, want about 500", got)
	}
	if got := loudest(nil); got != 0 {
		t.Errorf("loudest of nothing = %.0f", got)
	}
}

func TestLoudEnough(t *testing.T) {
	usual := usualOf([]float64{4500, 6800, 5000}) // a speaker at a desk
	if usual != 5000 {
		t.Fatalf("usual = %.0f, want the middle one", usual)
	}
	for _, c := range []struct {
		level     float64
		overVoice bool
		want      bool
		what      string
	}{
		{190, true, false, "what the phone left of its own voice, heard as a polite phrase"},
		{390, true, false, "a louder burst of the same"},
		{2200, true, true, "the speaker cutting in"},
		{1100, true, true, "the speaker cutting in, turned down by the phone"},
		{700, false, true, "the speaker after putting the phone down, in silence"},
		{335, false, false, "a rustle in silence, heard as a polite phrase"},
		{170, false, false, "a fainter rustle in silence"},
	} {
		if got := loudEnough(c.level, usual, c.overVoice); got != c.want {
			t.Errorf("%s: level %.0f of usual %.0f, over the voice %v: got %v", c.what, c.level, usual, c.overVoice, got)
		}
	}
	// Nothing is known about the speaker yet.
	if !loudEnough(60, 0, false) {
		t.Error("the first words of a conversation must pass however quiet")
	}
	if loudEnough(120, 0, true) || !loudEnough(900, 0, true) {
		t.Error("over the voice, with no speaker known yet, only a clear sound passes")
	}
}

// TestReplay runs a diagnostic recording of the app through the listener and prints what the
// listener makes of it. It is a tool for tuning, not a check: recordings hold a person's voice
// and are not part of the project. Use: CADUCEUS_REPLAY=folder go test ./internal/core -run Replay -v
//
// Turning speech into text is replaced by a guess: a phrase has words if it is louder than
// CADUCEUS_REPLAY_WORDS (900 if not given).
func TestReplay(t *testing.T) {
	dir := os.Getenv("CADUCEUS_REPLAY")
	if dir == "" {
		t.Skip("no recording given")
	}
	words := 900.0
	if v, err := strconv.ParseFloat(os.Getenv("CADUCEUS_REPLAY_WORDS"), 64); err == nil {
		words = v
	}
	raw, err := os.ReadFile(filepath.Join(dir, "mic.wav"))
	if err != nil {
		t.Fatal(err)
	}
	raw = raw[44:]
	mic := make([]int16, len(raw)/2)
	for i := range mic {
		mic[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
	}
	// When each byte of the microphone arrived.
	var atBytes, atNs []float64
	idx, _ := os.ReadFile(filepath.Join(dir, "mic.idx"))
	for _, line := range strings.Split(string(idx), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			b, _ := strconv.ParseFloat(f[0], 64)
			n, _ := strconv.ParseFloat(f[1], 64)
			atBytes, atNs = append(atBytes, b), append(atNs, n)
		}
	}
	sampleAt := func(ns float64) int {
		i := sort.SearchFloat64s(atNs, ns)
		if i == 0 {
			return 0
		}
		if i >= len(atNs) {
			return len(mic)
		}
		share := (ns - atNs[i-1]) / (atNs[i] - atNs[i-1])
		return int((atBytes[i-1] + share*(atBytes[i]-atBytes[i-1])) / 2)
	}
	// When the app itself was speaking, and what the clock said.
	type span struct{ from, to int }
	var speaking []span
	var clockNs float64
	var clockText string
	ev, err := os.Open(filepath.Join(dir, "events.txt"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(ev)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 3)
		if len(f) < 3 {
			continue
		}
		ns, err := strconv.ParseFloat(f[1], 64)
		if err != nil {
			continue
		}
		if clockText == "" {
			clockText, clockNs = f[0], ns
		}
		switch {
		case strings.HasPrefix(f[2], "voice/played_start"):
			speaking = append(speaking, span{sampleAt(ns), len(mic)})
		case strings.HasPrefix(f[2], "voice/played_end") && len(speaking) > 0:
			speaking[len(speaking)-1].to = sampleAt(ns)
		}
	}
	ev.Close()
	h, _ := strconv.Atoi(clockText[0:2])
	m, _ := strconv.Atoi(clockText[3:5])
	s, _ := strconv.ParseFloat(clockText[6:], 64)
	clock := func(sample int) string {
		// the clock at a sample: from the first event, by the microphone's own index
		i := sort.SearchFloat64s(atBytes, float64(sample*2))
		if i >= len(atNs) {
			i = len(atNs) - 1
		}
		at := float64(h*3600+m*60) + s + (atNs[i]-clockNs)/1e9
		return strconv.Itoa(int(at)/3600) + ":" + strconv.Itoa(100 + int(at)/60%60)[1:] + ":" + strconv.Itoa(100 + int(at)%60)[1:]
	}

	sink := &replaySink{}
	c := New(t.TempDir(), sink)
	l := &listener{c: c, opts: ListenOptions{PhraseGapMs: 500, TurnGapMs: 1100, EchoFree: true, EchoOff: true}, work: make(chan func(), 64)}
	now := 0
	l.hear = func(b []byte) (string, error) {
		pcm := b[44:]
		x := make([]int16, len(pcm)/2)
		for i := range x {
			x[i] = int16(binary.LittleEndian.Uint16(pcm[2*i:]))
		}
		level := loudest(x)
		verdict := "taken as no words"
		text := ""
		if level >= words {
			verdict, text = "taken as words", "words"
		}
		t.Logf("%s  LOOKED UP  over the voice %-5v  level %5.0f  usual %5.0f  %s", clock(now), l.overVoice, level, usualOf(l.usual), verdict)
		return text, nil
	}
	lookups, faint := 0, 0
	deafUntil, wasLoud, next := 0, false, 0
	for now = 0; now+frameLen <= len(mic); now += frameLen {
		for next < len(speaking) && speaking[next].to <= now {
			next++
		}
		loud := next < len(speaking) && speaking[next].from <= now
		if loud && !wasLoud && !l.inSpeech {
			deafUntil = now + ListenRate*1800/1000
		}
		wasLoud, l.loud = loud, loud
		if now >= deafUntil {
			l.frame(mic[now : now+frameLen])
		}
		for len(l.work) > 0 {
			(<-l.work)()
			lookups++
		}
		for _, e := range sink.take() {
			if strings.Contains(e, `"e":"faint"`) {
				faint++
				t.Logf("%s  too quiet, not looked up  %s", clock(now), e)
			}
		}
	}
	t.Logf("jobs for the recogniser: %d, sounds turned away as too quiet: %d", lookups, faint)
}

type replaySink struct{ events []string }

func (s *replaySink) Event(e string) { s.events = append(s.events, e) }
func (s *replaySink) take() []string { e := s.events; s.events = nil; return e }
