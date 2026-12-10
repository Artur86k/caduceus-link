package ws

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
)

type gotFrame struct {
	fin     bool
	op      byte
	payload []byte
}

// readClientFrame reads one frame the way a server does: a client's frame is always masked.
func readClientFrame(r io.Reader) (gotFrame, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return gotFrame{}, err
	}
	f := gotFrame{fin: h[0]&0x80 != 0, op: h[0] & 0x0F}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		io.ReadFull(r, b[:])
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		io.ReadFull(r, b[:])
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return f, err
	}
	f.payload = make([]byte, n)
	if _, err := io.ReadFull(r, f.payload); err != nil {
		return f, err
	}
	for i := range f.payload {
		f.payload[i] ^= mask[i&3]
	}
	return f, nil
}

func pipe() (*Conn, net.Conn) {
	a, b := net.Pipe()
	return &Conn{c: a, br: bufio.NewReader(a), MaxMessage: DefaultMaxMessage}, b
}

func TestShortMessageIsOneFrame(t *testing.T) {
	c, server := pipe()
	go c.WriteText([]byte("hello"))
	f, err := readClientFrame(server)
	if err != nil || !f.fin || f.op != OpText || string(f.payload) != "hello" {
		t.Fatalf("got %+v, %v", f, err)
	}
}

func TestLongMessageGoesInPieces(t *testing.T) {
	c, server := pipe()
	msg := make([]byte, 2*fragment+1000)
	for i := range msg {
		msg[i] = byte(i * 7)
	}
	done := make(chan error, 1)
	go func() { done <- c.WriteText(msg) }()
	var all []byte
	var shape []int
	for n := 0; ; n++ {
		f, err := readClientFrame(server)
		if err != nil {
			t.Fatal(err)
		}
		if want := byte(opCont); n == 0 && f.op != OpText || n > 0 && f.op != want {
			t.Fatalf("piece %d has type %d", n, f.op)
		}
		all = append(all, f.payload...)
		shape = append(shape, len(f.payload))
		if f.fin {
			break
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(shape) != 3 || shape[0] != fragment || shape[1] != fragment || shape[2] != 1000 {
		t.Fatalf("pieces of %v", shape)
	}
	if !bytes.Equal(all, msg) {
		t.Fatal("the message did not arrive as it was sent")
	}
}

// A message of exactly one piece, or of whole pieces, must still end with a last frame.
func TestMessageOfWholePieces(t *testing.T) {
	for _, size := range []int{fragment, 2 * fragment} {
		c, server := pipe()
		go c.WriteText(make([]byte, size))
		total, frames := 0, 0
		for {
			f, err := readClientFrame(server)
			if err != nil {
				t.Fatal(err)
			}
			total += len(f.payload)
			frames++
			if f.fin {
				break
			}
		}
		if total != size || frames != size/fragment {
			t.Fatalf("size %d arrived as %d bytes in %d frames", size, total, frames)
		}
	}
}

// A message that is read while it is sent arrives whole, in pieces of the same sizes as one that
// was in memory, and always ends with a last frame that is not empty.
func TestMessageFromAReader(t *testing.T) {
	for _, size := range []int{0, 5, fragment, fragment + 1, 2 * fragment, 2*fragment + 1000} {
		c, server := pipe()
		msg := make([]byte, size)
		for i := range msg {
			msg[i] = byte(i * 11)
		}
		done := make(chan error, 1)
		// iotest-like: hand the bytes out in odd small reads, as a file or an encoder may.
		go func() { done <- c.WriteTextFrom(&slowReader{data: msg, step: 70001}) }()
		var all []byte
		frames := 0
		for {
			f, err := readClientFrame(server)
			if err != nil {
				t.Fatal(err)
			}
			if want := byte(opCont); frames == 0 && f.op != OpText || frames > 0 && f.op != want {
				t.Fatalf("size %d: piece %d has type %d", size, frames, f.op)
			}
			if !f.fin && len(f.payload) != fragment {
				t.Fatalf("size %d: a piece of %d bytes in the middle", size, len(f.payload))
			}
			if f.fin && len(f.payload) == 0 && size > 0 {
				t.Fatalf("size %d: an empty last piece", size)
			}
			all = append(all, f.payload...)
			frames++
			if f.fin {
				break
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		want := (size + fragment - 1) / fragment
		if want == 0 {
			want = 1
		}
		if frames != want || !bytes.Equal(all, msg) {
			t.Fatalf("size %d arrived as %d bytes in %d frames", size, len(all), frames)
		}
	}
}

// A reader that fails in the middle fails the message, and no last frame is sent for it.
func TestMessageFromAFailingReader(t *testing.T) {
	c, server := pipe()
	broken := errors.New("the disk went away")
	done := make(chan error, 1)
	go func() {
		done <- c.WriteTextFrom(io.MultiReader(bytes.NewReader(make([]byte, fragment+10)), failingReader{broken}))
	}()
	go io.Copy(io.Discard, server)
	if err := <-done; err != broken {
		t.Fatalf("got %v", err)
	}
}

type slowReader struct {
	data []byte
	step int
}

func (s *slowReader) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), s.step, len(s.data))
	copy(p, s.data[:n])
	s.data = s.data[n:]
	return n, nil
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

// Two long messages written at once must not mix their pieces, and a ping may pass in between.
func TestPiecesOfTwoMessagesDoNotMix(t *testing.T) {
	c, server := pipe()
	var wg sync.WaitGroup
	for _, fill := range []byte{'a', 'b'} {
		wg.Add(1)
		go func(fill byte) {
			defer wg.Done()
			c.WriteText(bytes.Repeat([]byte{fill}, 3*fragment+17))
		}(fill)
	}
	wg.Add(1)
	go func() { defer wg.Done(); c.Ping() }()
	messages, pings := 0, 0
	var current []byte
	for messages < 2 || pings < 1 {
		f, err := readClientFrame(server)
		if err != nil {
			t.Fatal(err)
		}
		if f.op == opPing {
			pings++
			continue
		}
		if f.op == OpText && current != nil {
			t.Fatal("a new message began inside another")
		}
		current = append(current, f.payload...)
		if f.fin {
			if len(current) != 3*fragment+17 || bytes.Count(current, current[:1]) != len(current) {
				t.Fatal("the pieces of two messages were mixed")
			}
			messages++
			current = nil
		}
	}
	wg.Wait()
}
