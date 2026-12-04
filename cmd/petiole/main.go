// petiole is the command line of the Petiole API.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"

	"golang.org/x/term"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/cli"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/tui"
)

// version is set by a release's build; a build from source reads its
// module's.
var version = ""

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}

	return "dev"
}

// stopSignals are the signals that stop a run as Ctrl-C does: it keeps
// what it has, writes the table, and leaves the photos sent to the
// platform. A terminal that is closed is one, unless petiole was started
// to outlive it, as under nohup.
func stopSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}

	return signals
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals()...)
	defer stop()
	// The first signal stops the run in its own time; from then on the
	// system's own handling is back, so a second ends petiole at once.
	go func() {
		<-ctx.Done()
		stop()
	}()

	release := buildVersion()
	env := cli.Env{
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Getenv:  os.Getenv,
		Version: release,
		Store: func(account string) *credentials.Store {
			return &credentials.Store{Account: account}
		},
		Client: func(origin, key string) *api.Client {
			return &api.Client{
				BaseURL:   origin,
				Key:       key,
				UserAgent: fmt.Sprintf("petiole-cli/%s (%s; %s)", release, runtime.GOOS, runtime.GOARCH),
			}
		},
		Open:   cli.OpenFolder,
		Latest: cli.LatestRelease,
	}
	if cache, err := os.UserCacheDir(); err == nil {
		env.Cache = filepath.Join(cache, "petiole")
	}
	// The live view takes a terminal that both reads keys and shows it.
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) && os.Getenv(cli.EnvTerm) != cli.TermDumb {
		env.Screen = tui.NewTerminal(os.Stdin, os.Stdout)
	}
	if input := int(os.Stdin.Fd()); term.IsTerminal(input) {
		env.ReadSecret = func(prompt string) (string, error) {
			fmt.Fprint(os.Stderr, prompt)
			secret, err := term.ReadPassword(input)
			fmt.Fprintln(os.Stderr)
			return string(secret), err
		}
	}

	code := cli.Run(ctx, os.Args[1:], env)
	stop()
	os.Exit(code)
}
