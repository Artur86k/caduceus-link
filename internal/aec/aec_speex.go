//go:build android

package aec

/*
#cgo CFLAGS: -DFLOATING_POINT -DUSE_SMALLFT -DEXPORT= -O2 -I${SRCDIR}/../../third_party/speexdsp/include -I${SRCDIR}/../../third_party/speexdsp/libspeexdsp
#cgo LDFLAGS: -lm
#include <speex/speex_echo.h>
#include <speex/speex_preprocess.h>
*/
import "C"

import "unsafe"

// Available says whether a real echo canceller is built into this program.
const Available = true

// Canceller removes the phone's own voice from what its microphone hears.
// It is the Speex echo canceller followed by Speex's filter for what the canceller leaves over.
type Canceller struct {
	echo  *C.SpeexEchoState
	clean *C.SpeexPreprocessState
	frame int
}

// New makes a canceller for frames of frame samples at rate samples per second. tail is how far
// back, in samples, the echo of a sound may arrive after the sound was played.
func New(rate, frame, tail int) *Canceller {
	c := &Canceller{frame: frame}
	c.echo = C.speex_echo_state_init(C.int(frame), C.int(tail))
	r := C.int(rate)
	C.speex_echo_ctl(c.echo, C.SPEEX_ECHO_SET_SAMPLING_RATE, unsafe.Pointer(&r))
	c.clean = C.speex_preprocess_state_init(C.int(frame), C.int(rate))
	C.speex_preprocess_ctl(c.clean, C.SPEEX_PREPROCESS_SET_ECHO_STATE, unsafe.Pointer(c.echo))
	off := C.int(0)
	C.speex_preprocess_ctl(c.clean, C.SPEEX_PREPROCESS_SET_DENOISE, unsafe.Pointer(&off))
	C.speex_preprocess_ctl(c.clean, C.SPEEX_PREPROCESS_SET_AGC, unsafe.Pointer(&off))
	// How hard to press down what is left of the echo, in dB: while only the phone talks, and
	// while the user talks over it. The second is gentler, so the user's voice survives.
	quiet, both := C.int(-45), C.int(-18)
	C.speex_preprocess_ctl(c.clean, C.SPEEX_PREPROCESS_SET_ECHO_SUPPRESS, unsafe.Pointer(&quiet))
	C.speex_preprocess_ctl(c.clean, C.SPEEX_PREPROCESS_SET_ECHO_SUPPRESS_ACTIVE, unsafe.Pointer(&both))
	return c
}

// Process takes one frame from the microphone and the frame that was played at that moment, and
// writes the microphone frame with the played sound removed to out. All three hold frame samples.
func (c *Canceller) Process(mic, played, out []int16) {
	if len(mic) != c.frame || len(played) != c.frame || len(out) != c.frame {
		copy(out, mic)
		return
	}
	C.speex_echo_cancellation(c.echo, (*C.spx_int16_t)(unsafe.Pointer(&mic[0])), (*C.spx_int16_t)(unsafe.Pointer(&played[0])),
		(*C.spx_int16_t)(unsafe.Pointer(&out[0])))
	C.speex_preprocess_run(c.clean, (*C.spx_int16_t)(unsafe.Pointer(&out[0])))
}

// Reset forgets what the canceller has learned about the room.
func (c *Canceller) Reset() { C.speex_echo_state_reset(c.echo) }

// Close frees the canceller.
func (c *Canceller) Close() {
	if c.echo != nil {
		C.speex_preprocess_state_destroy(c.clean)
		C.speex_echo_state_destroy(c.echo)
		c.echo, c.clean = nil, nil
	}
}
