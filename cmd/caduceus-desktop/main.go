// Command caduceus-desktop is the PC side of Caduceus with a control window and a tray icon.
// It does the same job as "caduceus agent run", plus setup, pairing and preferences without a terminal.
//
// Build for Windows without a console window:
//
//	go build -ldflags "-H=windowsgui" -o bin/caduceus-desktop.exe ./cmd/caduceus-desktop
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"

	"caduceus/internal/agent"
	"caduceus/internal/desktop"
)

const version = "0.1.0-dev"

func main() {
	dir := flag.String("dir", agent.DefaultDir(), "settings folder")
	background := flag.Bool("background", false, "start without opening the window")
	flag.Parse()

	// A second start only brings the running one to the front.
	if desktop.AlreadyRunning(*dir) {
		return
	}
	app, err := desktop.New(*dir, version)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	quit := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(quit) }) }

	app.OnShow = func(url string) { desktop.OpenWindow(url, *dir) }
	app.OnQuit = stop
	url, err := app.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	defer app.Stop()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		<-sig
		stop()
	}()

	if !*background {
		desktop.OpenWindow(url, *dir)
	}
	desktop.RunTray("Caduceus", desktop.Icon, func() { desktop.OpenWindow(app.WindowURL(), *dir) }, stop, quit)
}
