// Package ws is a small WebSocket client (RFC 6455) that runs over a connection the caller already has.
//
// The phone side needs exactly one WebSocket, to the Hermes gateway, and it travels inside an
// encrypted link stream instead of a TCP socket. This file is the whole implementation: no
// extensions, no compression, text and binary messages, ping, pong and close.
package ws

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	opCont   = 0x0
	OpText   = 0x1
	OpBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA

	acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	// DefaultMaxMessage bounds one incoming message. A reopened chat with pictures can be large.
	DefaultMaxMessage = 128 << 20

	writeTimeout = 60 * time.Second

	// fragment is the largest piece a message is sent in. A file of 100 MB is one message of
	// 133 MB. Sent as one piece it would have to arrive within writeTimeout, and no pong could
	// be sent while it travels. In pieces, each has its own deadline and pongs pass in between.
	fragment = 256 << 10
)

// ErrClosed is returned by Read after the other side closed the WebSocket in the normal way.
var ErrClosed = errors.New("websocket closed")

// StatusError is returned by Dial when the server answered with something other than an upgrade.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("websocket refused: HTTP %d", e.Code)
	}
	return fmt.Sprintf("websocket refused: HTTP %d: %s", e.Code, e.Body)
}

// Conn is one open WebSocket. Read must be called from one goroutine; writes may come from any.
type Conn struct {
	c           net.Conn
	br          *bufio.Reader
	wmu         sync.Mutex // one frame at a time
	mmu         sync.Mutex // one text message at a time: its pieces must not mix with another's
	Subprotocol string
	MaxMessage  int64
}

// Dial performs the opening handshake on c. host and path go into the request line and Host header.
func Dial(c net.Conn, host, path string, subprotocols []string, timeout time.Duration) (*Conn, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])

	var b strings.Builder
	b.WriteString("GET " + path + " HTTP/1.1\r\n")
	b.WriteString("Host: " + host + "\r\n")
	b.WriteString("Upgrade: websocket\r\nConnection: Upgrade\r\n")
	b.WriteString("Sec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n")
	if len(subprotocols) > 0 {
		b.WriteString("Sec-WebSocket-Protocol: " + strings.Join(subprotocols, ", ") + "\r\n")
	}
	b.WriteString("\r\n")

	c.SetDeadline(time.Now().Add(timeout))
	defer c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, b.String()); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(c, 64<<10)
	resp, err := http.ReadResponse(br, &http.Request{Method: "GET"})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		return nil, errors.New("websocket: the server did not switch protocols")
	}
	sum := sha1.Sum([]byte(key + acceptGUID))
	if resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		return nil, errors.New("websocket: bad accept key")
	}
	return &Conn{c: c, br: br, Subprotocol: resp.Header.Get("Sec-WebSocket-Protocol"), MaxMessage: DefaultMaxMessage}, nil
}

// SetReadDeadline bounds the next Read.
func (w *Conn) SetReadDeadline(t time.Time) error { return w.c.SetReadDeadline(t) }

func (w *Conn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var h [8]byte
	if _, err = io.ReadFull(w.br, h[:2]); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	if h[0]&0x70 != 0 {
		err = errors.New("websocket: unexpected extension bits")
		return
	}
	op = h[0] & 0x0F
	masked := h[1]&0x80 != 0
	n := int64(h[1] & 0x7F)
	switch n {
	case 126:
		if _, err = io.ReadFull(w.br, h[:2]); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint16(h[:2]))
	case 127:
		if _, err = io.ReadFull(w.br, h[:8]); err != nil {
			return
		}
		u := binary.BigEndian.Uint64(h[:8])
		if u > uint64(w.MaxMessage) {
			err = errors.New("websocket: message too large")
			return
		}
		n = int64(u)
	}
	if op >= opClose && (n > 125 || !fin) {
		err = errors.New("websocket: bad control frame")
		return
	}
	if n > w.MaxMessage {
		err = errors.New("websocket: message too large")
		return
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(w.br, mask[:]); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(w.br, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i&3]
		}
	}
	return
}

// Read returns the next complete text or binary message. Pings are answered on the way.
func (w *Conn) Read() (op byte, data []byte, err error) {
	started := false
	for {
		fin, fop, payload, ferr := w.readFrame()
		if ferr != nil {
			return 0, nil, ferr
		}
		switch fop {
		case opPing:
			if err := w.writeFrame(opPong, true, payload); err != nil {
				return 0, nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			if len(payload) > 2 {
				payload = payload[:2]
			}
			w.writeFrame(opClose, true, payload)
			return 0, nil, ErrClosed
		case OpText, OpBinary:
			if started {
				return 0, nil, errors.New("websocket: new message inside a fragmented one")
			}
			started, op, data = true, fop, payload
		case opCont:
			if !started {
				return 0, nil, errors.New("websocket: continuation without a start")
			}
			if int64(len(data))+int64(len(payload)) > w.MaxMessage {
				return 0, nil, errors.New("websocket: message too large")
			}
			data = append(data, payload...)
		default:
			return 0, nil, errors.New("websocket: unknown frame type")
		}
		if fin {
			return op, data, nil
		}
	}
}

func (w *Conn) writeFrame(op byte, fin bool, payload []byte) error {
	return w.writeFrameIn(nil, op, fin, payload)
}

// writeFrameIn builds the frame in buf when that is large enough, so that the many pieces of a
// long message do not each take memory of their own.
func (w *Conn) writeFrameIn(buf []byte, op byte, fin bool, payload []byte) error {
	n := len(payload)
	if cap(buf) < n+14 {
		buf = make([]byte, 0, n+14)
	}
	buf = buf[:0]
	if fin {
		op |= 0x80
	}
	buf = append(buf, op)
	switch {
	case n <= 125:
		buf = append(buf, 0x80|byte(n))
	case n <= 0xFFFF:
		buf = append(buf, 0x80|126, byte(n>>8), byte(n))
	default:
		buf = append(buf, 0x80|127)
		buf = binary.BigEndian.AppendUint64(buf, uint64(n))
	}
	// A client must mask every frame with a fresh unpredictable key.
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	buf = append(buf, mask[:]...)
	start := len(buf)
	buf = append(buf, payload...)
	body := buf[start:]
	for i := range body {
		body[i] ^= mask[i&3]
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	w.c.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := w.c.Write(buf)
	w.c.SetWriteDeadline(time.Time{})
	return err
}

// WriteText sends one text message. A long one goes in pieces. Pings and pongs may pass between
// the pieces, another text message may not.
func (w *Conn) WriteText(data []byte) error {
	w.mmu.Lock()
	defer w.mmu.Unlock()
	if len(data) <= fragment {
		return w.writeFrame(OpText, true, data)
	}
	op := byte(OpText)
	buf := make([]byte, 0, fragment+14)
	for len(data) > fragment {
		if err := w.writeFrameIn(buf, op, false, data[:fragment]); err != nil {
			return err
		}
		data, op = data[fragment:], opCont
	}
	return w.writeFrameIn(buf, op, true, data)
}

// WriteTextFrom sends one text message whose bytes come from r, in pieces, so that a long message
// is never in memory whole. When it fails, the message may be left unfinished: the connection is
// of no more use then and the caller closes it.
func (w *Conn) WriteTextFrom(r io.Reader) error {
	w.mmu.Lock()
	defer w.mmu.Unlock()
	buf := make([]byte, 0, fragment+14)
	cur, next := make([]byte, fragment), make([]byte, fragment)
	op := byte(OpText)
	n, err := io.ReadFull(r, cur)
	for err == nil {
		// cur is full. It is the last piece only if nothing comes after it.
		var m int
		m, err = io.ReadFull(r, next)
		if err == io.EOF {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		if werr := w.writeFrameIn(buf, op, false, cur[:n]); werr != nil {
			return werr
		}
		op = opCont
		cur, next, n = next, cur, m
	}
	if err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	return w.writeFrameIn(buf, op, true, cur[:n])
}

// Ping sends a ping. The answer is consumed inside Read.
func (w *Conn) Ping() error { return w.writeFrame(opPing, true, nil) }

// Close says goodbye and closes the underlying connection.
func (w *Conn) Close() error {
	w.writeFrame(opClose, true, []byte{0x03, 0xE8}) // 1000, normal closure
	return w.c.Close()
}
