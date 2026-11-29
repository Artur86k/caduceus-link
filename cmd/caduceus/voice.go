package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"caduceus/internal/core"
)

// startCore connects the way the phone app does and waits until the link is up.
func startCore(dir string, events chatSink) (*core.Core, error) {
	c := core.New(dir, events)
	if err := c.Start(); err != nil {
		return nil, err
	}
	deadline := time.After(60 * time.Second)
	for {
		select {
		case e := <-events:
			if e["t"] == "state" && e["state"] == core.StateOnline {
				return c, nil
			}
		case <-deadline:
			_, detail := c.State()
			c.Stop()
			return nil, errors.New("could not connect: " + detail)
		}
	}
}

func writeWAV(path string, rate int, pcm []byte) error {
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(pcm)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 1)
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(pcm)))
	return os.WriteFile(path, append(h, pcm...), 0o600)
}

// clientSay has Hermes speak a text through the live speech channel, feeding it in small pieces
// the way an answer arrives, and reports when the first sound came back.
func clientSay(args []string) error {
	fs := flag.NewFlagSet("client say", flag.ExitOnError)
	dir := fs.String("dir", clientDir(), "settings folder")
	out := fs.String("out", "say.wav", "file for the sound")
	online := fs.Bool("online", false, "allow Hermes's voice, which may be a service on the internet")
	fs.Parse(args)
	text := fs.Arg(0)
	if text == "" {
		return errors.New("give the text to speak")
	}
	events := make(chatSink, 4096)
	c, err := startCore(*dir, events)
	if err != nil {
		return err
	}
	defer c.Stop()

	c.SetOnlineVoice(*online)
	began := time.Now()
	if err := c.SpeakStart(); err != nil {
		return err
	}
	go func() { // a few characters at a time, like words coming from the model
		r := []rune(text)
		for i := 0; i < len(r); i += 12 {
			c.SpeakText(string(r[i:min(i+12, len(r))]))
			time.Sleep(60 * time.Millisecond)
		}
		c.SpeakDone()
		fmt.Fprintf(os.Stderr, "[all text handed over after %.2f s]\n", time.Since(began).Seconds())
	}()

	var pcm []byte
	rate, first := 0, time.Duration(0)
	onPhone := 0                       // letters the phone would have to say itself
	packed := 0                        // bytes of speech received as MP3
	var dry time.Time                  // when a player would have nothing left to play
	var silence, longest time.Duration // how long it would have had to wait in all, and at worst
	for done := false; !done; {
		if b, ok := c.NextAudio(50 * time.Millisecond); ok {
			if len(b) >= 5 && b[0] == 0 && string(b[1:4]) == "txt" && b[4] == 0 {
				continue // the words of the next piece of sound: of no use here
			}
			if len(b) > 5 && b[0] == 0 && (string(b[1:4]) == "mp3" || string(b[1:4]) == "pkd") && b[4] == 0 {
				// A whole piece as MP3: about 6 KB for a second of speech.
				if first == 0 {
					first = time.Since(began)
					fmt.Fprintf(os.Stderr, "[first sound after %.2f s]\n", first.Seconds())
				}
				long := time.Duration(len(b)-5) * time.Second / 6000
				if now := time.Now(); dry.IsZero() {
					dry = now
				} else if now.After(dry) {
					gap := now.Sub(dry)
					silence += gap
					if gap > longest {
						longest = gap
					}
					dry = now
				}
				dry = dry.Add(long)
				packed += len(b) - 5
				continue
			}
			if len(b) > 5 && b[0] == 0 && string(b[1:4]) == "say" && b[4] == 0 {
				onPhone += len([]rune(string(b[5:])))
				if first == 0 {
					first = time.Since(began)
					fmt.Fprintf(os.Stderr, "[first words after %.2f s, handed to the phone's own voice]\n", first.Seconds())
				}
				continue
			}
			if first == 0 {
				first = time.Since(began)
				fmt.Fprintf(os.Stderr, "[first sound after %.2f s]\n", first.Seconds())
			}
			// Would a player have run dry before this sound came? It plays at the speed of speech.
			if now := time.Now(); dry.IsZero() {
				dry = now
			} else if now.After(dry) {
				gap := now.Sub(dry)
				silence += gap
				if gap > longest {
					longest = gap
				}
				dry = now
			}
			if rate > 0 {
				dry = dry.Add(time.Duration(len(b)/2) * time.Second / time.Duration(rate))
			} else {
				dry = dry.Add(time.Duration(len(b)/2) * time.Second / 24000)
			}
			pcm = append(pcm, b...)
			continue
		}
		select {
		case e := <-events:
			if e["t"] != "speech" {
				continue
			}
			b, _ := json.Marshal(e)
			fmt.Fprintf(os.Stderr, "[%.2f s] %s\n", time.Since(began).Seconds(), b)
			switch e["e"] {
			case "start":
				if r, ok := e["rate"].(float64); ok {
					rate = int(r)
				}
			case "end", "error", "fallback":
				done = true
			}
		default:
		}
		if time.Since(began) > 2*time.Minute {
			return errors.New("no end after two minutes")
		}
	}
	for { // whatever is still queued
		b, ok := c.NextAudio(100 * time.Millisecond)
		if !ok {
			break
		}
		pcm = append(pcm, b...)
	}
	if rate == 0 || len(pcm) == 0 && packed == 0 && onPhone == 0 {
		return errors.New("no sound came back")
	}
	fmt.Fprintf(os.Stderr, "[%.1f s of sound at %d Hz, finished after %.2f s]\n", float64(len(pcm))/2/float64(rate), rate, time.Since(began).Seconds())
	fmt.Fprintf(os.Stderr, "[speech received as MP3: %.1f s in %d KB]\n", float64(packed)/6000, packed/1000)
	fmt.Fprintf(os.Stderr, "[letters handed to the phone's own voice: %d]\n", onPhone)
	fmt.Fprintf(os.Stderr, "[silences a listener would hear inside the speech: %.1f s in all, longest %.1f s]\n", silence.Seconds(), longest.Seconds())
	return writeWAV(*out, rate, pcm)
}

// clientListen plays a recording to the listener at the speed of real speech, as if it came from
// a microphone, and prints what the listener makes of it. The recording must be raw 16-bit mono
// samples at 16 kHz.
func clientListen(args []string) error {
	fs := flag.NewFlagSet("client listen", flag.ExitOnError)
	dir := fs.String("dir", clientDir(), "settings folder")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("give a file of raw 16-bit mono samples at 16 kHz")
	}
	pcm, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	events := make(chatSink, 4096)
	c, err := startCore(*dir, events)
	if err != nil {
		return err
	}
	defer c.Stop()

	c.ListenStart(core.ListenOptions{})
	began := time.Now()
	go func() {
		const step = core.ListenRate * 2 * 40 / 1000 // 40 ms of sound
		for i := 0; i < len(pcm); i += step {
			c.ListenPush(pcm[i:min(i+step, len(pcm))])
			time.Sleep(40 * time.Millisecond)
		}
		silence := make([]byte, step)
		for i := 0; i < 100; i++ { // four more seconds of quiet, so the last turn can end
			c.ListenPush(silence)
			time.Sleep(40 * time.Millisecond)
		}
	}()
	total := time.Duration(len(pcm)/2) * time.Second / core.ListenRate
	for time.Since(began) < total+8*time.Second {
		select {
		case e := <-events:
			if e["t"] != "voice" || e["e"] == "level" {
				continue
			}
			b, _ := json.Marshal(e)
			fmt.Printf("[%6.2f s] %s\n", time.Since(began).Seconds(), b)
		case <-time.After(200 * time.Millisecond):
		}
	}
	c.ListenStop()
	return nil
}
