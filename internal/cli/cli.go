// Package cli is the petiole command: its commands, their words and their
// exit codes. Everything it touches outside itself comes in through Env,
// so the commands are tested without a terminal, a network or a keychain.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/run"
	"github.com/petiolepro/petiole-cli/internal/tui"
)

const (
	// ExitOK: the command did what it was asked.
	ExitOK = 0
	// ExitFailed: it could not, and said why.
	ExitFailed = 1
	// ExitUsage: the command line itself is wrong.
	ExitUsage = 2

	// EnvAPI is the variable that points the command at another origin
	// than production, for a mock of the API in a test.
	EnvAPI = "PETIOLE_API_URL"
	// KeysPage is where a key is made and revoked.
	KeysPage = "https://platform.petiole.pro/keys"
)

const usage = `petiole measures plants in photos with the Petiole API.

In a terminal, petiole alone checks the folder it is run in and shows
what it would send; Enter sends it, and the run is followed live.

Usage:
  petiole login      keep an API key on this computer
  petiole measure    measure the photos of this folder, or of the one given
  petiole status     say whose key is kept, what it may use, and where
                     this folder's runs stand
  petiole open       open this folder's results
  petiole logout     remove the key from this computer
  petiole version    print the version
  petiole help       print this

A key is made at ` + KeysPage + `.
In a script, give it in the PETIOLE_API_KEY variable instead of logging in.
`

// Env is what a command reads and writes.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Getenv reads the environment.
	Getenv func(string) string
	// Store keeps the key for the origin the command calls.
	Store func(account string) *credentials.Store
	// Client calls the API at origin with key.
	Client func(origin, key string) *api.Client
	// ReadSecret asks for a line without showing it; nil when the input
	// is not a terminal.
	ReadSecret func(prompt string) (string, error)
	Version    string
	// Run makes a measuring run's options; run.Defaults, with requests
	// paced to the API's limit, when nil.
	Run func(workflow string) run.Options
	// Screen is the terminal of the live view; nil when the input or the
	// output is no terminal, and the commands then say what they do in
	// lines.
	Screen tui.Screen
	// Open opens a folder in the system's file manager; nil for none.
	Open func(dir string) error
}

// Run runs the command of args and returns its exit code.
func Run(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 {
		return alone(ctx, env)
	}
	switch args[0] {
	case "login":
		return login(ctx, args[1:], env)
	case "logout":
		return logout(args[1:], env)
	case "measure":
		return measure(ctx, args[1:], env)
	case "status":
		return status(ctx, args[1:], env)
	case "open":
		return open(args[1:], env)
	case "version", "--version", "-v":
		fmt.Fprintln(env.Stdout, "petiole "+env.Version)
		return ExitOK
	case "help", "--help", "-h":
		fmt.Fprint(env.Stdout, usage)
		return ExitOK
	}
	fmt.Fprintf(env.Stderr, "petiole: no command %q.\n\n%s", args[0], usage)

	return ExitUsage
}

// flags makes a command's flag set; its usage goes to stderr.
func flags(env Env, name, synopsis string) *flag.FlagSet {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(env.Stderr)
	set.Usage = func() {
		fmt.Fprintf(env.Stderr, "Usage: petiole %s\n", synopsis)
		set.PrintDefaults()
	}

	return set
}

// parse parses a command's flags and refuses anything left over.
func parse(env Env, set *flag.FlagSet, args []string) bool {
	if err := set.Parse(args); err != nil {
		return false
	}
	if set.NArg() > 0 {
		fmt.Fprintf(env.Stderr, "petiole %s: %q is not expected.\n", set.Name(), set.Arg(0))
		set.Usage()
		return false
	}

	return true
}

// origin is the API's origin the command calls, and the account its key is
// kept under: production, unless EnvAPI names another. A key goes over
// https only, but to this computer itself.
func origin(env Env) (string, string, error) {
	raw := strings.TrimRight(env.Getenv(EnvAPI), "/")
	if raw == "" {
		raw = api.DefaultBaseURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", "", fmt.Errorf("%s is %q, which is not an address like %s", EnvAPI, raw, api.DefaultBaseURL)
	}
	local := parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "::1"
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && local) {
		return "", "", fmt.Errorf("%s is %q: a key is sent over https only", EnvAPI, raw)
	}

	return raw, parsed.Host, nil
}

// Mask shows a key by its kind and its last four characters, as the Keys
// page does, and never more.
func Mask(key string) string {
	prefix := ""
	if parts := strings.SplitN(key, "_", 3); len(parts) == 3 {
		prefix = parts[0] + "_" + parts[1] + "_"
	}
	// What is no key of ours is shown not at all, and a short one not in part.
	if prefix == "" || len(key) < len(prefix)+8 {
		return prefix + "…"
	}

	return prefix + "…" + key[len(key)-4:]
}

// explain says what an error of a call means and what to do about it.
func explain(err error, origin string) string {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return fmt.Sprintf("Could not reach %s: %v", origin, err)
	}
	switch {
	case apiErr.Status == 401:
		reason := "The API did not accept the key"
		if apiErr.Title != "" {
			reason += ": " + strings.TrimSuffix(apiErr.Title, ".")
		}
		return reason + ". Make a new one at " + KeysPage + " and run `petiole login`."
	case apiErr.Status == 429:
		wait := "a minute"
		if apiErr.RetryAfter > 0 {
			wait = apiErr.RetryAfter.Round(time.Second).String()
		}
		return "The API is taking no more requests from this key for now. Try again in " + wait + "."
	case apiErr.Code == "":
		return fmt.Sprintf("%s answered %d %s, which is not the API's own answer. Check the network between this computer and it.", origin, apiErr.Status, apiErr.Title)
	}
	text := fmt.Sprintf("The API answered %d %s", apiErr.Status, apiErr.Code)
	if apiErr.Detail != "" {
		text += ": " + apiErr.Detail
	} else if apiErr.Title != "" {
		text += ": " + apiErr.Title
	}
	if apiErr.RequestID != "" {
		text += " If you contact us, quote " + apiErr.RequestID + "."
	}

	return text
}

func writeJSON(w io.Writer, value any) {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(value)
}

// alone is petiole with no command: in a terminal, with a key kept, the
// live view of the folder it is run in, which sends nothing until Enter;
// otherwise what petiole does.
func alone(ctx context.Context, env Env) int {
	if env.Screen == nil {
		fmt.Fprint(env.Stdout, usage)
		return ExitOK
	}
	if _, account, err := origin(env); err == nil {
		if _, _, err := env.Store(account).Get(); errors.Is(err, credentials.ErrNoKey) {
			fmt.Fprint(env.Stdout, usage)
			return ExitOK
		}
	}
	s, code := prepare(ctx, env, "petiole", ".", 0, 0, false)
	if s == nil {
		return code
	}
	if !s.hasFiles() {
		fmt.Fprintf(env.Stdout, "No photo here to measure. Run petiole in a folder of photos, or `petiole help`.\n")
		return ExitOK
	}

	return live(ctx, env, s, true)
}
