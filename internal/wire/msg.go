package wire

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const Version = 1

// Hello is the first thing a client tells the relay, inside the relay-leg handshake.
type Hello struct {
	T string `json:"t"` // "agent" (control connection), "phone", or "data" (agent side of one session)
	V int    `json:"v"`

	Enroll string `json:"enroll,omitempty"` // agent: enrollment token, needed only the first time
	Name   string `json:"name,omitempty"`   // agent: label shown in the relay's list
	Agent  string `json:"agent,omitempty"`  // phone: ID of the agent it wants
	Conn   string `json:"conn,omitempty"`   // data: session id from the relay's "open" message
}

// Reply answers a Hello.
type Reply struct {
	OK  bool   `json:"ok"`
	Err string `json:"err,omitempty"`
	ID  string `json:"id,omitempty"`
}

// Ctrl is a message on the agent's control connection.
//
//	agent -> relay: "allow" (phones that may be forwarded, and whether pairing is open), "ping"
//	relay -> agent: "open" (a phone is waiting: dial a data connection for this session), "pong"
type Ctrl struct {
	T       string   `json:"t"`
	Conn    string   `json:"conn,omitempty"`
	Phone   string   `json:"phone,omitempty"`
	Phones  []string `json:"phones,omitempty"`
	Pairing bool     `json:"pairing,omitempty"`
}

// PairRequest is the phone's payload in the first end-to-end handshake message.
type PairRequest struct {
	Secret string `json:"pair,omitempty"` // one-time pairing secret from the QR code; empty once paired
	Name   string `json:"name,omitempty"` // device label
}

// PairReply is the agent's payload in the handshake answer.
type PairReply struct {
	OK       bool     `json:"ok"`
	Paired   bool     `json:"paired,omitempty"` // true when this handshake added the phone
	Services []string `json:"services,omitempty"`
}

// StreamReq opens one stream inside a session. It is sent as a single JSON line.
type StreamReq struct {
	Svc string `json:"svc"`
}

// StreamResp is the agent's one-line answer before raw bytes flow.
type StreamResp struct {
	OK  bool   `json:"ok"`
	Err string `json:"err,omitempty"`
}

// WriteLine writes v as one JSON line.
func WriteLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadLine reads one JSON line of at most 1024 bytes without reading past the newline.
func ReadLine(r io.Reader, v any) error {
	buf := make([]byte, 0, 128)
	var one [1]byte
	for len(buf) < 1024 {
		if _, err := io.ReadFull(r, one[:]); err != nil {
			return err
		}
		if one[0] == '\n' {
			return json.Unmarshal(buf, v)
		}
		buf = append(buf, one[0])
	}
	return errors.New("header line too long")
}

// RelayInvite is what the relay operator pastes into the agent: where the relay is, its key, and the enrollment token.
type RelayInvite struct {
	Addr     string `json:"a"`
	RelayKey string `json:"k"`
	Enroll   string `json:"e"`
}

// PairLink is what the QR code carries from the agent to a new phone.
type PairLink struct {
	Addr     string `json:"a"`
	RelayKey string `json:"k"`
	AgentKey string `json:"g"`
	Secret   string `json:"s"`
	Name     string `json:"n,omitempty"`
}

const (
	invitePrefix = "cad-relay:"
	pairPrefix   = "cad-pair:"
)

func encodeLink(prefix string, v any) string {
	b, _ := json.Marshal(v)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func decodeLink(prefix, s string, v any) error {
	// A code that was typed or pasted may have picked up line breaks, and a phone's keyboard likes
	// to make its first letter a capital. Neither changes what the code says.
	s = strings.Join(strings.Fields(s), "")
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return errors.New("this does not look like a " + strings.TrimSuffix(prefix, ":") + " code")
	}
	b, err := base64.RawURLEncoding.DecodeString(s[len(prefix):])
	if err != nil {
		return errors.New("code is damaged")
	}
	return json.Unmarshal(b, v)
}

func (i RelayInvite) String() string { return encodeLink(invitePrefix, i) }
func (p PairLink) String() string    { return encodeLink(pairPrefix, p) }

func ParseRelayInvite(s string) (RelayInvite, error) {
	var i RelayInvite
	err := decodeLink(invitePrefix, s, &i)
	return i, err
}

func ParsePairLink(s string) (PairLink, error) {
	var p PairLink
	err := decodeLink(pairPrefix, s, &p)
	return p, err
}
