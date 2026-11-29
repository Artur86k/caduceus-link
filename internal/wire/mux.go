package wire

import (
	"io"
	"time"

	"github.com/hashicorp/yamux"
)

// MuxConfig is the stream multiplexer setup used on both ends of a session.
// Its keepalive is what notices a phone that vanished without closing the connection.
func MuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.EnableKeepAlive = true
	c.KeepAliveInterval = 20 * time.Second
	c.ConnectionWriteTimeout = 15 * time.Second
	c.StreamOpenTimeout = 15 * time.Second
	c.LogOutput = io.Discard
	return c
}
