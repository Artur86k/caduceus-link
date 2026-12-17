package voicepcm

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestSpeechFrames(t *testing.T) {
	samples := make([]byte, 32000)
	for i := 0; i < len(samples)/2; i++ {
		v := 17000*math.Sin(float64(i)*.12) + 5400*math.Sin(float64(i)*.32)
		binary.LittleEndian.PutUint16(samples[2*i:], uint16(int16(v)))
	}
	packed := Pack(samples)
	got := Unpack(packed)
	if len(got) != len(samples) || len(packed) != 8000 || len(Pack(nil)) != 0 {
		t.Fatal("wrong frame size")
	}
	var noise, power float64
	for i := 0; i < len(samples); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(samples[i:])))
		e := float64(int16(binary.LittleEndian.Uint16(got[i:]))) - v
		power += v * v
		noise += e * e
	}
	if snr := 10 * math.Log10(power/noise); snr < 24 {
		t.Fatalf("SNR %.1f dB", snr)
	}
}

func TestIMASteps(t *testing.T) {
	pcm := Unpack([]byte{0x77, 0x0f})
	for i, want := range []int16{11, 41, -22, -13} {
		if got := int16(binary.LittleEndian.Uint16(pcm[2*i:])); got != want {
			t.Fatalf("step %d got %d want %d", i, got, want)
		}
	}
}
