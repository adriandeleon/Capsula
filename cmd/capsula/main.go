// Command capsula is a terminal UI for managing ~/.ssh/config.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/adriandeleon/Capsula/internal/sshconf"
	"github.com/adriandeleon/Capsula/internal/ui"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	var (
		configPath  = flag.String("config", "", "path to the ssh config file (default ~/.ssh/config)")
		sshBin      = flag.String("ssh", "ssh", "ssh binary to use for resolving effective configuration")
		showVersion = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println("capsula", version)
		return
	}

	path := *configPath
	if path == "" {
		p, err := sshconf.DefaultPath()
		if err != nil {
			fatal("could not determine home directory: %v", err)
		}
		path = p
	}

	// A parse failure is shown inside the UI rather than killing the process:
	// the user is more likely to want to see which file failed than a bare
	// error on a closed terminal.
	set, loadErr := sshconf.Load(path)
	if set == nil {
		set = &sshconf.Set{}
	}

	p := tea.NewProgram(
		ui.New(set, path, *sshBin, loadErr),
		tea.WithAltScreen(),
		tea.WithoutSignalHandler(),
	)
	stop := handleSignals(p)
	_, err := p.Run()
	stop()
	if err != nil {
		fatal("%v", err)
	}
}

// handleSignals replaces Bubble Tea's own handler, which races with the ssh
// handoff: it ignores signals while ssh runs, but checks that flag when its
// goroutine gets to the signal, not when the signal arrives. Ctrl-C while ssh
// connects reaches ssh and capsula at once; ssh dies, Bubble Tea takes the
// terminal back and clears the flag, and a late goroutine then quits capsula
// as well.
//
// SIGINT is ignored outright. While capsula has the terminal it is in raw
// mode, where Ctrl-C is a keypress, not a signal; so a SIGINT from the
// terminal is one meant for ssh. SIGTERM still quits.
func handleSignals(p *tea.Program) (stop func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sig:
				if s == syscall.SIGTERM {
					p.Quit()
				}
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(sig)
		close(done)
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "capsula: "+format+"\n", args...)
	os.Exit(1)
}
