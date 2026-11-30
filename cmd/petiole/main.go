// petiole is the command line of the Petiole API.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"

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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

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
		Open: cli.OpenFolder,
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
