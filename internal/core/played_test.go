package core

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tone(rate, n int, phase *float64) []byte {
	b := make([]byte, n*2)
	for i := 0; i < n; i++ {
		*phase += 2 * math.Pi * 440 / float64(rate)
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(8000*math.Sin(*phase))))
	}
	return b
}

// What the loudspeaker is given must come back out, in step with the microphone, at the listener's rate.
func TestPlayedSoundIsLinedUpWithTheMicrophone(t *testing.T) {
	dir := t.TempDir()
	c := New(t.TempDir(), nil)
	c.ListenStart(ListenOptions{CaptureDir: dir, EchoOff: true})
	var phase float64
	silence := make([]byte, frameLen*2)
	for i := 0; i < 100; i++ { // two seconds, 20 ms at a time, like the phone does
		c.ListenPlayed(tone(24000, 480, &phase), 24000)
		c.ListenPush(silence)
		time.Sleep(time.Millisecond)
	}
	c.ListenPlayed(nil, 24000)
	c.ListenStop()
	b, err := os.ReadFile(filepath.Join(dir, "played.pcm"))
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for i := 0; i+1 < len(b); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(b[i:])))
		sum += v * v
	}
	level := math.Sqrt(sum / float64(len(b)/2))
	if len(b) != 100*frameLen*2 {
		t.Fatalf("recorded %d bytes, want %d", len(b), 100*frameLen*2)
	}
	// A sine of height 8000 has a level of about 5650. The very start and end may be missing.
	if level < 4500 || level > 6000 {
		t.Fatalf("played sound came back at level %.0f, want about 5650", level)
	}
}
