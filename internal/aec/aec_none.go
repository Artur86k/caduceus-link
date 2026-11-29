//go:build !android

// Package aec removes the phone's own voice from what its microphone hears, so that the app can
// listen while it speaks. On Android it is the Speex echo canceller; elsewhere, where the code only
// runs for tests, it passes the sound through unchanged.
package aec

// Available says whether a real echo canceller is built into this program.
const Available = false

type Canceller struct{ frame int }

func New(rate, frame, tail int) *Canceller { return &Canceller{frame: frame} }

func (c *Canceller) Process(mic, played, out []int16) { copy(out, mic) }

func (c *Canceller) Reset() {}

func (c *Canceller) Close() {}
