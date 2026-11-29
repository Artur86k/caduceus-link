// Package wire implements the two encrypted legs of the protocol and the messages sent over them.
//
//	relay leg:  Noise_XK_25519_ChaChaPoly_BLAKE2s, client (agent or phone) -> relay.
//	            The client must already know the relay's public key. The relay learns and
//	            authenticates the client's public key.
//	end to end: Noise_IK_25519_ChaChaPoly_BLAKE2s, phone -> agent, carried through the relay
//	            as opaque bytes. The relay holds none of these keys.
//
// Every Noise message, handshake or transport, travels as a 2-byte big-endian length followed by the message.
package wire

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/flynn/noise"

	"caduceus/internal/keys"
)

const (
	PrologueRelay = "caduceus/relay/1"
	PrologueE2E   = "caduceus/e2e/1"

	maxFrame = 65535
	tagLen   = 16
	maxPlain = maxFrame - tagLen

	// HandshakeTimeout bounds every handshake and every wait for a peer during rendezvous.
	HandshakeTimeout = 10 * time.Second
)

func writeFrame(w io.Writer, b []byte) error {
	if len(b) > maxFrame {
		return errors.New("frame too large")
	}
	buf := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(buf, uint16(len(b)))
	copy(buf[2:], b)
	_, err := w.Write(buf)
	return err
}

// readFrame reads exactly one frame and never reads past it, so the connection can be handed
// over to a raw byte splice afterwards.
func readFrame(r io.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(hdr[:]))
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}

// SecureConn is an established Noise transport. It can be used message by message
// (ReadMsg, WriteMsg, ReadJSON, WriteJSON) or as a byte stream (it implements net.Conn).
type SecureConn struct {
	conn net.Conn

	rmu  sync.Mutex
	recv *noise.CipherState
	rbuf []byte

	wmu  sync.Mutex
	send *noise.CipherState
}

// Raw returns the underlying connection. Used by the relay and its clients to switch to a raw splice.
func (s *SecureConn) Raw() net.Conn { return s.conn }

func (s *SecureConn) writeMsgLocked(p []byte) error {
	ct, err := s.send.Encrypt(nil, nil, p)
	if err != nil {
		return err
	}
	return writeFrame(s.conn, ct)
}

// WriteMsg sends one message of at most 65519 bytes.
func (s *SecureConn) WriteMsg(p []byte) error {
	if len(p) > maxPlain {
		return errors.New("message too large")
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.writeMsgLocked(p)
}

// ReadMsg receives one message.
func (s *SecureConn) ReadMsg() ([]byte, error) {
	s.rmu.Lock()
	defer s.rmu.Unlock()
	return s.readMsgLocked()
}

func (s *SecureConn) readMsgLocked() ([]byte, error) {
	f, err := readFrame(s.conn)
	if err != nil {
		return nil, err
	}
	return s.recv.Decrypt(nil, nil, f)
}

func (s *SecureConn) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.WriteMsg(b)
}

func (s *SecureConn) ReadJSON(v any) error {
	b, err := s.ReadMsg()
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Write implements io.Writer by splitting p into messages.
func (s *SecureConn) Write(p []byte) (int, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	n := 0
	for len(p) > 0 {
		c := p
		if len(c) > maxPlain {
			c = c[:maxPlain]
		}
		if err := s.writeMsgLocked(c); err != nil {
			return n, err
		}
		n += len(c)
		p = p[len(c):]
	}
	return n, nil
}

// Read implements io.Reader over the received messages.
func (s *SecureConn) Read(p []byte) (int, error) {
	s.rmu.Lock()
	defer s.rmu.Unlock()
	for len(s.rbuf) == 0 {
		m, err := s.readMsgLocked()
		if err != nil {
			return 0, err
		}
		s.rbuf = m
	}
	n := copy(p, s.rbuf)
	s.rbuf = s.rbuf[n:]
	return n, nil
}

func (s *SecureConn) Close() error                       { return s.conn.Close() }
func (s *SecureConn) LocalAddr() net.Addr                { return s.conn.LocalAddr() }
func (s *SecureConn) RemoteAddr() net.Addr               { return s.conn.RemoteAddr() }
func (s *SecureConn) SetDeadline(t time.Time) error      { return s.conn.SetDeadline(t) }
func (s *SecureConn) SetReadDeadline(t time.Time) error  { return s.conn.SetReadDeadline(t) }
func (s *SecureConn) SetWriteDeadline(t time.Time) error { return s.conn.SetWriteDeadline(t) }

func newState(pattern noise.HandshakePattern, initiator bool, prologue string, static noise.DHKey, peer []byte) (*noise.HandshakeState, error) {
	return noise.NewHandshakeState(noise.Config{
		CipherSuite:   keys.Suite,
		Random:        rand.Reader,
		Pattern:       pattern,
		Initiator:     initiator,
		Prologue:      []byte(prologue),
		StaticKeypair: static,
		PeerStatic:    peer,
	})
}

// DialRelay runs the relay leg as the client: Noise XK to the pinned relay key.
// hello is sent encrypted inside the last handshake message.
func DialRelay(conn net.Conn, static noise.DHKey, relayPub []byte, hello any) (*SecureConn, error) {
	payload, err := json.Marshal(hello)
	if err != nil {
		return nil, err
	}
	hs, err := newState(noise.HandshakeXK, true, PrologueRelay, static, relayPub)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	m1, _, _, err := hs.WriteMessage(nil, nil) // -> e, es
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, m1); err != nil {
		return nil, err
	}
	m2, err := readFrame(conn) // <- e, ee
	if err != nil {
		return nil, err
	}
	if _, _, _, err := hs.ReadMessage(nil, m2); err != nil {
		return nil, errors.New("relay handshake failed: wrong relay key?")
	}
	m3, cs0, cs1, err := hs.WriteMessage(nil, payload) // -> s, se
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, m3); err != nil {
		return nil, err
	}
	return &SecureConn{conn: conn, send: cs0, recv: cs1}, nil
}

// AcceptRelay runs the relay leg as the relay. It returns the client's authenticated public key
// and decodes the client's hello into hello.
func AcceptRelay(conn net.Conn, static noise.DHKey, hello any) (*SecureConn, []byte, error) {
	hs, err := newState(noise.HandshakeXK, false, PrologueRelay, static, nil)
	if err != nil {
		return nil, nil, err
	}
	conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	m1, err := readFrame(conn)
	if err != nil {
		return nil, nil, err
	}
	if _, _, _, err := hs.ReadMessage(nil, m1); err != nil {
		return nil, nil, err
	}
	m2, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return nil, nil, err
	}
	if err := writeFrame(conn, m2); err != nil {
		return nil, nil, err
	}
	m3, err := readFrame(conn)
	if err != nil {
		return nil, nil, err
	}
	payload, cs0, cs1, err := hs.ReadMessage(nil, m3)
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(payload, hello); err != nil {
		return nil, nil, err
	}
	peer := append([]byte(nil), hs.PeerStatic()...)
	return &SecureConn{conn: conn, recv: cs0, send: cs1}, peer, nil
}

// DialE2E runs the end-to-end leg as the phone: Noise IK to the agent's pinned key.
// payload rides encrypted in the first message. The agent's reply payload is returned.
func DialE2E(conn net.Conn, static noise.DHKey, agentPub []byte, payload []byte) (*SecureConn, []byte, error) {
	hs, err := newState(noise.HandshakeIK, true, PrologueE2E, static, agentPub)
	if err != nil {
		return nil, nil, err
	}
	conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	m1, _, _, err := hs.WriteMessage(nil, payload) // -> e, es, s, ss
	if err != nil {
		return nil, nil, err
	}
	if err := writeFrame(conn, m1); err != nil {
		return nil, nil, err
	}
	m2, err := readFrame(conn) // <- e, ee, se
	if err != nil {
		return nil, nil, errors.New("the PC refused this device or went away")
	}
	reply, cs0, cs1, err := hs.ReadMessage(nil, m2)
	if err != nil {
		return nil, nil, errors.New("end-to-end handshake failed: wrong PC key?")
	}
	return &SecureConn{conn: conn, send: cs0, recv: cs1}, reply, nil
}

// AcceptE2E runs the end-to-end leg as the agent. authorize sees the phone's authenticated public key
// and its payload before anything is answered. If it returns an error the connection gets no reply.
func AcceptE2E(conn net.Conn, static noise.DHKey, authorize func(phonePub, payload []byte) (reply []byte, err error)) (*SecureConn, []byte, error) {
	hs, err := newState(noise.HandshakeIK, false, PrologueE2E, static, nil)
	if err != nil {
		return nil, nil, err
	}
	conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	m1, err := readFrame(conn)
	if err != nil {
		return nil, nil, err
	}
	payload, _, _, err := hs.ReadMessage(nil, m1)
	if err != nil {
		return nil, nil, err
	}
	peer := append([]byte(nil), hs.PeerStatic()...)
	reply, err := authorize(peer, payload)
	if err != nil {
		return nil, nil, err
	}
	m2, cs0, cs1, err := hs.WriteMessage(nil, reply)
	if err != nil {
		return nil, nil, err
	}
	if err := writeFrame(conn, m2); err != nil {
		return nil, nil, err
	}
	return &SecureConn{conn: conn, recv: cs0, send: cs1}, peer, nil
}
