// Package core is everything the phone app does that is not a screen: it keeps the encrypted link
// to the PC up, holds one WebSocket to the Hermes gateway, sends requests, delivers events, and
// moves files. The Android app drives it through the thin binding in caduceus/mobile; on a
// computer the same code backs "caduceus client chat".
//
// Nothing here knows a Hermes password or ticket. The PC agent adds those on its side.
package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"caduceus/internal/client"
	"caduceus/internal/keys"
	"caduceus/internal/voicepcm"
	"caduceus/internal/ws"
)

// Service is the PC service the app talks to.
const Service = "hermes"

// Link states reported to the app.
const (
	StateStopped    = "stopped"
	StateConnecting = "connecting"
	StateOnline     = "online"
	StateOffline    = "offline"
)

const (
	hermesProtocol = "hermes-gateway-v1"
	maxBackoff     = 15 * time.Second
	dialTimeout    = 30 * time.Second
	// MaxAttachment is the largest picture or recording the app sends to the PC.
	MaxAttachment = 25 << 20
	// MaxDocument is the largest file of any other kind. Hermes takes up to 256 MB in one message.
	MaxDocument = 100 << 20
)

// Sink receives everything that happens without being asked for: link state changes and Hermes events.
// Each call carries one JSON object. Calls come from background goroutines, one at a time.
// Event must return quickly and must not call back into the Core: hand the text to another thread.
type Sink interface {
	Event(json string)
}

type rpcReply struct {
	result json.RawMessage
	err    error
}

// Core is one paired device's connection to its PC.
type Core struct {
	dir  string
	sink Sink

	sinkMu sync.Mutex // keeps events in order
	closed bool       // the app went over to another PC: nothing more is reported (guarded by sinkMu)

	mu      sync.Mutex
	state   string
	detail  string
	cancel  context.CancelFunc
	done    chan struct{}
	wake    chan struct{}
	sess    *client.Session
	sock    *ws.Conn
	nextID  int64
	pending map[int64]chan rpcReply

	speech        *speech // the answer being spoken, if any
	speechSeq     int64
	voiceKnown    string            // the voice Hermes speaks with, as last found out
	voiceKnownAt  time.Time         // and when
	phoneVoices   map[string]bool   // languages the phone's own voice speaks; nil while not known
	speakOnPhone  bool              // the phone's own voice speaks, not the voice of Hermes
	onlineVoice   bool              // the user allowed Hermes's voice, which may be a service on the internet
	localVoice    localVoice        // the voice made on the PC, as last found out
	voiceProfiles map[string]string // per-phone overrides, replaced as a unit
	voiceMode     string
	voiceLock     bool
	plainSpeak    bool                          // the PC runs an agent from before the local voice: Hermes's voice is asked at its own path
	waking        bool                          // a request to load the model is on its way
	raw           map[string]context.CancelFunc // answers being written in chats with the model alone
	suggestStop   context.CancelFunc            // gives up the request for suggestions that is on its way
	suggestRun    string                        // and the name it was asked under
	audio         *audioQueue
	listener      *listener // the conversation being listened to, if any

	transport *http.Transport
	httpc     *http.Client
}

// New prepares a core that keeps its settings in dir. It does not connect yet.
func New(dir string, sink Sink) *Core {
	c := &Core{dir: dir, sink: sink, state: StateStopped, pending: map[int64]chan rpcReply{}, wake: make(chan struct{}, 1), audio: newAudioQueue()}
	c.transport = &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c.mu.Lock()
			s := c.sess
			c.mu.Unlock()
			if s == nil || s.Closed() {
				return nil, errors.New("not connected to the PC")
			}
			return s.OpenFast(Service)
		},
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Minute, // speech and transcription answer only when they are done
	}
	c.httpc = &http.Client{Transport: c.transport}
	return c
}

func (c *Core) emit(v any) {
	if c.sink == nil {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.sinkMu.Lock()
	if !c.closed {
		c.sink.Event(string(b))
	}
	c.sinkMu.Unlock()
}

func (c *Core) setState(state, detail string) {
	c.mu.Lock()
	changed := c.state != state || c.detail != detail
	c.state, c.detail = state, detail
	c.mu.Unlock()
	if changed {
		c.emit(map[string]any{"t": "state", "state": state, "detail": detail})
	}
}

// State returns the current link state and, when offline, the reason in plain words.
func (c *Core) State() (state, detail string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state, c.detail
}

// Paired reports whether this device has been paired with a PC.
func (c *Core) Paired() bool {
	_, err := client.Load(c.dir)
	return err == nil
}

// Info describes the pairing: the PC's name, the relay address and this device's ID.
type Info struct {
	Paired   bool   `json:"paired"`
	PC       string `json:"pc,omitempty"`
	Relay    string `json:"relay,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Agent    string `json:"agent,omitempty"` // the PC's short ID: the same PC has the same one in every pairing
}

func (c *Core) Info() Info { return InfoOf(c.dir) }

// InfoOf tells what the pairing kept in dir is, whether or not a link is running on it.
// A phone that is paired with several PCs keeps one folder for each.
func InfoOf(dir string) Info {
	cfg, err := client.Load(dir)
	if err != nil {
		return Info{}
	}
	return Info{
		Paired: true, PC: cfg.AgentName, Relay: cfg.RelayAddr, DeviceID: client.DeviceID(cfg), Name: cfg.Name,
		Agent: AgentID(cfg.AgentKey),
	}
}

// AgentID is the short ID of a PC, made from its key as a pairing code or a saved pairing holds it.
func AgentID(key string) string {
	pub, err := keys.Decode(key)
	if err != nil {
		return ""
	}
	return keys.ID(pub)
}

// PairIn uses a pairing code once and saves the result in dir. No running link is touched, so
// the app can pair with one more PC while it stays connected to the one in use.
func PairIn(dir, code, deviceName string) (Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	_, s, err := client.Pair(ctx, dir, strings.TrimSpace(code), deviceName)
	if err != nil {
		return Info{}, err
	}
	s.Close()
	return InfoOf(dir), nil
}

// ForgetIn deletes the pairing kept in dir, including this device's key for that PC.
func ForgetIn(dir string) error { return client.Remove(dir) }

// Close ends everything this core does, for good: listening, speaking, answers of the model
// alone and the link. After it nothing more is reported, so that a late piece of work for the
// PC that was left cannot be taken for news from the PC the app went over to.
func (c *Core) Close() {
	c.ListenStop()
	c.SpeakStop()
	c.mu.Lock()
	raws := make([]context.CancelFunc, 0, len(c.raw))
	for _, cancel := range c.raw {
		raws = append(raws, cancel)
	}
	c.raw = nil
	c.mu.Unlock()
	for _, cancel := range raws {
		cancel()
	}
	c.SuggestStop()
	c.Stop()
	c.sinkMu.Lock()
	c.closed = true
	c.sinkMu.Unlock()
	c.transport.CloseIdleConnections()
}

// Pair uses a pairing code from the PC ("caduceus agent pair") once and saves the result.
func (c *Core) Pair(code, deviceName string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	_, s, err := client.Pair(ctx, c.dir, strings.TrimSpace(code), deviceName)
	if err != nil {
		return err
	}
	s.Close()
	return nil
}

// Forget stops the link and deletes this device's key. The PC keeps listing the device until it is revoked there.
func (c *Core) Forget() error {
	c.Stop()
	return client.Remove(c.dir)
}

// CheckRelay tests the route with this pairing before making any change.
func (c *Core) CheckRelay(address string, update bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	addr, err := client.CheckAddress(ctx, c.dir, address, update)
	if err == nil && update {
		c.Reconnect()
	}
	return addr, err
}

// Start begins keeping the link up in the background. It returns at once.
func (c *Core) Start() error {
	cfg, err := client.Load(c.dir)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.done = cancel, make(chan struct{})
	done := c.done
	c.mu.Unlock()
	go c.run(ctx, cfg, done)
	return nil
}

// Stop closes the link and waits until the background work has ended.
func (c *Core) Stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done = nil, nil
	sess := c.sess
	c.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if sess != nil {
		sess.Close()
	}
	<-done
}

// Reconnect drops the current connection, if any, and dials again without waiting.
// The app calls it when the phone changes network or comes back from sleep.
func (c *Core) Reconnect() {
	c.mu.Lock()
	sess := c.sess
	c.mu.Unlock()
	if sess != nil {
		sess.Close()
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Core) run(ctx context.Context, cfg client.Config, done chan struct{}) {
	defer close(done)
	defer c.setState(StateStopped, "")
	backoff := time.Second
	for ctx.Err() == nil {
		c.setState(StateConnecting, "")
		if fresh, err := client.Load(c.dir); err == nil && fresh.Public == cfg.Public && fresh.RelayKey == cfg.RelayKey && fresh.AgentKey == cfg.AgentKey {
			cfg.RelayAddr = fresh.RelayAddr
		}
		began := time.Now()
		err := c.serve(ctx, cfg)
		if ctx.Err() != nil {
			return
		}
		c.setState(StateOffline, plain(err))
		if time.Since(began) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
			backoff = time.Second
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// plain turns an error into a sentence for the status line.
func plain(err error) string {
	if err == nil {
		return "connection closed"
	}
	var se *ws.StatusError
	if errors.As(err, &se) {
		if se.Code == http.StatusBadGateway {
			return "Hermes is not running on the PC"
		}
		return fmt.Sprintf("Hermes refused the connection (HTTP %d)", se.Code)
	}
	if errors.Is(err, ws.ErrClosed) || errors.Is(err, io.EOF) {
		return "connection closed"
	}
	return err.Error()
}

// serve makes one connection and stays in it until it ends.
func (c *Core) serve(ctx context.Context, cfg client.Config) error {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	sess, err := client.Connect(dctx, cfg, "")
	cancel()
	if err != nil {
		return err
	}
	defer sess.Close()
	// Stop and Reconnect end this connection by closing the session, whatever it is doing at that moment.
	unhook := context.AfterFunc(ctx, func() { sess.Close() })
	defer unhook()
	c.mu.Lock()
	c.sess = sess
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.sess = nil
		c.mu.Unlock()
		c.transport.CloseIdleConnections()
		c.SpeakStop()
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	stream, err := sess.OpenFast(Service)
	if err != nil {
		return err
	}
	sock, err := ws.Dial(stream, Service, "/api/ws", []string{hermesProtocol}, dialTimeout)
	if err != nil {
		stream.Close()
		return err
	}
	defer sock.Close()
	if sock.Subprotocol != hermesProtocol {
		return errors.New("the PC runs a Hermes version this app does not understand")
	}

	// The gateway speaks first.
	sock.SetReadDeadline(time.Now().Add(dialTimeout))
	_, first, err := sock.Read()
	if err != nil {
		return err
	}
	sock.SetReadDeadline(time.Time{})
	var hello struct {
		Params struct {
			Type string `json:"type"`
		} `json:"params"`
	}
	if json.Unmarshal(first, &hello) != nil || hello.Params.Type != "gateway.ready" {
		return errors.New("unexpected first message from Hermes")
	}

	c.mu.Lock()
	c.sock = sock
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.sock = nil
		waiting := c.pending
		c.pending = map[int64]chan rpcReply{}
		c.mu.Unlock()
		for _, ch := range waiting {
			ch <- rpcReply{err: errors.New("connection lost")}
		}
	}()
	c.setState(StateOnline, "")

	for {
		_, data, err := sock.Read()
		if err != nil {
			return err
		}
		c.dispatch(data)
	}
}

func (c *Core) dispatch(data []byte) {
	var m struct {
		ID     *int64          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &m) != nil {
		return
	}
	if m.ID != nil && m.Method == "" {
		c.mu.Lock()
		ch := c.pending[*m.ID]
		delete(c.pending, *m.ID)
		c.mu.Unlock()
		if ch == nil {
			return
		}
		if m.Error != nil {
			ch <- rpcReply{err: &RPCError{Code: m.Error.Code, Message: m.Error.Message, Data: string(m.Error.Data)}}
			return
		}
		ch <- rpcReply{result: m.Result}
		return
	}
	if m.Method == "event" {
		c.emit(map[string]any{"t": "event", "e": m.Params})
		return
	}
	// Anything else the gateway sends on its own is passed on as it is.
	c.emit(map[string]any{"t": "message", "m": json.RawMessage(data)})
}

// RPCError is a refusal from Hermes.
type RPCError struct {
	Code    int
	Message string
	Data    string
}

func (e *RPCError) Error() string {
	if e.Data != "" && e.Data != "null" {
		return fmt.Sprintf("Hermes: %s (%d) %s", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("Hermes: %s (%d)", e.Message, e.Code)
}

// Call sends one request to Hermes and waits for its answer. params is a JSON object, or empty.
func (c *Core) Call(method string, params json.RawMessage, timeout time.Duration) (json.RawMessage, error) {
	if len(bytes.TrimSpace(params)) == 0 {
		params = json.RawMessage("{}")
	}
	if !json.Valid(params) {
		return nil, errors.New("params is not valid JSON")
	}
	return c.call(func(id int64) ([]byte, io.Reader, error) {
		frame, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		return frame, nil, err
	}, timeout)
}

// call sends one request, which build writes out for the number it is given, and waits for the
// answer. A request too large to hold in memory is given as its beginning and a reader for the
// rest, which is read as it is sent. The time allowed runs from the moment the request is sent:
// a large one may travel long.
func (c *Core) call(build func(id int64) ([]byte, io.Reader, error), timeout time.Duration) (json.RawMessage, error) {
	c.mu.Lock()
	sock := c.sock
	if sock == nil {
		c.mu.Unlock()
		return nil, errors.New("not connected to the PC")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	drop := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	frame, rest, err := build(id)
	if err != nil {
		drop()
		return nil, err
	}
	if rest == nil {
		err = sock.WriteText(frame)
	} else if err = sock.WriteTextFrom(io.MultiReader(bytes.NewReader(frame), rest)); err != nil {
		sock.Close() // the request may be half sent, and nothing can follow it on this connection
	}
	if err != nil {
		drop()
		return nil, errors.New("connection lost")
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.result, r.err
	case <-t.C:
		drop()
		return nil, errors.New("Hermes did not answer in time")
	}
}

// HTTPError is a refusal from one of Hermes's HTTP endpoints.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	var d struct {
		Detail any `json:"detail"`
	}
	if json.Unmarshal([]byte(e.Body), &d) == nil && d.Detail != nil {
		if s, ok := d.Detail.(string); ok {
			return s
		}
	}
	if e.Status == http.StatusBadGateway {
		return "Hermes is not running on the PC"
	}
	return fmt.Sprintf("Hermes answered HTTP %d", e.Status)
}

func (c *Core) do(method, path string, body []byte, ctype string) (*http.Response, error) {
	return c.doContext(context.Background(), method, path, body, ctype)
}

func (c *Core) doContext(ctx context.Context, method, path string, body []byte, ctype string) (*http.Response, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("path must start with /")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+Service+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil && ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.httpc.Do(req)
	if err != nil {
		return nil, errors.New("request failed: " + plainHTTP(err))
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, &HTTPError{Status: resp.StatusCode, Body: string(b)}
	}
	return resp, nil
}

func plainHTTP(err error) string {
	if strings.Contains(err.Error(), "not connected to the PC") {
		return "not connected to the PC"
	}
	return err.Error()
}

// PostJSON sends a JSON body to a Hermes HTTP endpoint and returns the JSON answer.
func (c *Core) PostJSON(path string, body []byte) ([]byte, error) {
	resp, err := c.do(http.MethodPost, path, body, "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// Get fetches a Hermes HTTP path and returns the body.
func (c *Core) Get(path string) ([]byte, error) {
	resp, err := c.do(http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// GetToFile fetches a Hermes HTTP path into a file and returns its content type. Meant for large files.
func (c *Core) GetToFile(path, dest string) (string, error) {
	resp, err := c.do(http.MethodGet, path, nil, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return resp.Header.Get("Content-Type"), nil
}

// AttachFile sends a picture from the phone to a Hermes session. The answer is Hermes's own:
// a JSON object with the path on the PC and the type, ready to go into "prompt.submit".
func (c *Core) AttachFile(sessionID, file, name string) (json.RawMessage, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if fi.Size() > MaxAttachment {
		return nil, errors.New("the file is larger than 25 MB")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = filepath.Base(file)
	}
	params, _ := json.Marshal(map[string]any{"session_id": sessionID, "content_base64": base64.StdEncoding.EncodeToString(b), "filename": name})
	return c.Call("image.attach_bytes", params, 2*time.Minute)
}

// AttachDocument sends a file that is not a picture from the phone to a Hermes session: a text,
// a PDF, a table, anything. Hermes keeps it in its folder of attachments and answers with a JSON
// object. Its "ref_text" is the words that point to the file and go into the message; its "path"
// is where the file lies on the PC. Hermes reads a text file itself and opens anything else with
// its tools. A chat of another profile than the main one is named with profile.
func (c *Core) AttachDocument(sessionID, file, name, kind, profile string) (json.RawMessage, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() > MaxDocument {
		return nil, errors.New("the file is larger than 100 MB")
	}
	if name == "" {
		name = filepath.Base(file)
	}
	if kind == "" || strings.ContainsAny(kind, ";, \t\r\n") {
		kind = "application/octet-stream"
	}
	p := map[string]any{"session_id": sessionID, "name": name}
	if profile != "" {
		p["profile"] = profile
	}
	// The request is written out by hand, and the file is read into its place while it is sent:
	// {"jsonrpc":"2.0","id":7,"method":"file.attach","params":{"name":..,"data_url":"data:..;base64,...."}}
	// Made the usual way, a file of 100 MB would lie in memory four times over. This way none of it does.
	head, _ := json.Marshal(p)
	prefix, _ := json.Marshal("data:" + kind + ";base64,")
	text := &base64Reader{src: io.LimitReader(f, fi.Size())}
	out, err := c.call(func(id int64) ([]byte, io.Reader, error) {
		frame := make([]byte, 0, len(head)+len(prefix)+128)
		frame = append(frame, `{"jsonrpc":"2.0","id":`...)
		frame = strconv.AppendInt(frame, id, 10)
		frame = append(frame, `,"method":"file.attach","params":`...)
		frame = append(frame, head[:len(head)-1]...)
		frame = append(frame, `,"data_url":`...)
		frame = append(frame, prefix[:len(prefix)-1]...)
		return frame, io.MultiReader(text, strings.NewReader(`"}}`)), nil
	}, 5*time.Minute)
	if err != nil && text.err != nil && text.err != io.EOF {
		return nil, text.err // the file could not be read to its end
	}
	return out, err
}

// base64Reader gives what src holds as base64 text, a piece at a time.
type base64Reader struct {
	src  io.Reader
	raw  []byte // a multiple of three bytes: only the last piece ends in padding
	buf  []byte
	text []byte // made and not yet given out
	err  error  // why no more is coming: io.EOF at the end of src
}

func (b *base64Reader) Read(p []byte) (int, error) {
	for len(b.text) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		if b.raw == nil {
			b.raw = make([]byte, 3*(64<<10))
			b.buf = make([]byte, 0, base64.StdEncoding.EncodedLen(len(b.raw)))
		}
		n, err := io.ReadFull(b.src, b.raw)
		if err == io.ErrUnexpectedEOF {
			err = io.EOF
		}
		b.err = err
		b.text = base64.StdEncoding.AppendEncode(b.buf[:0], b.raw[:n])
	}
	n := copy(p, b.text)
	b.text = b.text[n:]
	return n, nil
}

// ForgetFiles asks the PC to delete files this phone sent to Hermes, by the paths Hermes gave for
// them. It is how a temporary chat leaves nothing of the user's behind. The PC deletes only
// what lies in Hermes's folders of uploads.
func (c *Core) ForgetFiles(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	body, _ := json.Marshal(map[string]any{"paths": paths})
	_, err := c.PostJSON("/caduceus/forget", body)
	return err
}

// Transcribe sends a voice recording to the PC and returns the text Hermes heard.
func (c *Core) Transcribe(file, mime string) (string, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	if fi.Size() > MaxAttachment {
		return "", errors.New("the recording is larger than 25 MB")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return c.TranscribeBytes(b, mime)
}

// fastTranscript carries 16 kHz mono speech over the encrypted PC link.
// An unavailable offline recognizer must never fall back to a cloud service.
func (c *Core) fastTranscript(pcm []byte, language string) (string, error) {
	result, err := c.recognizeLocal(context.Background(), pcm, language, false)
	return result.Transcript, err
}

type recognition struct {
	OK         bool   `json:"ok"`
	Transcript string `json:"transcript"`
	Device     string `json:"device"`
}

func (c *Core) recognizeLocal(ctx context.Context, pcm []byte, language string, realtime bool) (recognition, error) {
	var result recognition
	if len(pcm)%4 != 0 {
		return result, errors.New("incomplete microphone frame")
	}
	path := "/caduceus/transcribe?language=" + url.QueryEscape(language)
	if realtime {
		path += "&realtime=1"
	}
	resp, err := c.doContext(ctx, http.MethodPost, path, voicepcm.Pack(pcm), voicepcm.MediaType)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result); err != nil || !result.OK {
		return recognition{}, errors.New("offline recognizer unavailable")
	}
	return result, nil
}

// TranscribeBytes is Transcribe for a recording that is already in memory.
func (c *Core) TranscribeBytes(b []byte, mime string) (string, error) {
	body, _ := json.Marshal(map[string]string{"data_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b), "mime_type": mime})
	out, err := c.PostJSON("/api/audio/transcribe", body)
	if err != nil {
		return "", err
	}
	var r struct {
		OK         bool   `json:"ok"`
		Transcript string `json:"transcript"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", errors.New("unexpected answer from Hermes")
	}
	return strings.TrimSpace(r.Transcript), nil
}

// ErrNoVoice is what Speak returns when nobody on the PC may read the text: the PC has no voice
// of its own for it, and the user did not allow Hermes's voice.
var ErrNoVoice = errors.New("The PC has no voice of its own for this text, and a voice from the internet is not allowed in the settings")

// Speak asks the PC to read text aloud and saves the audio next to destBase, adding the right
// extension. It returns the full file name. The voice made on the PC reads it when it can;
// Hermes's voice is asked only when the user allowed it.
func (c *Core) Speak(text, destBase string) (string, error) {
	body, _ := json.Marshal(map[string]string{"text": text})
	c.LocalVoice()
	c.mu.Lock()
	voices := c.lockedVoices()
	mode := c.voiceMode
	c.mu.Unlock()
	out, err := c.localSpeech(text, false, voices, mode)
	if out == nil {
		if voices != nil {
			return "", ErrNoVoice
		}
		c.mu.Lock()
		online := c.onlineVoice
		c.mu.Unlock()
		if !online {
			return "", ErrNoVoice
		}
		out, err = c.hermesSpeech(body)
	}
	if err != nil {
		return "", err
	}
	var r struct {
		DataURL  string `json:"data_url"`
		MimeType string `json:"mime_type"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", errors.New("unexpected answer from Hermes")
	}
	_, enc, ok := strings.Cut(r.DataURL, ",")
	if !ok {
		return "", errors.New("Hermes returned no audio")
	}
	audio, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(audio) == 0 {
		return "", errors.New("Hermes returned no audio")
	}
	ext := ".mp3"
	switch strings.ToLower(strings.TrimSpace(strings.Split(r.MimeType, ";")[0])) {
	case "audio/ogg":
		ext = ".ogg"
	case "audio/wav", "audio/x-wav", "audio/wave":
		ext = ".wav"
	case "audio/flac":
		ext = ".flac"
	}
	dest := destBase + ext
	if err := os.WriteFile(dest, audio, 0o600); err != nil {
		return "", err
	}
	return dest, nil
}
