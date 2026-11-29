//go:build android

// Command aectest runs the echo canceller over a recording, on the phone itself, to see how much
// of the phone's own voice it removes. It is a development tool and is not part of the app.
//
//	aectest MIC.pcm PLAYED.pcm OUT.pcm DELAY_MS TAIL_MS
//
// MIC is what the microphone heard and PLAYED what the loudspeaker was given, both 16-bit mono at
// 16 kHz and starting at the same moment. DELAY is how much later than given the sound is heard.
package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"strconv"

	"caduceus/internal/aec"
)

func load(path string) []int16 {
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	s := make([]int16, len(b)/2)
	for i := range s {
		s[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return s
}

func power(s []int16) float64 {
	var p float64
	for _, v := range s {
		p += float64(v) * float64(v)
	}
	return p/float64(len(s)) + 1
}

func main() {
	if len(os.Args) != 6 {
		fmt.Println("usage: aectest MIC.pcm PLAYED.pcm OUT.pcm DELAY_MS TAIL_MS")
		os.Exit(2)
	}
	mic, played := load(os.Args[1]), load(os.Args[2])
	delayMs, _ := strconv.Atoi(os.Args[4])
	tailMs, _ := strconv.Atoi(os.Args[5])
	const rate, frame = 16000, 320
	delay := delayMs * rate / 1000
	c := aec.New(rate, frame, tailMs*rate/1000)
	defer c.Close()

	out := make([]int16, 0, len(mic))
	ref, o := make([]int16, frame), make([]int16, frame)
	var micP, outP, refP float64
	sec := 0
	for at := 0; at+frame <= len(mic); at += frame {
		for i := range ref {
			ref[i] = 0
			if j := at + i - delay; j >= 0 && j < len(played) {
				ref[i] = played[j]
			}
		}
		c.Process(mic[at:at+frame], ref, o)
		out = append(out, o...)
		micP += power(mic[at : at+frame])
		outP += power(o)
		refP += power(ref)
		if (at/frame+1)%50 == 0 {
			fmt.Printf("second %3d: played %5.0f  mic %5.0f  after %5.0f  removed %5.1f dB\n", sec,
				math.Sqrt(refP/50), math.Sqrt(micP/50), math.Sqrt(outP/50), 10*math.Log10(micP/outP))
			micP, outP, refP = 0, 0, 0
			sec++
		}
	}
	b := make([]byte, len(out)*2)
	for i, v := range out {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	os.WriteFile(os.Args[3], b, 0o644)
}
