// Package keys holds the identity primitives shared by relay, agent and client:
// X25519 static key pairs, their text encoding, and the short IDs derived from public keys.
package keys

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/flynn/noise"
	"golang.org/x/crypto/blake2s"
)

// Suite is the one Noise cipher suite used everywhere: X25519, ChaCha20-Poly1305, BLAKE2s.
var Suite = noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashBLAKE2s)

const KeyLen = 32

// Generate returns a fresh static key pair.
func Generate() (noise.DHKey, error) { return Suite.GenerateKeypair(rand.Reader) }

// Encode renders a 32-byte key as unpadded base64url text.
func Encode(k []byte) string { return base64.RawURLEncoding.EncodeToString(k) }

// Decode parses a key written by Encode and checks its length.
func Decode(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, errors.New("key is not valid base64url")
	}
	if len(b) != KeyLen {
		return nil, errors.New("key must be 32 bytes")
	}
	return b, nil
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ID is the short public name of a key: the first 10 bytes of BLAKE2s-256(public key), base32, lower case.
// It is only a routing label. Every peer is authenticated by its full key in a Noise handshake.
func ID(pub []byte) string {
	h := blake2s.Sum256(pub)
	return strings.ToLower(b32.EncodeToString(h[:10]))
}

// Token returns n random bytes as base64url text, for enrollment tokens, pairing secrets and connection ids.
func Token(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Equal compares two secrets in constant time.
func Equal(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
