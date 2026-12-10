// Command caduceus-desktop is the PC side of Caduceus Link with a control window and a tray icon.
// It does the same job as "caduceus agent run", plus setup, pairing and preferences without a terminal.
//
// Build for Windows without a console window:
//
//	go build -ldflags "-H=windowsgui" -o bin/caduceus-desktop.exe ./cmd/caduceus-desktop
package main

import (
	"flag"
	"io"
	"os"
	"os/signal"
	"sync"

	"caduceus/internal/agent"
	"caduceus/internal/desktop"
)

const (
	version = "0.1.14"
	title   = "Caduceus Link Desktop"
)

func main() {
	// The program has no console, so whatever goes wrong at the start is said in a small window.
	flags := flag.NewFlagSet("caduceus-desktop", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", agent.DefaultDir(), "settings folder")
	background := flags.Bool("background", false, "start without opening the window")
	showVersion := flags.Bool("version", false, "show the version and stop")
	window := flags.Bool("window", false, "be the window of the program that already runs (used by the program itself)")
	if err := flags.Parse(os.Args[1:]); err != nil {
		desktop.Alert(title, title+" "+version+"\n\n"+err.Error()+"\n\nOptions:\n  --dir FOLDER    settings folder (default "+agent.DefaultDir()+")\n  --background    start without opening the window\n  --version       show the version")
		os.Exit(2)
	}
	if *showVersion {
		desktop.Alert(title, title+" "+version)
		return
	}

	if *window {
		os.Exit(desktop.RunOwnWindow(*dir))
	}

	// A second start only brings the running one to the front.
	desktop.AllowForeground()
	if running, runningVersion := desktop.Running(*dir); running {
		if runningVersion != "" && runningVersion != version {
			desktop.Alert(title, "Version "+runningVersion+" of "+title+" is still running, and this is version "+version+".\n\n"+
				"To change over: click its icon next to the clock with the right mouse button, choose Quit, then start this program again.")
		}
		return
	}
	app, err := desktop.New(*dir, version)
	if err != nil {
		fatal(*dir, err)
	}
	quit := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(quit) }) }

	open := func(url string) {
		if err := desktop.OpenWindow(url, *dir); err != nil {
			desktop.Alert(title, title+" is running, but its window could not be opened.\n\n"+err.Error()+
				"\n\nIt needs Microsoft Edge WebView2, which Windows 11 has, or a web browser such as Microsoft Edge or Google Chrome.")
		}
	}
	app.OnShow = open
	app.OnQuit = stop
	url, err := app.Start()
	if err != nil {
		fatal(*dir, err)
	}
	defer app.Stop()
	defer desktop.CloseOwnWindow(*dir)
	// Keep "start with Windows" pointing at this program if it was moved or renamed.
	desktop.RefreshAutostart(*dir)
	desktop.RegisterApp(*dir, *dir == agent.DefaultDir())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		<-sig
		stop()
	}()

	if !*background {
		open(url)
	}
	if err := desktop.RunTray(title, desktop.Icon, func() { desktop.AllowForeground(); open(app.WindowURL()) }, stop, quit); err != nil {
		desktop.Alert(title, "The icon next to the clock could not be shown: "+err.Error()+
			"\n\n"+title+" keeps running. To open its window, start the program again. To stop it, use Quit in that window.")
		<-quit
	}
}

func fatal(dir string, err error) {
	desktop.Alert(title, title+" could not start.\n\n"+err.Error()+"\n\nSettings folder: "+dir)
	os.Exit(1)
}
