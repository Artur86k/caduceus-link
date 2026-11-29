package agent

import (
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// The test program stands in for the hermes command: with this set it behaves like the ticket
// helper on a PC where Hermes is not running, which ends at once.
const fakeAbsentHermes = "CADUCEUS_TEST_HERMES_ABSENT"

func TestMain(m *testing.M) {
	if os.Getenv(fakeAbsentHermes) != "" {
		os.Exit(5)
	}
	os.Exit(m.Run())
}

func TestHermesIsStartedWhenAbsent(t *testing.T) {
	t.Setenv(fakeAbsentHermes, "1")
	var starts atomic.Int32
	done := make(chan struct{}, 4)
	tk := &ticketer{command: os.Args[0], log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	tk.bringUp = func() { starts.Add(1); done <- struct{}{} }

	if _, _, err := tk.ticket("native-http"); err != errStarting {
		t.Fatalf("first request: got %v, want the notice that Hermes is being started", err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Hermes was not started")
	}
	// Right after a try, a second one is not made: Hermes may still be coming up.
	deadline := time.Now().Add(5 * time.Second)
	for {
		tk.mu.Lock()
		over := !tk.bringingUp
		tk.mu.Unlock()
		if over || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, _, err := tk.ticket("native-http"); err == nil || err == errStarting {
		t.Fatalf("second request: got %v, want the plain error that Hermes is not running", err)
	}
	if n := starts.Load(); n != 1 {
		t.Fatalf("Hermes was started %d times, want once", n)
	}
}
