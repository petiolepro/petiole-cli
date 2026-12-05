// Package cli is the petiole command: its commands, their words and their
// exit codes. Everything it touches outside itself comes in through Env,
// so the commands are tested without a terminal, a network or a keychain.
package cli

import (
	"context"
	"encoding/json"
	"errors"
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
	// ExitAgain: it ran and is not finished, and running it again goes
	// on from here: stopped, the day's limit reached, photos still
	// running, results still to read. ExitFailed then means a person
	// should look.
	ExitAgain = 3

	// EnvAPI is the variable that points the command at another origin
	// than production, for a mock of the API in a test.
	EnvAPI = "PETIOLE_API_URL"
	// KeysPage is where a key is made and revoked.
	KeysPage = "https://platform.petiole.pro/keys"
)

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
	// Cache is the folder of what petiole keeps to complete a command
	// line on Tab: the ids of the workflows the key may use, as the API
	// last listed them. "" keeps nothing, as in a test.
	Cache string
	// Now is this computer's time; time.Now when nil.
	Now func() time.Time
	// Latest is the version of petiole's latest release; nil asks none,
	// as in a test.
	Latest func(ctx context.Context) (string, error)
}

// now is this computer's time, as Env says it.
func (env Env) now() time.Time {
	if env.Now != nil {
		return env.Now()
	}

	return time.Now()
}

// Run runs the command of args and returns its exit code.
func Run(ctx context.Context, args []string, env Env) int {
	name, given := "", len(args) > 0
	if given {
		name = args[0]
	}
	command, found := find(name)
	switch {
	case !given:
	case found && command.Name != "":
		args = args[1:]
	case !found && strings.HasPrefix(name, "-") && name != "-":
		// A flag first is petiole alone's: petiole --workflow id.
		command, found = find("")
	default:
		// petiole "" is no command, though petiole alone is named "".
		found = false
	}
	if !found {
		fmt.Fprintf(env.Stderr, "petiole: no command %q.\n\n%s", name, Usage())
		return ExitUsage
	}
	// -h after a command is its usage, asked for: on stdout, and no error.
	if asksHelp(args) {
		if command.Name == "" {
			return help(env, nil)
		}
		return help(env, []string{command.Name})
	}
	set, run := command.flagSet(env.Stderr)
	args, ok := parseArgs(env, set, args, command.MaxArgs)
	if !ok {
		return ExitUsage
	}

	return run(ctx, env, args)
}

// asksHelp says the arguments ask for the command's usage: -h or --help
// among them, before any --.
func asksHelp(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}

	return false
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

// signInWords say the two ways to give petiole a key: kept on this
// computer, or in the environment, as in a script.
var signInWords = "Run `petiole login` with a key from " + KeysPage + ", or give one in the " + credentials.EnvKey + " variable."

// signedIn is a client of the API with the key kept, or the one of the
// environment, and the API's origin. What stops it is said on stderr,
// under name, and the client is then nil, with the code to exit with.
func signedIn(env Env, name string) (*api.Client, string, int) {
	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return nil, "", ExitUsage
	}
	key, _, err := env.Store(account).Get()
	if errors.Is(err, credentials.ErrNoKey) {
		fmt.Fprintf(env.Stderr, "%s: not signed in. %s\n", name, signInWords)
		return nil, "", ExitFailed
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: the key kept on this computer could not be read: %v\n", name, err)
		return nil, "", ExitFailed
	}

	return env.Client(base, key), base, ExitOK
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

// stopWords says what stopped a run: an answer of the API, explained,
// after what the run was doing when it got it; or the error in its own
// words, such as a record that could not be written.
func stopWords(err error, origin string) string {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return err.Error()
	}
	words := explain(apiErr, origin)
	if doing := strings.TrimRight(strings.TrimSuffix(err.Error(), apiErr.Error()), ": "); doing != "" && doing != err.Error() {
		return capitalise(doing) + ". " + words
	}

	return words
}

func writeJSON(w io.Writer, value any) {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(value)
}

// alone is petiole with no command: in a terminal, with a key kept, the
// live view of the folder it is run in, which sends nothing until Enter;
// otherwise what petiole does.
func alone(ctx context.Context, env Env, workflow string) int {
	if env.Screen == nil {
		fmt.Fprint(env.Stdout, Usage())
		return ExitOK
	}
	if _, account, err := origin(env); err == nil {
		if _, _, err := env.Store(account).Get(); errors.Is(err, credentials.ErrNoKey) {
			fmt.Fprint(env.Stdout, Usage())
			return ExitOK
		}
	}
	s, code := prepare(ctx, env, prepareOptions{name: "petiole", path: ".", workflow: workflow})
	if s == nil {
		return code
	}
	if !s.hasFiles() {
		fmt.Fprintf(env.Stdout, "No photo here to measure. Run petiole in a folder of photos, or `petiole help`.\n")
		return ExitOK
	}

	return live(ctx, env, s, true)
}
