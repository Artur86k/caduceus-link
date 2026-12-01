package desktop

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// fakeBox is a stand-in for a Linux server: an SSH server that understands exactly the commands
// the installer sends and keeps track of what they would have changed.
type fakeBox struct {
	t        *testing.T
	addr     string
	finger   string
	password string
	version  string // what the relay program on the server calls itself

	mu        sync.Mutex
	logins    int // password attempts seen
	commands  []string
	uid       string
	sudo      bool
	arch      string
	systemd   bool
	ufw       bool
	ufwOpen   bool
	otherPort bool // something else listens on the relay port
	tmp       map[string][]byte
	binary    []byte
	unit      string
	active    bool
}

func newFakeBox(t *testing.T) *fakeBox {
	b := &fakeBox{t: t, password: "correct horse", uid: "0", arch: "x86_64", systemd: true, tmp: map[string][]byte{}}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	b.finger = ssh.FingerprintSHA256(signer.PublicKey())
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			b.mu.Lock()
			b.logins++
			b.mu.Unlock()
			if string(pw) == b.password {
				return nil, nil
			}
			return nil, fmt.Errorf("wrong password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b.addr = ln.Addr().String()
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go b.serve(c, cfg)
		}
	}()
	return b
}

func (b *fakeBox) serve(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, rq, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for r := range rq {
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				cmd := string(r.Payload[4 : 4+binary.BigEndian.Uint32(r.Payload)])
				r.Reply(true, nil)
				stdin, _ := io.ReadAll(ch)
				out, code := b.exec(cmd, stdin)
				io.WriteString(ch, out)
				ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, uint32(code)))
				return
			}
		}()
	}
}

func (b *fakeBox) exec(cmd string, stdin []byte) (string, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.commands = append(b.commands, cmd)
	root := b.uid == "0"
	// Anything that changes the system needs root, directly or through sudo.
	privileged := func() bool { return root || (b.sudo && strings.Contains(cmd, "sudo -n ")) }
	switch {
	case strings.HasPrefix(cmd, "echo arch=$(uname -m)"):
		var o strings.Builder
		fmt.Fprintf(&o, "arch=%s\nuid=%s\nos=Fake Linux 1.0\n", b.arch, b.uid)
		if b.systemd {
			o.WriteString("systemd=1\n")
		}
		if !root && b.sudo {
			o.WriteString("sudo=1\n")
		}
		if b.binary != nil {
			sum := sha256.Sum256(b.binary)
			fmt.Fprintf(&o, "installed=1\nsum=%x\nrelayver=%s\n", sum, b.version)
		}
		state, listen := "inactive", "0"
		if b.active {
			state, listen = "active", "1"
		}
		if b.otherPort {
			listen = "1"
		}
		fmt.Fprintf(&o, "active=%s\nenabled=enabled\nlisten=%s\n", state, listen)
		if b.ufw {
			o.WriteString("ufw=Status: active\n")
		} else {
			o.WriteString("ufw=\n")
		}
		if b.ufwOpen {
			o.WriteString("ufwopen=1\n")
		}
		return o.String(), 0
	case strings.HasPrefix(cmd, "umask 077 && cat > /tmp/caduceus-upload-"):
		b.tmp[strings.TrimPrefix(cmd, "umask 077 && cat > ")] = stdin
		return "", 0
	case strings.HasPrefix(cmd, "sha256sum /tmp/caduceus-upload-"):
		name := strings.Fields(cmd)[1]
		sum := sha256.Sum256(b.tmp[name])
		return hex.EncodeToString(sum[:]) + "\n", 0
	case strings.Contains(cmd, "install -m 0755 -o root -g root /tmp/caduceus-upload-"):
		if !privileged() {
			return "install: permission denied", 1
		}
		for name, data := range b.tmp {
			if strings.Contains(cmd, name+" "+remoteBinary) {
				b.binary = data
				delete(b.tmp, name)
				return "", 0
			}
		}
		return "install: no such file", 1
	case strings.Contains(cmd, "tee "+remoteUnit):
		if !privileged() {
			return "tee: permission denied", 1
		}
		b.unit = string(stdin)
		return "", 0
	case strings.Contains(cmd, "systemctl daemon-reload"):
		if !privileged() || b.binary == nil || b.unit == "" {
			return "Failed to restart caduceus-relay.service", 1
		}
		b.active = true
		return "", 0
	case strings.Contains(cmd, "ufw allow "):
		if !privileged() {
			return "ERROR: You need to be root to run this script", 1
		}
		b.ufwOpen = true
		return "Rule added\n", 0
	case cmd == "systemctl is-active "+serviceName:
		if b.active {
			return "active\n", 0
		}
		return "inactive\n", 3
	case strings.Contains(cmd, remoteBinary+" relay invite --public "):
		if !privileged() {
			return "open /var/lib/caduceus/relay.json: permission denied", 1
		}
		return "Paste this on the PC, after \"caduceus agent init\". Treat it like a password:\n\ncad-relay:RkFLRS1JTlZJVEU\n", 0
	case strings.HasPrefix(cmd, "rm -f /tmp/caduceus-upload-"):
		delete(b.tmp, strings.TrimPrefix(cmd, "rm -f "))
		return "", 0
	}
	b.t.Errorf("the installer sent a command the test does not know: %s", cmd)
	return "unknown command", 127
}

func (b *fakeBox) target() SSHTarget {
	host, port, _ := net.SplitHostPort(b.addr)
	p, _ := strconv.Atoi(port)
	return SSHTarget{Host: host, Port: p, User: "root", Password: b.password, Fingerprint: b.finger}
}

func (b *fakeBox) ran(part string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.commands {
		if strings.Contains(c, part) {
			return true
		}
	}
	return false
}

func localBinary(t *testing.T) (string, []byte) {
	data := make([]byte, 300_000)
	rand.Read(data)
	p := filepath.Join(t.TempDir(), "caduceus-linux-amd64")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p, data
}

func TestHostKeyIsSeenBeforeAnyLogin(t *testing.T) {
	b := newFakeBox(t)
	info, err := HostKey(context.Background(), b.target())
	if err != nil {
		t.Fatal(err)
	}
	if info.Fingerprint != b.finger || info.Type != "ssh-ed25519" {
		t.Fatalf("got %+v, server key is %s", info, b.finger)
	}
	if b.logins != 0 {
		t.Fatal("a password was sent while only looking at the server key")
	}
}

func TestLoginRefusesAnotherServerKey(t *testing.T) {
	b := newFakeBox(t)
	tgt := b.target()
	tgt.Fingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	_, err := Check(context.Background(), tgt, DefaultRelayPort, false)
	if err == nil || !strings.Contains(err.Error(), "different key") {
		t.Fatalf("expected a key mismatch, got %v", err)
	}
	if b.logins != 0 {
		t.Fatal("the password was sent to a server with the wrong key")
	}
	tgt.Fingerprint = ""
	if _, err := Check(context.Background(), tgt, DefaultRelayPort, false); err == nil {
		t.Fatal("a login without a confirmed key must be refused")
	}
}

func TestWrongPassword(t *testing.T) {
	b := newFakeBox(t)
	tgt := b.target()
	tgt.Password = "wrong"
	_, err := Check(context.Background(), tgt, DefaultRelayPort, false)
	if err == nil || err.Error() != "the server refused the login" {
		t.Fatalf("got %v", err)
	}
}

func TestInstallOnFreshServer(t *testing.T) {
	b := newFakeBox(t)
	b.ufw = true
	bin, data := localBinary(t)

	p, err := Check(context.Background(), b.target(), DefaultRelayPort, true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Arch != "amd64" || !p.Root || p.Installed || len(p.Problems) != 0 || !p.Firewall || p.FirewallOpen {
		t.Fatalf("probe: %+v", p)
	}
	if len(p.Plan) != 5 || !strings.Contains(p.Plan[3], "ufw allow 47900/tcp") {
		t.Fatalf("plan: %q", p.Plan)
	}
	if b.binary != nil || b.unit != "" || b.active {
		t.Fatal("looking at the server changed it")
	}

	var said []string
	invite, err := Install(context.Background(), b.target(), InstallOptions{
		Port: DefaultRelayPort, PublicAddr: "203.0.113.7:47900", OpenFirewall: true, Binary: bin,
	}, func(s string) { said = append(said, s) })
	if err != nil {
		t.Fatal(err)
	}
	if invite != "cad-relay:RkFLRS1JTlZJVEU" {
		t.Fatalf("invite = %q", invite)
	}
	if !bytes.Equal(b.binary, data) {
		t.Fatal("the program on the server is not the one that was sent")
	}
	if !strings.Contains(b.unit, "relay run --listen :47900 --state /var/lib/caduceus") || !strings.Contains(b.unit, "DynamicUser=yes") {
		t.Fatalf("unit file:\n%s", b.unit)
	}
	if !b.active || !b.ufwOpen {
		t.Fatalf("active=%v ufwOpen=%v", b.active, b.ufwOpen)
	}
	if len(b.tmp) != 0 {
		t.Fatal("the upload was left in /tmp")
	}
	if !b.ran("relay invite --public 203.0.113.7:47900 --state /var/lib/caduceus") {
		t.Fatal("the invite was not asked for the public address")
	}
	if len(said) < 6 || said[len(said)-1] != "Done" {
		t.Fatalf("progress: %q", said)
	}
}

func TestInstallLeavesFirewallAloneUnlessAsked(t *testing.T) {
	b := newFakeBox(t)
	b.ufw = true
	bin, _ := localBinary(t)
	if _, err := Install(context.Background(), b.target(), InstallOptions{Port: DefaultRelayPort, PublicAddr: "h:47900", Binary: bin}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if b.ufwOpen || b.ran("ufw allow") {
		t.Fatal("the firewall was changed without permission")
	}
}

func TestInstallThroughSudo(t *testing.T) {
	b := newFakeBox(t)
	b.uid, b.sudo = "1000", true
	bin, data := localBinary(t)
	if _, err := Install(context.Background(), b.target(), InstallOptions{Port: 5000, PublicAddr: "relay.example.com:5000", Binary: bin}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.binary, data) || !strings.Contains(b.unit, "--listen :5000") {
		t.Fatal("not installed through sudo")
	}
}

func TestServerProblemsStopTheInstaller(t *testing.T) {
	bin, _ := localBinary(t)
	cases := map[string]func(*fakeBox){
		"not root":    func(b *fakeBox) { b.uid = "1000" },
		"no systemd":  func(b *fakeBox) { b.systemd = false },
		"odd cpu":     func(b *fakeBox) { b.arch = "riscv64" },
		"port in use": func(b *fakeBox) { b.otherPort = true },
	}
	for name, breakIt := range cases {
		b := newFakeBox(t)
		breakIt(b)
		p, err := Check(context.Background(), b.target(), DefaultRelayPort, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(p.Problems) == 0 || len(p.Plan) != 0 {
			t.Fatalf("%s: probe found no problem: %+v", name, p)
		}
		if _, err := Install(context.Background(), b.target(), InstallOptions{Port: DefaultRelayPort, PublicAddr: "h:47900", Binary: bin}, func(string) {}); err == nil {
			t.Fatalf("%s: the installer went ahead", name)
		}
		if b.binary != nil || b.unit != "" || len(b.tmp) != 0 {
			t.Fatalf("%s: the server was changed", name)
		}
	}
}

func TestReuseChangesNothing(t *testing.T) {
	b := newFakeBox(t)
	if _, err := Install(context.Background(), b.target(), InstallOptions{Port: DefaultRelayPort, PublicAddr: "h:47900", ReuseOnly: true}, func(string) {}); err == nil {
		t.Fatal("there is no relay to reuse on an empty server")
	}
	b.binary, b.unit, b.active = []byte("existing"), "existing unit", true
	invite, err := Install(context.Background(), b.target(), InstallOptions{Port: DefaultRelayPort, PublicAddr: "h:47900", ReuseOnly: true}, func(string) {})
	if err != nil || invite == "" {
		t.Fatalf("invite %q, err %v", invite, err)
	}
	if string(b.binary) != "existing" || b.unit != "existing unit" || b.ran("cat >") || b.ran("systemctl daemon-reload") || b.ran("tee ") {
		t.Fatal("reusing a relay changed the server")
	}
}

func TestBadPublicAddressIsRefusedLocally(t *testing.T) {
	b := newFakeBox(t)
	for _, addr := range []string{"h:47900; rm -rf /", "$(reboot):1", "no-port", "a b:1"} {
		if _, err := Install(context.Background(), b.target(), InstallOptions{Port: DefaultRelayPort, PublicAddr: addr}, func(string) {}); err == nil {
			t.Fatalf("%q was accepted", addr)
		}
	}
	if len(b.commands) != 0 {
		t.Fatal("a bad address reached the server")
	}
}

// "Update the relay" has nothing to do when the server already runs the program this PC brings,
// and says which version is there when it is another one.
func TestCheckTellsWhenTheRelayIsUpToDate(t *testing.T) {
	b := newFakeBox(t)
	bin, data := localBinary(t)
	old := relayBinaryFor
	relayBinaryFor = func(string) (string, error) { return bin, nil }
	defer func() { relayBinaryFor = old }()

	b.binary, b.unit, b.active, b.version = []byte("an older program"), "unit", true, "0.1.0"
	p, err := Check(context.Background(), b.target(), DefaultRelayPort, false)
	if err != nil || p.UpToDate || p.InstalledVersion != "0.1.0" {
		t.Fatalf("an older relay: %+v, err %v", p, err)
	}
	b.binary, b.version = data, "0.1.2"
	p, err = Check(context.Background(), b.target(), DefaultRelayPort, false)
	if err != nil || !p.UpToDate || p.InstalledVersion != "0.1.2" || len(p.Problems) != 0 {
		t.Fatalf("the same relay: %+v, err %v", p, err)
	}
	// What is not a version number is not shown as one.
	b.version = "sh: not found; rm -rf"
	if p, _ = Check(context.Background(), b.target(), DefaultRelayPort, false); p.InstalledVersion != "" {
		t.Fatalf("version taken from %q: %q", b.version, p.InstalledVersion)
	}
}

func TestUpdateMakesNoInvite(t *testing.T) {
	b := newFakeBox(t)
	bin, data := localBinary(t)
	b.binary, b.unit, b.active = []byte("old program"), "old unit", true

	p, err := Check(context.Background(), b.target(), DefaultRelayPort, false)
	if err != nil || len(p.Problems) != 0 {
		t.Fatalf("probe: %+v, err %v", p, err)
	}
	steps := PlanForUpdate(p.Plan)
	if len(steps) != len(p.Plan) || strings.Contains(strings.Join(steps, " "), "invite") || !strings.Contains(steps[len(steps)-1], "Keep this PC's registration") {
		t.Fatalf("plan for an update: %q", steps)
	}

	invite, err := Install(context.Background(), b.target(), InstallOptions{
		Port: DefaultRelayPort, PublicAddr: "203.0.113.7:47900", UpdateOnly: true, Binary: bin,
	}, func(string) {})
	if err != nil || invite != "" {
		t.Fatalf("invite %q, err %v", invite, err)
	}
	if !bytes.Equal(b.binary, data) || !b.active {
		t.Fatal("the relay was not replaced and left running")
	}
	if b.ran("relay invite") {
		t.Fatal("an update must not make a new invite")
	}
}

// The checks in these tests are about the server, not about which files lie next to the test program.
func init() {
	relayBinaryFor = func(arch string) (string, error) { return "caduceus-linux-" + arch, nil }
}
