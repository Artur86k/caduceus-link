package core

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"caduceus/internal/aec"
)

// Knowing what the phone itself is saying.
//
// To listen while it speaks, the app must tell its own voice from the user's. It can, because it
// knows exactly which sound it gave to the loudspeaker. The player hands that sound over here as
// it plays it. For every piece of microphone sound, the listener then looks up what was being
// played at that moment and lets the echo canceller take it out.
//
// Both sounds are counted in samples, so they stay in step for as long as the phone talks. Only
// the starting points are matched by the clock, once per answer, and the canceller absorbs the
// few milliseconds that this is off.

// resampler turns sound of any rate into ListenRate, well enough for the canceller's needs.
type resampler struct {
	from int
	hist []int16 // the last input samples, kept across calls
	pos  float64 // position of the next output sample, counted in input samples from hist[0]
}

const resampleTaps = 8 // samples looked at on each side

func (r *resampler) feed(in []int16, out []int16) []int16 {
	if r.from == ListenRate {
		return append(out, in...)
	}
	r.hist = append(r.hist, in...)
	step := float64(r.from) / ListenRate
	cut := math.Min(1, ListenRate/float64(r.from)) * 0.92 // keep clear of what the lower rate cannot carry
	for {
		centre := int(r.pos)
		if centre+resampleTaps >= len(r.hist) {
			break
		}
		var sum, norm float64
		for k := centre - resampleTaps + 1; k <= centre+resampleTaps; k++ {
			if k < 0 {
				continue
			}
			t := r.pos - float64(k)
			w := 0.5 + 0.5*math.Cos(math.Pi*t/resampleTaps) // fade the edges of the window
			s := 1.0
			if t != 0 {
				s = math.Sin(math.Pi*cut*t) / (math.Pi * cut * t)
			}
			sum += float64(r.hist[k]) * s * w
			norm += s * w
		}
		v := sum / norm
		out = append(out, int16(math.Max(-32768, math.Min(32767, v))))
		r.pos += step
	}
	// Forget input that no later output sample will look at.
	if drop := int(r.pos) - resampleTaps; drop > 0 {
		r.hist = r.hist[drop:]
		r.pos -= float64(drop)
	}
	return out
}

// playedSound is what the loudspeaker has been given during the answer being spoken.
type playedSound struct {
	on      bool
	ended   bool
	samples []int16   // at ListenRate
	base    int64     // which sample of the answer samples[0] is
	started time.Time // when the first sample was handed to the loudspeaker
	rs      resampler

	micStart  time.Time // when the microphone frame counted as number 0 began
	micFrames int64
	matched   bool

	// For finding out whether the microphone hears the loudspeaker.
	givenPower float64   // what the loudspeaker was given: sum of squares
	givenCount int       // and how many samples
	heard      []float64 // level of each microphone frame meanwhile
	judged     bool
}

// ListenPlayed is called by the player with every piece of sound it gives to the loudspeaker, in
// order, as 16-bit mono samples at rate. An empty piece means the loudspeaker has stopped.
func (c *Core) ListenPlayed(pcm []byte, rate int) {
	c.mu.Lock()
	l := c.listener
	c.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	p := &l.played
	if len(pcm) < 2 {
		if p.on && !p.ended {
			l.c.emit(map[string]any{"t": "voice", "e": "played_end", "samples": p.base + int64(len(p.samples))})
		}
		p.ended = true
		return
	}
	if !p.on || p.ended {
		*p = playedSound{on: true, started: time.Now(), rs: resampler{from: rate}}
		if l.aec != nil {
			l.aec.Reset()
		}
		l.c.emit(map[string]any{"t": "voice", "e": "played_start", "rate": rate, "first_bytes": len(pcm)})
	}
	if !p.judged {
		for i := 0; i+1 < len(pcm); i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			p.givenPower += v * v
		}
		p.givenCount += len(pcm) / 2
	}
	if l.aec == nil && l.cap == nil {
		return // nobody will ask what was played
	}
	in := make([]int16, len(pcm)/2)
	for i := range in {
		in[i] = int16(binary.LittleEndian.Uint16(pcm[2*i:]))
	}
	p.samples = p.rs.feed(in, p.samples)
}

// playedDuring returns what the loudspeaker was playing while the microphone took its next frame,
// shifted by delay, which is how long sound takes from the app to the loudspeaker and back in
// through the microphone. ok is false when nothing is being played. Called with the lock held.
func (l *listener) playedDuring(delay time.Duration, out []int16) (ok bool) {
	p := &l.played
	if !p.on {
		return false
	}
	if !p.matched {
		p.matched, p.micStart, p.micFrames = true, time.Now().Add(-frameMs*time.Millisecond), 0
	}
	offset := int64((p.micStart.Sub(p.started) - delay) * ListenRate / time.Second)
	first := offset + p.micFrames*frameLen
	if l.cap != nil && p.micFrames%50 == 0 {
		l.c.emit(map[string]any{"t": "voice", "e": "dbg", "first_bytes": first, "samples": p.base + int64(len(p.samples)), "wait_ms": offset})
	}
	p.micFrames++
	for i := range out {
		out[i] = 0
		if k := first + int64(i) - p.base; k >= 0 && k < int64(len(p.samples)) {
			out[i] = p.samples[k]
		}
	}
	// Sound older than a second before this frame is never asked for again.
	if drop := first - ListenRate - p.base; drop > ListenRate {
		if drop > int64(len(p.samples)) {
			drop = int64(len(p.samples))
		}
		p.samples = p.samples[drop:]
		p.base += drop
	}
	// The loudspeaker stopped and the room has gone quiet: back to plain listening.
	if p.ended && first > p.base+int64(len(p.samples))+ListenRate/2 {
		p.on = false
	}
	return true
}

// judgeEcho finds out, at the start of every answer, whether the microphone hears the loudspeaker.
//
// A phone's "voice communication" microphone is supposed to take the loudspeaker's sound out, and
// on many phones it does. On others it does not, and then the app would take its own voice for
// the user's. Nothing but a measurement can tell: how loud is the microphone, compared with what
// the loudspeaker was given, in the first second and a half of an answer, when nobody cuts in yet.
// Called with the lock held, for every microphone frame.
func (l *listener) judgeEcho(f []int16) {
	p := &l.played
	if !l.opts.EchoFree || !p.on || p.ended || p.judged {
		return
	}
	since := time.Since(p.started)
	if since < 400*time.Millisecond {
		return // the sound has not come out of the loudspeaker yet
	}
	p.heard = append(p.heard, rms(f))
	if since < 1600*time.Millisecond {
		return
	}
	p.judged = true
	if p.givenCount == 0 || len(p.heard) < 20 {
		return
	}
	given := math.Sqrt(p.givenPower / float64(p.givenCount))
	if given < 300 {
		return // too little was played to tell
	}
	// The level in the middle, not the average: one short burst that slips through must not count.
	sort.Float64s(p.heard)
	ratio := p.heard[len(p.heard)/2] / given
	leaks := ratio > 0.03
	// Somebody talking over the first moment of an answer looks just like the phone hearing
	// itself. So one such answer only closes the microphone for that answer. Two in a row are
	// taken as proof, and a clean answer in between clears the suspicion.
	if leaks {
		l.leakRuns++
	} else {
		l.leakRuns = 0
	}
	confirmed := l.leakRuns >= 2
	if confirmed {
		l.opts.EchoFree = false // from now on, listen the careful way
	}
	l.c.emit(map[string]any{"t": "voice", "e": "echo", "leaks": leaks, "confirmed": confirmed, "ratio": math.Round(ratio*1000) / 1000})
}

// capture writes what the listener hears to files, for tuning the echo canceller. It is switched
// on by hand during development only and is never on in normal use.
type capture struct {
	mic, played, out *os.File
}

func openCapture(dir string) *capture {
	if dir == "" || os.MkdirAll(dir, 0o700) != nil {
		return nil
	}
	c := &capture{}
	c.mic, _ = os.Create(filepath.Join(dir, "mic.pcm"))
	c.played, _ = os.Create(filepath.Join(dir, "played.pcm"))
	c.out, _ = os.Create(filepath.Join(dir, "out.pcm"))
	return c
}

func (c *capture) write(f *os.File, s []int16) {
	if c == nil || f == nil {
		return
	}
	b := make([]byte, len(s)*2)
	for i, v := range s {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	f.Write(b)
}

func (c *capture) close() {
	if c == nil {
		return
	}
	for _, f := range []*os.File{c.mic, c.played, c.out} {
		if f != nil {
			f.Close()
		}
	}
}

// cancel takes the phone's own voice out of one microphone frame. Called with the lock held.
func (l *listener) cancel(f []int16) []int16 {
	if l.aec == nil && l.cap == nil {
		return f
	}
	ref := make([]int16, frameLen)
	playing := l.playedDuring(time.Duration(l.opts.EchoDelayMs)*time.Millisecond, ref)
	out := f
	if playing && l.aec != nil {
		out = make([]int16, frameLen)
		l.aec.Process(f, ref, out)
	}
	if l.cap != nil {
		l.cap.write(l.cap.mic, f)
		l.cap.write(l.cap.played, ref)
		l.cap.write(l.cap.out, out)
	}
	return out
}

func newCanceller(o ListenOptions) *aec.Canceller {
	if !aec.Available || o.EchoOff {
		return nil
	}
	return aec.New(ListenRate, frameLen, o.EchoTailMs*ListenRate/1000)
}
