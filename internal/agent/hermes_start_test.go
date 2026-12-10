package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// The test program stands in for the hermes command: with this set it behaves like the ticket
// helper on a PC where Hermes is not running, which ends at once.
const fakeAbsentHermes = "CADUCEUS_TEST_HERMES_ABSENT"

// With this set it behaves like the ticket helper of a running Hermes that serves the main
// profile and a profile "clean". A ticket says which profile it is for.
const fakeHermesHelper = "CADUCEUS_TEST_HERMES_HELPER"

func fakeHelper() {
	fmt.Println(`{"type":"hello","protocol":1,"endpoint":{"api_origin":"http://127.0.0.1:9"}}`)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var ask struct {
			ID      int     `json:"id"`
			Profile *string `json:"profile"`
		}
		json.Unmarshal(in.Bytes(), &ask)
		switch {
		case ask.Profile == nil:
			fmt.Printf(`{"id":%d,"ok":true,"ticket":"for-main"}`+"\n", ask.ID)
		case *ask.Profile == "clean":
			fmt.Printf(`{"id":%d,"ok":true,"ticket":"for-clean"}`+"\n", ask.ID)
		default:
			fmt.Printf(`{"id":%d,"ok":false,"error":{"code":"unknown_profile","message":"no such profile on this host"}}`+"\n", ask.ID)
		}
	}
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeAbsentHermes) != "" {
		os.Exit(5)
	}
	if os.Getenv(fakeHermesHelper) != "" {
		fakeHelper()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestHermesIsStartedWhenAbsent(t *testing.T) {
	t.Setenv(fakeAbsentHermes, "1")
	var starts atomic.Int32
	done := make(chan struct{}, 4)
	tk := &ticketer{command: os.Args[0], log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	tk.bringUp = func() { starts.Add(1); done <- struct{}{} }

	if _, _, err := tk.ticket("native-http", ""); err != errStarting {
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
	if _, _, err := tk.ticket("native-http", ""); err == nil || err == errStarting {
		t.Fatalf("second request: got %v, want the plain error that Hermes is not running", err)
	}
	if n := starts.Load(); n != 1 {
		t.Fatalf("Hermes was started %d times, want once", n)
	}
}

func TestTicketForAProfile(t *testing.T) {
	t.Setenv(fakeHermesHelper, "1")
	tk := &ticketer{command: os.Args[0], log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	defer tk.reset()

	if got, _, err := tk.ticket("native-http", ""); err != nil || got != "for-main" {
		t.Fatalf("no profile: got %q, %v", got, err)
	}
	if got, _, err := tk.ticket("native-http", "clean"); err != nil || got != "for-clean" {
		t.Fatalf("profile clean: got %q, %v", got, err)
	}
	// A profile Hermes does not know is refused, and the helper is kept: the next ticket comes from it.
	tk.mu.Lock()
	helper := tk.proc
	tk.mu.Unlock()
	var refused *errProfile
	if _, _, err := tk.ticket("native-http", "nobody"); !errors.As(err, &refused) || refused.code != "unknown_profile" {
		t.Fatalf("unknown profile: got %v", err)
	}
	if got, _, err := tk.ticket("native-http", ""); err != nil || got != "for-main" {
		t.Fatalf("after a refusal: got %q, %v", got, err)
	}
	tk.mu.Lock()
	same := tk.proc == helper
	tk.mu.Unlock()
	if !same {
		t.Fatal("the helper was started anew after a refused profile")
	}
}

func TestRequestProfile(t *testing.T) {
	for address, want := range map[string]string{
		"/api/fs/download?path=a.png&session_id=1&profile=clean": "clean",
		"/api/fs/download?path=a.png&session_id=1":               "",
		"/api/fs/download?profile=":                              "",
		"/api/fs/download?profile=current":                       "",
		"/api/fs/download?profile=default":                       "",
		"/api/fs/download?profile=work_2-b":                      "work_2-b",
		"/api/fs/download?profile=a&profile=b":                   "",
		"/api/fs/download?profile=..%2Fx":                        "",
		"/api/fs/download?profile=Clean":                         "",
		"/api/fs/download?path=profile%3Dclean":                  "",
	} {
		if got := requestProfile(httptest.NewRequest("GET", address, nil)); got != want {
			t.Errorf("%s: got %q, want %q", address, got, want)
		}
	}
}
