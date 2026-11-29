package wire

import (
	"io"
	"net"
	"sync"
	"time"
)

// Pipe copies bytes both ways between a and b until both directions have ended, then closes both.
// When one direction ends it half-closes the other side so the peer sees end of input but can still answer.
func Pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		closeWrite(dst)
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}

// closeWrite signals end of output. TCP connections have CloseWrite. A yamux stream's Close is
// already a half-close: it sends FIN and keeps reading until the peer closes too.
func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
		return
	}
	c.Close()
}

// Splice is the relay's forwarder: raw bytes both ways, and the first side to end closes both.
// The relay cannot half-close meaningfully because it does not understand the encrypted stream.
func Splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, src)
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	a.Close()
	b.Close()
	<-done
}

// KeepAlive turns on TCP keepalive so dead peers are noticed.
func KeepAlive(c net.Conn) {
	if t, ok := c.(*net.TCPConn); ok {
		t.SetKeepAlive(true)
		t.SetKeepAlivePeriod(30 * time.Second)
	}
}

// ReadReply reads the relay's answer to a Hello, bounded by HandshakeTimeout plus the time
// the relay itself may wait for the other side.
func ReadReply(sc *SecureConn) (Reply, error) {
	var r Reply
	sc.SetReadDeadline(time.Now().Add(2*HandshakeTimeout + 5*time.Second))
	defer sc.SetReadDeadline(time.Time{})
	err := sc.ReadJSON(&r)
	return r, err
}
