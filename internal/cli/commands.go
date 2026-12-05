package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// A Command is one of petiole's. Commands is the one place a command and
// its flags are declared: Run dispatches from it, the usage is written
// from it, and so is the reference the platform's docs render
// (WriteReference), so none of the three can name what the others do not.
type Command struct {
	// Name is what is typed after petiole; "" for petiole alone.
	Name string
	// Aliases are other words for it, such as --help.
	Aliases []string
	// Args names what it takes after its flags, such as "[folder]".
	Args string
	// MaxArgs is how many of them it takes.
	MaxArgs int
	// Summary is its line in the usage; a newline wraps it there.
	Summary string
	// Exits are what its exit codes mean, where they say more than
	// ExitCodes.
	Exits []ExitCode
	// complete is what a shell completes its arguments with, on Tab.
	complete completion
	// define declares its flags on set, and gives what runs it once they
	// are parsed. A command has no other way to a flag.
	define func(set *flag.FlagSet) runner
}

// A completion is what a shell completes a command's arguments with.
type completion int

const (
	completeNothing completion = iota
	// completePaths are the files and folders.
	completePaths
	completeFolders
	// completeWorkflows are the names of the workflows the key may use,
	// as petiole last saw them.
	completeWorkflows
	// completePads are the ids of the pads, as petiole last saw them.
	completePads
	completeCommands
	completeShells
)

// flagWorkflow is the flag that names a workflow, by its name or its id,
// whose value a shell completes with the names of those the key may use.
const flagWorkflow = "workflow"

// runner runs a command with its arguments, its flags parsed.
type runner func(ctx context.Context, env Env, args []string) int

// An ExitCode is a code a command exits with, and what it means.
type ExitCode struct {
	Code  int    `json:"code"`
	About string `json:"about"`
}

// ExitCodes are every command's.
var ExitCodes = []ExitCode{
	{ExitOK, "done"},
	{ExitFailed, "it could not, or a person should look at what it said"},
	{ExitUsage, "the command line itself is wrong"},
	{ExitAgain, "it is not finished: run it again, and it goes on from here"},
}

// worse is the exit code that says more is wrong: a person to look over
// a run to go on, a run to go on over done.
func worse(a, b int) int {
	rank := func(code int) int {
		switch code {
		case ExitOK:
			return 0
		case ExitAgain:
			return 1
		}
		return 2
	}
	if rank(b) > rank(a) {
		return b
	}

	return a
}

// The variables of the environment that petiole reads, beside EnvAPI,
// which is a test's.
const (
	// EnvNoColor, set to anything, leaves the colours out of the live view.
	EnvNoColor = "NO_COLOR"
	// EnvTerm set to TermDumb gives plain lines in place of the live view.
	EnvTerm  = "TERM"
	TermDumb = "dumb"
)

// A Variable is one of the environment that a user may set.
type Variable struct {
	Name string `json:"name"`
	// Value is the one value that counts, if only one does.
	Value string `json:"value,omitempty"`
	About string `json:"about"`
}

// Environment are the variables a user may set.
var Environment = []Variable{
	{Name: credentials.EnvKey, About: "an API key, used in place of the one kept and kept nowhere, as in a script or a CI job; petiole login is then not needed"},
	{Name: EnvNoColor, About: "set to anything, leaves the colours out of the live view"},
	{Name: EnvTerm, Value: TermDumb, About: "gives plain lines in place of the live view"},
}

// Commands are petiole's, in the usage's order.
func Commands() []Command {
	return []Command{
		{
			Summary: "in a terminal, check the folder it is run in and show what would be sent; Enter sends it, and the run is followed live. Outside a terminal, or with no key kept, print the usage",
			define: func(set *flag.FlagSet) runner {
				workflow := workflowFlag(set)
				return func(ctx context.Context, env Env, _ []string) int { return alone(ctx, env, *workflow) }
			},
		},
		{
			Name:    "login",
			Summary: "keep an API key on this computer",
			define: func(set *flag.FlagSet) runner {
				withKey := set.Bool("with-key", false, "read the key from standard input instead of asking for it")
				return func(ctx context.Context, env Env, _ []string) int { return login(ctx, env, *withKey) }
			},
		},
		{
			Name:    "measure",
			Args:    "[folder or photo]",
			MaxArgs: 1,
			Summary: "measure the photos of this folder, or of the one given",
			Exits: []ExitCode{
				{ExitOK, "every photo sent has ended, measured or not; with --detach, every photo to send is sent, and its batch started"},
				{ExitFailed, "a person should look: a photo that could not be read, or a batch the API refused; a batch that stopped as its first photos could not be measured, whose rest --again sends once they are checked; or it could not run, and said why"},
				{ExitAgain, "not finished, and running it again goes on from here: stopped, the day's limit reached or --limit, photos still running or waiting in a batch not started, photos that failed or a result not read, which the next run sends or reads"},
			},
			complete: completePaths,
			define: func(set *flag.FlagSet) runner {
				var o measureOptions
				set.BoolVar(&o.dryRun, "dry-run", false, "check the folder and say what would be sent, and send nothing")
				set.BoolVar(&o.plain, "plain", false, "a line a photo, even in a terminal")
				set.BoolVar(&o.again, "again", false, "send again the photos a batch's stop kept from running")
				set.BoolVar(&o.asJSON, "json", false, "write the run as JSON lines on stdout, an event a line and a last one with its outcome, and its words on stderr, for a script")
				set.BoolVar(&o.detach, "detach", false, "send the photos, start their batches and leave, without following them: the next run follows them and reads their results")
				set.IntVar(&o.limit, "limit", 0, "send at most `n` photos in this run")
				set.IntVar(&o.dailyLimit, "daily-limit", 0, fmt.Sprintf("the organisation's batches may start `n` photos a day: %d unless it was raised, which a key cannot read", DefaultBatchDailyLimit))
				set.BoolVar(&o.checked, "checked", false, "send only the photos whose latest check, by petiole check, said ready for the workflow: the others are not sent, and the table says why")
				workflow := workflowFlag(set)
				return func(ctx context.Context, env Env, args []string) int {
					o.workflow = *workflow
					return measure(ctx, env, o, args)
				}
			},
		},
		{
			Name:    "check",
			Args:    "[folder or photo]",
			MaxArgs: 1,
			Summary: "check that the photos of this folder, or the one given, are\nready for a workflow, before they are measured",
			Exits: []ExitCode{
				{ExitOK, "every photo checked is ready for the workflow"},
				{ExitFailed, "a person should look: a photo to retake, or none checked; or it could not run, and said why"},
				{ExitAgain, "not finished, and running it again goes on from here: stopped, the day's limit reached, photos still running or a result not read"},
			},
			complete: completePaths,
			define: func(set *flag.FlagSet) runner {
				var o checkOptions
				set.StringVar(&o.workflow, flagWorkflow, Workflow, "check that the photos are ready for workflow `name`, one this key may use, or its id: petiole workflows lists them")
				set.StringVar(&o.pad, "pad", "", "ask for the pad `id`, one of petiole pads: a photo of another is to retake")
				set.IntVar(&o.sample, "sample", 0, "check `n` photos, spread evenly through the folder, and not all")
				set.BoolVar(&o.plain, "plain", false, "a line a photo, even in a terminal")
				set.BoolVar(&o.asJSON, "json", false, "write the check as JSON lines on stdout, as petiole measure --json does, a photo's with whether it is ready, and its words on stderr, for a script")
				return func(ctx context.Context, env Env, args []string) int { return runCheck(ctx, env, o, args) }
			},
		},
		{
			Name:    "correct",
			Args:    "[folder or photo]",
			MaxArgs: 1,
			Summary: "write the photos of this folder, or the one given, with their\ncolours corrected by the pad's, for looking at and other tools",
			Exits: []ExitCode{
				{ExitOK, "every photo measured is written, its colours corrected"},
				{ExitFailed, "a person should look: a photo to retake, one whose pad's white could not be used, or one in a colour space other than sRGB, which is not written; or it could not run, and said why"},
				{ExitAgain, "not finished, and running it again goes on from here: stopped, the day's limit reached, photos still running or a result not read"},
			},
			complete: completePaths,
			define: func(set *flag.FlagSet) runner {
				var o correctOptions
				set.BoolVar(&o.flatten, "flatten", false, "also write the pad's plane seen from straight above, 10 pixels to the millimetre, 80 mm each way from its centre, to Petiole/flattened")
				set.BoolVar(&o.png, "png", false, "write PNG, and not JPEG at quality 95")
				set.BoolVar(&o.plain, "plain", false, "a line a photo, even in a terminal")
				return func(ctx context.Context, env Env, args []string) int { return runCorrect(ctx, env, o, args) }
			},
		},
		{
			Name:    "cancel",
			Args:    "[folder or batch]",
			MaxArgs: 1,
			Summary: "stop this folder's batches on the platform; the photos not\nyet run are not run, at no cost",
			Exits: []ExitCode{
				{ExitOK, "every batch asked for is cancelled, or had ended, and the table is written"},
				{ExitFailed, "it could not cancel a batch, and said why"},
				{ExitAgain, "it stopped before the batches were cancelled: the platform goes on cancelling them, and running it again follows them"},
			},
			complete: completeFolders,
			define: func(set *flag.FlagSet) runner {
				workflow := set.String(flagWorkflow, "", "cancel the batches of workflow `name` alone, and not every workflow's")
				return func(ctx context.Context, env Env, args []string) int { return cancelBatches(ctx, env, *workflow, args) }
			},
		},
		{
			Name:     "status",
			Args:     "[folder]",
			MaxArgs:  1,
			Summary:  "say which key is kept, what it may use, and where\nthis folder's runs stand",
			complete: completeFolders,
			define: func(set *flag.FlagSet) runner {
				asJSON := set.Bool("json", false, "print JSON, for a script")
				workflow := set.String(flagWorkflow, "", "say where this folder's runs of workflow `name` stand, and not every workflow's")
				return func(ctx context.Context, env Env, args []string) int {
					return status(ctx, env, *asJSON, *workflow, args)
				}
			},
		},
		{
			Name:    "usage",
			Summary: "say this key's analyses that ended, by day, workflow and\noutcome, and what is left of today's",
			Exits: []ExitCode{
				{ExitOK, "the analyses are said, or that none ended"},
				{ExitFailed, "it could not ask the API, and said why"},
			},
			define: func(set *flag.FlagSet) runner {
				var o usageOptions
				set.StringVar(&o.from, "from", "", "from `date`, UTC, as 2026-12-01: today unless given, or --to's day when it is")
				set.StringVar(&o.to, "to", "", "to `date`, UTC, as 2026-12-31: today unless given; at most 92 days after --from")
				set.BoolVar(&o.asJSON, "json", false, "print JSON, for a script")
				return func(ctx context.Context, env Env, _ []string) int { return runUsage(ctx, env, o) }
			},
		},
		{
			Name:    "workflows",
			Args:    "[workflow]",
			MaxArgs: 1,
			Summary: "list the workflows this key may use, and what each takes",
			Exits: []ExitCode{
				{ExitOK, "the key's workflows, or the one given, are listed; a key with none says so"},
				{ExitFailed, "the workflow given is not one this key may use; or it could not ask the API, and said why"},
			},
			complete: completeWorkflows,
			define: func(set *flag.FlagSet) runner {
				asJSON := set.Bool("json", false, "print JSON, for a script")
				return func(ctx context.Context, env Env, args []string) int { return listWorkflows(ctx, env, *asJSON, args) }
			},
		},
		{
			Name:    "pads",
			Args:    "[pad]",
			MaxArgs: 1,
			Summary: "list the calibration pads, the workflows of this key that\ntake each, and where to print it",
			Exits: []ExitCode{
				{ExitOK, "the pads, or the one given, are listed"},
				{ExitFailed, "the pad given is none of the registry's; or it could not ask the API, and said why"},
			},
			complete: completePads,
			define: func(set *flag.FlagSet) runner {
				asJSON := set.Bool("json", false, "print JSON, for a script")
				return func(ctx context.Context, env Env, args []string) int { return listPads(ctx, env, *asJSON, args) }
			},
		},
		{
			Name:     "open",
			Args:     "[folder]",
			MaxArgs:  1,
			Summary:  "open this folder's results",
			complete: completeFolders,
			define: func(set *flag.FlagSet) runner {
				workflow := set.String(flagWorkflow, "", "open the results of workflow `name` alone, in "+folder.Out+"/<id>, or "+folder.Out+" for "+Workflow)
				return func(_ context.Context, env Env, args []string) int { return open(env, *workflow, args) }
			},
		},
		{
			Name:    "logout",
			Summary: "remove the key from this computer",
			define: func(*flag.FlagSet) runner {
				return func(_ context.Context, env Env, _ []string) int { return logout(env) }
			},
		},
		{
			Name:    "doctor",
			Summary: "say what is asked when something is wrong, to paste into\nan issue: versions, system, terminal, key, API and clock",
			Exits: []ExitCode{
				{ExitOK, "nothing was found wrong"},
				{ExitFailed, "something was found wrong, and is said: no key, a key refused, an API that does not answer, or this computer's clock off"},
			},
			define: func(*flag.FlagSet) runner {
				return func(ctx context.Context, env Env, _ []string) int { return doctor(ctx, env) }
			},
		},
		{
			Name:    "completion",
			Args:    strings.Join(shellNames(), "|"),
			MaxArgs: 1,
			Summary: "print the script with which a shell completes petiole's\ncommands, flags and folders on Tab",
			Exits: []ExitCode{
				{ExitOK, "the script is printed; with --workflows or --pads, the names or the ids, or nothing when none was seen"},
			},
			complete: completeShells,
			define: func(set *flag.FlagSet) runner {
				workflows := set.Bool("workflows", false, "print the names of the workflows this computer last saw the key may use, a line each, which the scripts complete --workflow with; no shell is then named")
				pads := set.Bool("pads", false, "print the ids of the pads this computer last saw, a line each, which the scripts complete petiole pads with; no shell is then named")
				return func(_ context.Context, env Env, args []string) int {
					return runCompletion(env, *workflows, *pads, args)
				}
			},
		},
		{
			Name:    "version",
			Aliases: []string{"--version", "-v"},
			Summary: "print the version",
			define: func(*flag.FlagSet) runner {
				return func(_ context.Context, env Env, _ []string) int {
					fmt.Fprintln(env.Stdout, "petiole "+env.Version)
					return ExitOK
				}
			},
		},
		{
			Name:     "help",
			Aliases:  []string{"--help", "-h"},
			Args:     "[command]",
			MaxArgs:  1,
			Summary:  "print this, or a command's usage",
			complete: completeCommands,
			define: func(*flag.FlagSet) runner {
				return func(_ context.Context, env Env, args []string) int { return help(env, args) }
			},
		},
	}
}

// workflowFlag declares --workflow, the workflow the photos are run
// through: the leaf area unless it is given.
func workflowFlag(set *flag.FlagSet) *string {
	return set.String(flagWorkflow, Workflow, "run the photos through workflow `name`, one this key may use, or its id: petiole workflows lists them")
}

// find is the command of a name or an alias; "" is petiole alone.
func find(name string) (Command, bool) {
	for _, command := range Commands() {
		if command.Name == name {
			return command, true
		}
		for _, alias := range command.Aliases {
			if alias == name {
				return command, true
			}
		}
	}

	return Command{}, false
}

// flagSet is the command's flags, unparsed, and what runs it once they
// are; their errors and the usage go to output.
func (c Command) flagSet(output io.Writer) (*flag.FlagSet, runner) {
	set := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	set.SetOutput(output)
	set.Usage = func() {
		fmt.Fprintf(set.Output(), "Usage: %s\n", c.synopsis(set))
		set.PrintDefaults()
	}

	return set, c.define(set)
}

// synopsis is the command's usage line, its flags in their names' order.
func (c Command) synopsis(set *flag.FlagSet) string {
	words := []string{"petiole"}
	if c.Name != "" {
		words = append(words, c.Name)
	}
	set.VisitAll(func(f *flag.Flag) {
		if value, _ := flag.UnquoteUsage(f); value != "" {
			words = append(words, "[--"+f.Name+" "+value+"]")
		} else {
			words = append(words, "[--"+f.Name+"]")
		}
	})
	if c.Args != "" {
		words = append(words, c.Args)
	}

	return strings.Join(words, " ")
}

const usageHead = `petiole measures plants in photos with the Petiole API.

In a terminal, petiole alone checks the folder it is run in and shows
what it would send; Enter sends it, and the run is followed live.

Usage:
`

const usageFoot = `
A key is made at ` + KeysPage + `.
In a script, give it in the ` + credentials.EnvKey + ` variable instead of logging in.
`

// usageWidth is the room for a command's name in the usage.
const usageWidth = len("completion")

// usageIndent is where a command's summary starts in the usage.
const usageIndent = len("  petiole ") + usageWidth + 2

// Usage is what petiole is, and its commands.
func Usage() string {
	var text strings.Builder
	text.WriteString(usageHead)
	for _, command := range Commands() {
		if command.Name == "" {
			continue
		}
		summary := strings.ReplaceAll(command.Summary, "\n", "\n"+strings.Repeat(" ", usageIndent))
		fmt.Fprintf(&text, "  petiole %-*s  %s\n", usageWidth, command.Name, summary)
	}
	text.WriteString(usageFoot)

	return text.String()
}

// help prints the usage, or a command's: its line, what it does, and its
// flags.
func help(env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stdout, Usage())
		return ExitOK
	}
	command, found := find(args[0])
	if !found || command.Name == "" {
		fmt.Fprintf(env.Stderr, "petiole help: no command %q.\n\n%s", args[0], Usage())
		return ExitUsage
	}
	set, _ := command.flagSet(env.Stdout)
	fmt.Fprintf(env.Stdout, "Usage: %s\n\n%s.\n", command.synopsis(set), sentence(command.Summary))
	if hasFlags(set) {
		fmt.Fprintln(env.Stdout)
		set.PrintDefaults()
	}

	return ExitOK
}

func hasFlags(set *flag.FlagSet) bool {
	found := false
	set.VisitAll(func(*flag.Flag) { found = true })

	return found
}

// sentence is a summary on one line, with a capital.
func sentence(summary string) string {
	text := strings.ReplaceAll(summary, "\n", " ")
	first, size := utf8.DecodeRuneInString(text)

	return string(unicode.ToUpper(first)) + text[size:]
}

// parseArgs parses a command's flags, which may come before or after its
// arguments, and refuses more arguments than it takes. After --, every
// word is an argument, whatever it begins with: a folder named -old.
func parseArgs(env Env, set *flag.FlagSet, args []string, most int) ([]string, bool) {
	var positional []string
	for {
		if err := set.Parse(args); err != nil {
			return nil, false
		}
		rest := set.Args()
		if len(rest) == 0 {
			break
		}
		if parsed := len(args) - len(rest); parsed > 0 && args[parsed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	if len(positional) > most {
		fmt.Fprintf(env.Stderr, "%s: %q is not expected.\n", strings.TrimSpace("petiole "+set.Name()), positional[most])
		set.Usage()
		return nil, false
	}

	return positional, true
}
