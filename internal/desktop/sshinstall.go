package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// This file installs the relay on the user's own server over SSH, for people who would rather not
// type the commands themselves. Everything it does on the server is listed in Plan before it runs,
// and the login is used once and never written to disk or to the log.

const (
	remoteBinary = "/usr/local/bin/caduceus"
	remoteUnit   = "/etc/systemd/system/caduceus-relay.service"
	remoteState  = "/var/lib/caduceus"
	serviceName  = "caduceus-relay"
	// DefaultRelayPort is the port the relay listens on unless the user picks another.
	DefaultRelayPort = 47900
)

// unitFile is the systemd service the installer writes. The relay runs as a throwaway user with
// no access to the rest of the server.
func unitFile(port int) string {
	return `[Unit]
Description=Caduceus Link Relay (passes on end-to-end encrypted links between phones and PCs)
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=` + remoteBinary + ` relay run --listen :` + strconv.Itoa(port) + ` --state ` + remoteState + `
Restart=always
RestartSec=3
DynamicUser=yes
StateDirectory=caduceus
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6
LockPersonality=yes
MemoryDenyWriteExecute=yes
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
`
}

// SSHTarget is how to reach the server. Exactly one of Password and KeyFile is used.
type SSHTarget struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Password    string `json:"password"`
	KeyFile     string `json:"key_file"`
	Passphrase  string `json:"passphrase"`
	Fingerprint string `json:"fingerprint"` // the server key the user confirmed, as "SHA256:..."
}

func (t SSHTarget) addr() string {
	port := t.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(strings.TrimSpace(t.Host), strconv.Itoa(port))
}

// HostKeyInfo is what the user checks before any login is sent.
type HostKeyInfo struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	// Known is "match" when this PC has connected to the server before and the key is the same,
	// "changed" when it has and the key differs, and "new" otherwise.
	Known string `json:"known"`
}

var errGotKey = errors.New("host key seen")

func knownHostsFile() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".ssh", "known_hosts")
}

// HostKey connects far enough to see the server's key and stops before any login.
func HostKey(ctx context.Context, t SSHTarget) (HostKeyInfo, error) {
	var info HostKeyInfo
	var seen ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User:    "caduceus-hostkey-check",
		Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = key
			return errGotKey
		},
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", t.addr())
	if err != nil {
		return info, errors.New("cannot reach the server: " + err.Error())
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	_, _, _, err = ssh.NewClientConn(conn, t.addr(), cfg)
	if seen == nil {
		if err == nil {
			err = errors.New("no key received")
		}
		return info, errors.New("this does not look like an SSH server: " + err.Error())
	}
	info.Fingerprint = ssh.FingerprintSHA256(seen)
	info.Type = seen.Type()
	info.Known = "new"
	if kh := knownHostsFile(); kh != "" {
		if check, err := knownhosts.New(kh); err == nil {
			tcp, _ := net.ResolveTCPAddr("tcp", conn.RemoteAddr().String())
			err := check(t.addr(), tcp, seen)
			var ke *knownhosts.KeyError
			switch {
			case err == nil:
				info.Known = "match"
			case errors.As(err, &ke) && len(ke.Want) > 0:
				info.Known = "changed"
			}
		}
	}
	return info, nil
}

func authMethods(t SSHTarget) ([]ssh.AuthMethod, error) {
	if t.KeyFile != "" {
		pem, err := os.ReadFile(t.KeyFile)
		if err != nil {
			return nil, errors.New("cannot read the key file: " + err.Error())
		}
		signer, err := ssh.ParsePrivateKey(pem)
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			if t.Passphrase == "" {
				return nil, errors.New("this key file is protected by a passphrase")
			}
			signer, err = ssh.ParsePrivateKeyWithPassphrase(pem, []byte(t.Passphrase))
		}
		if err != nil {
			return nil, errors.New("cannot use the key file: " + err.Error())
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	if t.Password == "" {
		return nil, errors.New("give a password or a key file")
	}
	pw := t.Password
	return []ssh.AuthMethod{
		ssh.Password(pw),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = pw
			}
			return answers, nil
		}),
	}, nil
}

// dial logs in. It refuses any server whose key is not the one the user confirmed.
func dial(ctx context.Context, t SSHTarget) (*ssh.Client, error) {
	if t.Fingerprint == "" {
		return nil, errors.New("the server key has not been confirmed")
	}
	if strings.TrimSpace(t.User) == "" {
		return nil, errors.New("give the user name")
	}
	auth, err := authMethods(t)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:    strings.TrimSpace(t.User),
		Auth:    auth,
		Timeout: 15 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != t.Fingerprint {
				return errors.New("the server shows a different key than the one you confirmed")
			}
			return nil
		},
	}
	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", t.addr())
	if err != nil {
		return nil, errors.New("cannot reach the server: " + err.Error())
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, chans, reqs, err := ssh.NewClientConn(conn, t.addr(), cfg)
	if err != nil {
		conn.Close()
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, errors.New("the server refused the login")
		}
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// run executes one command on the server and returns what it printed.
func run(ctx context.Context, c *ssh.Client, cmd string, stdin io.Reader, limit time.Duration) (string, error) {
	s, err := c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	// Normal and error output arrive on two goroutines, so the shared buffer needs a lock.
	out := &lockedBuffer{}
	s.Stdout, s.Stderr, s.Stdin = out, out, stdin
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case err := <-done:
		text := strings.TrimSpace(out.String())
		if err != nil {
			if text == "" {
				text = err.Error()
			}
			if len(text) > 600 {
				text = text[len(text)-600:]
			}
			return text, errors.New(text)
		}
		return text, nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(limit):
		return "", errors.New("the server did not answer in time")
	}
}

// Probe is what was found on the server, without changing anything there.
type Probe struct {
	Arch           string `json:"arch"` // amd64 or arm64, empty when unsupported
	OS             string `json:"os"`
	Root           bool   `json:"root"`
	Sudo           bool   `json:"sudo"`
	Systemd        bool   `json:"systemd"`
	Installed      bool   `json:"installed"`
	ServiceActive  bool   `json:"service_active"`
	ServiceEnabled bool   `json:"service_enabled"`
	PortInUse      bool   `json:"port_in_use"` // by something that is not our relay
	Firewall       bool   `json:"firewall"`    // ufw is switched on
	FirewallOpen   bool   `json:"firewall_open"`
	// InstalledVersion is the version the relay program on the server names, "" when unknown.
	InstalledVersion string `json:"installed_version"`
	// UpToDate says the relay program on the server is, byte for byte, the one this PC would copy.
	UpToDate  bool     `json:"up_to_date"`
	remoteSum string   // SHA-256 of the program on the server
	Problems  []string `json:"problems"` // reasons the installer cannot run
	Plan      []string `json:"plan"`     // what Install would do, in order
}

func probeScript(port int) string {
	p := strconv.Itoa(port)
	return `echo arch=$(uname -m)
echo uid=$(id -u)
. /etc/os-release 2>/dev/null; echo "os=$PRETTY_NAME"
command -v systemctl >/dev/null 2>&1 && echo systemd=1
S=""; if [ "$(id -u)" != 0 ]; then S="sudo -n"; sudo -n true 2>/dev/null && echo sudo=1; fi
[ -x ` + remoteBinary + ` ] && echo installed=1
[ -x ` + remoteBinary + ` ] && echo "sum=$(sha256sum ` + remoteBinary + ` 2>/dev/null | cut -d' ' -f1)"
[ -x ` + remoteBinary + ` ] && echo "relayver=$(` + remoteBinary + ` 2>&1 | head -1 | cut -d' ' -f2)"
echo "active=$(systemctl is-active ` + serviceName + ` 2>/dev/null)"
echo "enabled=$(systemctl is-enabled ` + serviceName + ` 2>/dev/null)"
echo "listen=$( (ss -ltnH 2>/dev/null || true) | grep -c ":` + p + ` ")"
echo "ufw=$( ($S ufw status 2>/dev/null || true) | head -1)"
($S ufw status 2>/dev/null || true) | grep -q "^` + p + `/tcp" && echo ufwopen=1
true`
}

func parseProbe(out string, port int, openFirewall bool) Probe {
	kv := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			kv[k] = strings.TrimSpace(v)
		}
	}
	p := Probe{OS: kv["os"], Root: kv["uid"] == "0", Sudo: kv["sudo"] == "1", Systemd: kv["systemd"] == "1",
		Installed: kv["installed"] == "1", ServiceActive: kv["active"] == "active", ServiceEnabled: kv["enabled"] == "enabled",
		Firewall: strings.Contains(strings.ToLower(kv["ufw"]), "status: active"), FirewallOpen: kv["ufwopen"] == "1"}
	switch kv["arch"] {
	case "x86_64", "amd64":
		p.Arch = "amd64"
	case "aarch64", "arm64":
		p.Arch = "arm64"
	}
	p.PortInUse = kv["listen"] != "" && kv["listen"] != "0" && !p.ServiceActive
	// Run without a command the relay program names itself: "caduceus 0.1.2 - ...".
	if versionWord.MatchString(kv["relayver"]) {
		p.InstalledVersion = kv["relayver"]
	}
	if sumWord.MatchString(kv["sum"]) {
		p.remoteSum = kv["sum"]
	}

	if p.Arch == "" {
		p.Problems = append(p.Problems, "This server's processor type ("+kv["arch"]+") is not supported. The relay is built for x86-64 and ARM64.")
	}
	if !p.Systemd {
		p.Problems = append(p.Problems, "This server does not use systemd, which the installer needs to keep the relay running.")
	}
	if !p.Root && !p.Sudo {
		p.Problems = append(p.Problems, "This user is not root and cannot use sudo without a password. Log in as root, or install the relay by hand.")
	}
	if p.PortInUse {
		p.Problems = append(p.Problems, fmt.Sprintf("Port %d is already used by another program on the server. Choose another port.", port))
	}
	p.Plan = plan(p, port, openFirewall)
	return p
}

func plan(p Probe, port int, openFirewall bool) []string {
	if len(p.Problems) > 0 {
		return nil
	}
	verb := "Copy"
	if p.Installed {
		verb = "Replace"
	}
	steps := []string{
		fmt.Sprintf("%s the relay program at %s (about 8 MB)", verb, remoteBinary),
		"Write the service file " + remoteUnit,
		fmt.Sprintf("Start the service %q on port %d and make it start with the server", serviceName, port),
	}
	if p.Firewall && !p.FirewallOpen {
		if openFirewall {
			steps = append(steps, fmt.Sprintf("Open port %d in the server's firewall (ufw allow %d/tcp)", port, port))
		} else {
			steps = append(steps, fmt.Sprintf("Leave the firewall alone. Port %d is closed in ufw, so you must open it yourself", port))
		}
	}
	steps = append(steps, "Read the invite code this PC needs to register with the relay")
	return steps
}

// Check logs in and looks at the server without changing it.
func Check(ctx context.Context, t SSHTarget, port int, openFirewall bool) (Probe, error) {
	c, err := dial(ctx, t)
	if err != nil {
		return Probe{}, err
	}
	defer c.Close()
	out, err := run(ctx, c, probeScript(port), nil, 30*time.Second)
	if err != nil {
		return Probe{}, errors.New("could not inspect the server: " + err.Error())
	}
	p := parseProbe(out, port, openFirewall)
	if p.Arch != "" {
		if local, err := relayBinaryFor(p.Arch); err == nil {
			if data, err := os.ReadFile(local); err == nil && p.Installed && p.remoteSum != "" {
				sum := sha256.Sum256(data)
				p.UpToDate = hex.EncodeToString(sum[:]) == p.remoteSum
			}
		}
		if _, err := relayBinaryFor(p.Arch); err != nil {
			p.Problems = append(p.Problems, "The relay program for this server (caduceus-linux-"+p.Arch+") is not on this PC, so it cannot be installed or updated from here. "+
				"It comes in the folder \"relay\" of the Caduceus Link Desktop download: keep that folder next to caduceus-desktop.exe. A relay that already runs on the server can still be used.")
			p.Plan = nil
		}
	}
	return p, nil
}

var (
	versionWord = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,30}$`)
	sumWord     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// relayBinaryFor is how the relay program is found. Tests put their own in its place.
var relayBinaryFor = relayBinary

// relayBinary finds the relay program for the server's processor type. It ships next to this program.
func relayBinary(arch string) (string, error) {
	name := "caduceus-linux-" + arch
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, d, filepath.Join(d, "bin"), filepath.Join(d, "relay"))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd, filepath.Join(wd, "bin"))
	}
	dirs = append(dirs, "/usr/share/caduceus-link/relay") // where the Linux package puts it
	for _, d := range dirs {
		if p := filepath.Join(d, name); fileExists(p) {
			return p, nil
		}
	}
	return "", errors.New("the relay program " + name + " was not found. It comes in the folder \"relay\" of the download: keep that folder next to this program")
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// PlanForUpdate is the plan for a PC that is already registered with the relay on this server:
// the same steps, but no new invite, and a word about what the restart means.
func PlanForUpdate(steps []string) []string {
	if len(steps) == 0 {
		return steps
	}
	out := append([]string(nil), steps[:len(steps)-1]...)
	return append(out, "Keep this PC's registration and every pairing. Phones are cut off for a few seconds while the relay restarts")
}

var safeAddr = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]+$`)

var inviteLine = regexp.MustCompile(`(?m)^cad-relay:[A-Za-z0-9_\-]+\s*$`)

// InstallOptions says what the installer may do.
type InstallOptions struct {
	Port         int    // relay port on the server
	PublicAddr   string // how PCs and phones reach the relay, HOST:PORT
	OpenFirewall bool   // add a ufw rule when ufw is on and the port is closed
	ReuseOnly    bool   // change nothing; only read the invite of a relay that is already running
	UpdateOnly   bool   // replace the program and restart it, but make no invite: the PC is registered already
	Binary       string // local relay program to upload; found automatically when empty
}

// Install puts the relay on the server and returns the invite code for this PC.
// say is called with one plain sentence per step.
func Install(ctx context.Context, t SSHTarget, o InstallOptions, say func(string)) (string, error) {
	if o.Port <= 0 || o.Port > 65535 {
		return "", errors.New("the relay port must be between 1 and 65535")
	}
	if _, _, err := net.SplitHostPort(o.PublicAddr); err != nil || !safeAddr.MatchString(o.PublicAddr) {
		return "", errors.New("the public address must look like HOST:PORT")
	}
	say("Logging in to " + t.Host)
	c, err := dial(ctx, t)
	if err != nil {
		return "", err
	}
	defer c.Close()

	say("Looking at the server")
	out, err := run(ctx, c, probeScript(o.Port), nil, 30*time.Second)
	if err != nil {
		return "", errors.New("could not inspect the server: " + err.Error())
	}
	p := parseProbe(out, o.Port, o.OpenFirewall)
	sudo := ""
	if !p.Root {
		sudo = "sudo -n "
	}

	if o.ReuseOnly {
		if !p.Installed || !p.ServiceActive {
			return "", errors.New("no running relay was found on this server")
		}
	} else {
		if len(p.Problems) > 0 {
			return "", errors.New(p.Problems[0])
		}
		local := o.Binary
		if local == "" {
			if local, err = relayBinaryFor(p.Arch); err != nil {
				return "", err
			}
		}
		data, err := os.ReadFile(local)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		var r [6]byte
		rand.Read(r[:])
		tmp := "/tmp/caduceus-upload-" + hex.EncodeToString(r[:])

		say(fmt.Sprintf("Copying the relay program (%.1f MB)", float64(len(data))/1e6))
		if _, err := run(ctx, c, "umask 077 && cat > "+tmp, bytes.NewReader(data), 5*time.Minute); err != nil {
			return "", errors.New("upload failed: " + err.Error())
		}
		got, err := run(ctx, c, "sha256sum "+tmp+" | cut -d' ' -f1", nil, time.Minute)
		if err != nil || got != hex.EncodeToString(sum[:]) {
			run(ctx, c, "rm -f "+tmp, nil, 20*time.Second)
			return "", errors.New("the copy on the server does not match the original")
		}
		say("Installing it at " + remoteBinary)
		if _, err := run(ctx, c, sudo+"install -m 0755 -o root -g root "+tmp+" "+remoteBinary+" && rm -f "+tmp, nil, time.Minute); err != nil {
			run(ctx, c, "rm -f "+tmp, nil, 20*time.Second)
			return "", errors.New("could not install the program: " + err.Error())
		}
		say("Writing the service file")
		if _, err := run(ctx, c, sudo+"tee "+remoteUnit+" >/dev/null", strings.NewReader(unitFile(o.Port)), time.Minute); err != nil {
			return "", errors.New("could not write the service file: " + err.Error())
		}
		say("Starting the relay")
		start := sudo + "systemctl daemon-reload && " + sudo + "systemctl enable " + serviceName + " >/dev/null 2>&1 && " + sudo + "systemctl restart " + serviceName
		if _, err := run(ctx, c, start, nil, time.Minute); err != nil {
			return "", errors.New("could not start the relay: " + err.Error())
		}
		if p.Firewall && !p.FirewallOpen && o.OpenFirewall {
			say(fmt.Sprintf("Opening port %d in the firewall", o.Port))
			if _, err := run(ctx, c, fmt.Sprintf("%sufw allow %d/tcp", sudo, o.Port), nil, time.Minute); err != nil {
				return "", errors.New("could not open the firewall port: " + err.Error())
			}
		}
		active := false
		for i := 0; i < 10 && !active; i++ {
			st, _ := run(ctx, c, "systemctl is-active "+serviceName, nil, 20*time.Second)
			if active = st == "active"; !active {
				time.Sleep(time.Second)
			}
		}
		if !active {
			why, _ := run(ctx, c, sudo+"journalctl -u "+serviceName+" -n 5 --no-pager -o cat", nil, 20*time.Second)
			return "", errors.New("the relay did not stay running: " + why)
		}
	}

	if o.UpdateOnly {
		say("Done")
		return "", nil
	}
	say("Reading the invite code")
	out, err = run(ctx, c, sudo+remoteBinary+" relay invite --public "+o.PublicAddr+" --state "+remoteState, nil, time.Minute)
	if err != nil {
		return "", errors.New("could not read the invite code: " + err.Error())
	}
	invite := strings.TrimSpace(inviteLine.FindString(out))
	if invite == "" {
		return "", errors.New("the relay did not print an invite code")
	}
	say("Done")
	return invite, nil
}

// ManualSteps are the commands for people who install the relay themselves.
func ManualSteps(host string, port int) []string {
	if host == "" {
		host = "YOUR-SERVER"
	}
	return []string{
		"scp caduceus-linux-amd64 root@" + host + ":/usr/local/bin/caduceus",
		"scp caduceus-relay.service root@" + host + ":" + remoteUnit,
		"ssh root@" + host + " \"chmod 755 /usr/local/bin/caduceus && systemctl daemon-reload && systemctl enable --now " + serviceName + "\"",
		"ssh root@" + host + " \"caduceus relay invite --public " + net.JoinHostPort(host, strconv.Itoa(port)) + " --state " + remoteState + "\"",
	}
}
