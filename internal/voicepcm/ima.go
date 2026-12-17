// Package voicepcm packs microphone frames for the offline recognizer.
// One phrase is one IMA ADPCM stream, 16 kHz mono, low nibble first.
// Both sides reset the predictor and index to zero for each phrase.
// The listener always supplies whole frames with an even number of samples.
package voicepcm

import "encoding/binary"

const MediaType = "audio/x-caduceus-ima16"

var steps = [...]int{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45, 50, 55, 60, 66, 73,
	80, 88, 97, 107, 118, 130, 143, 157, 173, 190, 209, 230, 253, 279, 307, 337, 371, 408, 449,
	494, 544, 598, 658, 724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845,
	8630, 9493, 10442, 11487, 12635, 13899, 15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

var adjust = [...]int{-1, -1, -1, -1, 2, 4, 6, 8}

type state struct{ value, index int }

func (s *state) advance(code byte) int {
	step := steps[s.index]
	delta := step >> 3
	if code&4 != 0 {
		delta += step
	}
	if code&2 != 0 {
		delta += step >> 1
	}
	if code&1 != 0 {
		delta += step >> 2
	}
	if code&8 != 0 {
		delta = -delta
	}
	s.index = min(len(steps)-1, max(0, s.index+adjust[code&7]))
	s.value = min(32767, max(-32768, s.value+delta))
	return s.value
}

func (s *state) encode(p []byte) byte {
	d := int(int16(binary.LittleEndian.Uint16(p))) - s.value
	var code byte
	if d < 0 {
		code, d = 8, -d
	}
	step := steps[s.index]
	for bit := byte(4); bit > 0; bit >>= 1 {
		if d >= step {
			code |= bit
			d -= step
		}
		step >>= 1
	}
	s.advance(code)
	return code
}

func Pack(pcm []byte) []byte {
	var s state
	out := make([]byte, len(pcm)/4)
	for i := range out {
		lo := s.encode(pcm[4*i:])
		out[i] = lo | s.encode(pcm[4*i+2:])<<4
	}
	return out
}

func Unpack(data []byte) []byte {
	var s state
	pcm := make([]byte, len(data)*4)
	for i, b := range data {
		binary.LittleEndian.PutUint16(pcm[4*i:], uint16(s.advance(b&15)))
		binary.LittleEndian.PutUint16(pcm[4*i+2:], uint16(s.advance(b>>4)))
	}
	return pcm
}
