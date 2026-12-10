// Command caduceus is the relay, the PC agent and a test client in one program.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/mdp/qrterminal/v3"

	"caduceus/internal/agent"
	"caduceus/internal/client"
	"caduceus/internal/relay"
	"caduceus/internal/wire"
)

const version = "0.1.15"

const usage = `caduceus ` + version + ` - private link between a phone and Hermes on a home PC

On the VPS:
  caduceus relay run     [--listen :47900] [--state DIR]
  caduceus relay invite  --public HOST:PORT [--state DIR]     print the code for "agent init"
  caduceus relay agents  [--state DIR]                        list enrolled PCs

On the PC:
  caduceus agent init    [--dir DIR] [--name NAME] [--service NAME=TARGET]... INVITE
  caduceus agent run     [--dir DIR]
  caduceus agent pair    [--dir DIR] [--minutes 10]           show a QR code for a new phone
  caduceus agent phones  [--dir DIR]                          list paired phones
  caduceus agent revoke  [--dir DIR] PHONE_ID

Test client (plays the phone on a computer):
  caduceus client pair     [--dir DIR] [--name NAME] CODE
  caduceus client forward  [--dir DIR] [--listen 127.0.0.1:9120] [--service hermes]
  caduceus client chat     [--dir DIR] [--image FILE] [--session ID] [--approve] [--speak FILE] TEXT
  caduceus client say      [--dir DIR] [--out FILE.wav] TEXT       speak through the live speech channel
  caduceus client listen   [--dir DIR] FILE.pcm                    feed a recording to the hands-free listener
`

func main() {
	if len(os.Args) < 3 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] + " " + os.Args[2] {
	case "relay run":
		err = relayRun(os.Args[3:])
	case "relay invite":
		err = relayInvite(os.Args[3:])
	case "relay agents":
		err = relayAgents(os.Args[3:])
	case "agent init":
		err = agentInit(os.Args[3:])
	case "agent run":
		err = agentRun(os.Args[3:])
	case "agent pair":
		err = agentPair(os.Args[3:])
	case "agent phones":
		err = agentPhones(os.Args[3:])
	case "agent revoke":
		err = agentRevoke(os.Args[3:])
	case "client pair":
		err = clientPair(os.Args[3:])
	case "client forward":
		err = clientForward(os.Args[3:])
	case "client chat":
		err = clientChat(os.Args[3:])
	case "client say":
		err = clientSay(os.Args[3:])
	case "client listen":
		err = clientListen(os.Args[3:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func logger() *slog.Logger { return slog.New(slog.NewTextHandler(os.Stderr, nil)) }

func interrupt() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

// ---- relay ----

func relayRun(args []string) error {
	fs := flag.NewFlagSet("relay run", flag.ExitOnError)
	listen := fs.String("listen", ":47900", "address to listen on")
	state := fs.String("state", ".", "folder for the relay key and the list of enrolled PCs")
	fs.Parse(args)

	log := logger()
	r, err := relay.Open(*state, log)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	log.Info("relay listening", "addr", ln.Addr().String(), "key", r.PublicKey())
	ctx, stop := interrupt()
	defer stop()
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	err = r.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func relayInvite(args []string) error {
	fs := flag.NewFlagSet("relay invite", flag.ExitOnError)
	public := fs.String("public", "", "public address of this relay as PCs and phones will dial it, HOST:PORT")
	state := fs.String("state", ".", "relay state folder")
	fs.Parse(args)
	if _, _, err := net.SplitHostPort(*public); err != nil {
		return fmt.Errorf("--public must be HOST:PORT, for example 203.0.113.7:47900")
	}
	r, err := relay.Open(*state, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return err
	}
	fmt.Println("Paste this on the PC, after \"caduceus agent init\". Treat it like a password:")
	fmt.Println()
	fmt.Println(r.Invite(*public).String())
	return nil
}

func relayAgents(args []string) error {
	fs := flag.NewFlagSet("relay agents", flag.ExitOnError)
	state := fs.String("state", ".", "relay state folder")
	fs.Parse(args)
	r, err := relay.Open(*state, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return err
	}
	recs := r.Agents()
	if len(recs) == 0 {
		fmt.Println("no PCs enrolled yet")
	}
	for _, id := range r.AgentIDs() {
		fmt.Printf("%s  %s  enrolled %s\n", id, recs[id].Name, recs[id].Added.Format("2006-01-02"))
	}
	return nil
}

// ---- agent ----

type serviceFlags map[string]string

func (s serviceFlags) String() string { return fmt.Sprint(map[string]string(s)) }
func (s serviceFlags) Set(v string) error {
	name, target, ok := strings.Cut(v, "=")
	if !ok || name == "" {
		return fmt.Errorf("use NAME=HOST:PORT")
	}
	if target != agent.HermesTarget {
		if _, _, err := net.SplitHostPort(target); err != nil {
			return fmt.Errorf("use NAME=HOST:PORT or NAME=@hermes")
		}
	}
	s[name] = target
	return nil
}

func agentInit(args []string) error {
	fs := flag.NewFlagSet("agent init", flag.ExitOnError)
	dir := fs.String("dir", agent.DefaultDir(), "settings folder")
	host, _ := os.Hostname()
	name := fs.String("name", host, "name of this PC as phones will see it")
	services := serviceFlags{}
	fs.Var(services, "service", "service a phone may reach, NAME=HOST:PORT or NAME=@hermes (repeatable, default hermes=@hermes)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("give the invite code from \"caduceus relay invite\"")
	}
	invite, err := wire.ParseRelayInvite(fs.Arg(0))
	if err != nil {
		return err
	}
	if len(services) == 0 {
		services["hermes"] = agent.HermesTarget
	}
	for _, target := range services {
		if target == agent.HermesTarget && agent.FindHermes() == "" {
			fmt.Println("Note: the hermes command was not found. Set \"hermes_command\" in the settings file.")
		}
	}
	store := agent.NewStore(*dir)
	if _, err := agent.Init(store, invite, *name, services); err != nil {
		return err
	}
	fmt.Println("Set up. Settings:", store.Path())
	fmt.Println("Next: caduceus agent run")
	return nil
}

func agentRun(args []string) error {
	fs := flag.NewFlagSet("agent run", flag.ExitOnError)
	dir := fs.String("dir", agent.DefaultDir(), "settings folder")
	fs.Parse(args)
	agent.Version = version
	a, err := agent.New(agent.NewStore(*dir), logger())
	if err != nil {
		return err
	}
	ctx, stop := interrupt()
	defer stop()
	return a.Run(ctx)
}

func agentPair(args []string) error {
	fs := flag.NewFlagSet("agent pair", flag.ExitOnError)
	dir := fs.String("dir", agent.DefaultDir(), "settings folder")
	minutes := fs.Int("minutes", 10, "how long the code stays valid")
	fs.Parse(args)
	link, expires, err := agent.StartPairing(agent.NewStore(*dir), time.Duration(*minutes)*time.Minute)
	if err != nil {
		return err
	}
	code := link.String()
	qrterminal.GenerateHalfBlock(code, qrterminal.L, os.Stdout)
	fmt.Println()
	fmt.Println(code)
	fmt.Println()
	fmt.Printf("Scan the code with the phone app. It works once and expires at %s.\n", expires.Local().Format("15:04"))
	fmt.Println("The agent must be running (caduceus agent run) while you pair.")
	return nil
}

func agentPhones(args []string) error {
	fs := flag.NewFlagSet("agent phones", flag.ExitOnError)
	dir := fs.String("dir", agent.DefaultDir(), "settings folder")
	fs.Parse(args)
	c, err := agent.NewStore(*dir).Load()
	if err != nil {
		return err
	}
	if len(c.Phones) == 0 {
		fmt.Println("no phones paired yet")
	}
	for _, p := range c.Phones {
		fmt.Printf("%s  %s  paired %s\n", p.ID, p.Name, p.Added.Local().Format("2006-01-02 15:04"))
	}
	return nil
}

func agentRevoke(args []string) error {
	fs := flag.NewFlagSet("agent revoke", flag.ExitOnError)
	dir := fs.String("dir", agent.DefaultDir(), "settings folder")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("give the phone ID from \"caduceus agent phones\"")
	}
	if err := agent.Revoke(agent.NewStore(*dir), fs.Arg(0)); err != nil {
		return err
	}
	fmt.Println("removed")
	return nil
}

// ---- test client ----

func clientDir() string { return agent.DefaultDir() + "-client" }

func clientPair(args []string) error {
	fs := flag.NewFlagSet("client pair", flag.ExitOnError)
	dir := fs.String("dir", clientDir(), "settings folder")
	host, _ := os.Hostname()
	name := fs.String("name", host+" test client", "name of this device as the PC will list it")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("give the pairing code from \"caduceus agent pair\"")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	c, s, err := client.Pair(ctx, *dir, fs.Arg(0), *name)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Printf("Paired with %q. Services: %s\n", c.AgentName, strings.Join(s.Services, ", "))
	return nil
}

func clientForward(args []string) error {
	fs := flag.NewFlagSet("client forward", flag.ExitOnError)
	dir := fs.String("dir", clientDir(), "settings folder")
	listen := fs.String("listen", "127.0.0.1:9120", "local address to listen on")
	service := fs.String("service", "hermes", "service on the PC")
	fs.Parse(args)
	c, err := client.Load(*dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	log := logger()
	log.Info("forwarding", "local", ln.Addr().String(), "service", *service, "pc", c.AgentName)
	ctx, stop := interrupt()
	defer stop()
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	f := &client.Forwarder{Config: c, Service: *service, Log: log}
	err = f.Serve(ctx, ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
