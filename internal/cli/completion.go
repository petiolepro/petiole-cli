package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// A shell is one petiole writes a completion script for.
type shell struct {
	// name is what petiole completion is given.
	name  string
	write func(w io.Writer, c completed)
}

// shells are those petiole completes for.
func shells() []shell {
	return []shell{
		{"bash", writeBash},
		{"zsh", writeZsh},
		{"fish", writeFish},
		{"powershell", writePowerShell},
	}
}

// orList is "a, b or c".
func orList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}

	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

func shellNames() []string {
	var names []string
	for _, s := range shells() {
		names = append(names, s.name)
	}

	return names
}

// runCompletion is petiole completion: the script of the shell named, or
// with workflows the names of the workflows last seen, with pads the ids
// of the pads, which the scripts ask for on Tab.
func runCompletion(env Env, workflows, pads bool, args []string) int {
	const name = "petiole completion"
	if workflows || pads {
		var words []string
		if workflows {
			words = append(words, lastSeen(env)...)
		}
		if pads {
			words = append(words, lastPads(env)...)
		}
		for _, word := range words {
			fmt.Fprintln(env.Stdout, word)
		}
		return ExitOK
	}
	if len(args) == 0 {
		fmt.Fprintf(env.Stderr, "%s: name a shell: %s.\n", name, orList(shellNames()))
		return ExitUsage
	}
	for _, s := range shells() {
		if s.name == args[0] {
			s.write(env.Stdout, completedFrom(Commands(), env.Version))
			return ExitOK
		}
	}
	fmt.Fprintf(env.Stderr, "%s: no script for %q; petiole writes one for %s.\n", name, args[0], orList(shellNames()))

	return ExitUsage
}

// completed is what a shell completes, read from the table of commands,
// so that a script names no command or flag the binary does not.
type completed struct {
	version string
	// commands are petiole's, petiole alone first, named "".
	commands []completedCommand
}

type completedCommand struct {
	name string
	// summary is on one line.
	summary string
	flags   []completedFlag
	// complete is what its arguments are completed with, and most how
	// many it takes.
	complete completion
	most     int
}

type completedFlag struct {
	// name is without its dashes.
	name  string
	about string
	// value names what the flag takes, as the usage does; "" when it
	// takes none.
	value string
	// workflow says its value is a workflow's id.
	workflow bool
}

// takes says the flag takes a value, in the next word or after an =.
func (f completedFlag) takes() bool { return f.value != "" }

// completedFrom reads commands for the shells. The aliases that are
// flags, such as --help, are petiole alone's flags there, as Run takes
// them.
func completedFrom(commands []Command, version string) completed {
	c := completed{version: version}
	var aliases []completedFlag
	for _, command := range commands {
		set, _ := command.flagSet(io.Discard)
		entry := completedCommand{
			name:     command.Name,
			summary:  strings.ReplaceAll(command.Summary, "\n", " "),
			complete: command.complete,
			most:     command.MaxArgs,
		}
		set.VisitAll(func(f *flag.Flag) {
			value, about := flag.UnquoteUsage(f)
			if flagType(f) == "boolean" {
				value = ""
			}
			entry.flags = append(entry.flags, completedFlag{name: f.Name, about: about, value: value, workflow: f.Name == flagWorkflow})
		})
		for _, alias := range command.Aliases {
			if name, isFlag := strings.CutPrefix(alias, "--"); isFlag {
				aliases = append(aliases, completedFlag{name: name, about: entry.summary})
			}
		}
		if command.Name == "" {
			c.commands = slices.Insert(c.commands, 0, entry)
		} else {
			c.commands = append(c.commands, entry)
		}
	}
	c.commands[0].flags = append(c.commands[0].flags, aliases...)

	return c
}

// alone is petiole alone, whose flags are given before any command.
func (c completed) alone() completedCommand { return c.commands[0] }

// named are the commands that have a name.
func (c completed) named() []completedCommand { return c.commands[1:] }

// names are the commands' names, in the usage's order.
func (c completed) names() []string {
	var names []string
	for _, command := range c.named() {
		names = append(names, command.name)
	}

	return names
}

// words are what an argument completed from a list is completed with:
// the commands' names, or the shells'.
func (c completed) words(kind completion) []string {
	switch kind {
	case completeCommands:
		return c.names()
	case completeShells:
		return shellNames()
	}

	return nil
}

// valueFlags are the names of the command's flags that take a value.
func (command completedCommand) valueFlags() []string {
	var names []string
	for _, f := range command.flags {
		if f.takes() {
			names = append(names, f.name)
		}
	}

	return names
}

// seenName is the file, in Env.Cache, of the workflows the API last said
// the key may use, and the pads its registry last listed.
const seenName = "workflows.json"

// seen is that file: the API's origin, the ids of the workflows it
// listed, and the ids of its pads. One origin is kept, the last asked.
type seen struct {
	API       string   `json:"api"`
	Workflows []string `json:"workflows"`
	Pads      []string `json:"pads,omitempty"`
}

// padID is what a pad's id may be to be completed: the API's ids are such
// as ring-4x4-olbm.
var padID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// keyWorkflows asks the API for the workflows the key may use, and keeps
// their ids for a shell to complete --workflow with.
func keyWorkflows(ctx context.Context, env Env, client *api.Client, base string) ([]api.Workflow, error) {
	workflows, err := client.Workflows(ctx)
	if err == nil {
		remember(env, base, workflows)
	}

	return workflows, err
}

// remember keeps the ids of the workflows the API at base listed, in
// place of those kept.
func remember(env Env, base string, workflows []api.Workflow) {
	ids := []string{}
	for _, workflow := range workflows {
		if folder.ValidWorkflow(workflow.ID) {
			ids = append(ids, workflow.ID)
		}
	}
	slices.Sort(ids)
	keep(env, base, func(s *seen) { s.Workflows = ids })
}

// rememberPads keeps the ids of the pads the API at base listed, in place
// of those kept.
func rememberPads(env Env, base string, pads []api.Pad) {
	ids := []string{}
	for _, pad := range pads {
		if padID.MatchString(pad.ID) {
			ids = append(ids, pad.ID)
		}
	}
	keep(env, base, func(s *seen) { s.Pads = ids })
}

// keep changes what is kept of the API at base, and writes it when that
// changed it; what was kept of another API is dropped. A file that cannot
// be written is no error of the command: the completion only lacks it.
func keep(env Env, base string, change func(*seen)) {
	if env.Cache == "" {
		return
	}
	kept, ok := readSeen(env.Cache)
	if !ok || kept.API != base {
		kept = seen{API: base, Workflows: []string{}}
	}
	now := kept
	now.Workflows, now.Pads = slices.Clone(kept.Workflows), slices.Clone(kept.Pads)
	change(&now)
	if ok && kept.API == now.API && slices.Equal(kept.Workflows, now.Workflows) && slices.Equal(kept.Pads, now.Pads) {
		return
	}
	data, err := json.MarshalIndent(now, "", "  ")
	if err != nil || os.MkdirAll(env.Cache, 0o700) != nil {
		return
	}
	temporary, err := os.CreateTemp(env.Cache, seenName+".*")
	if err != nil {
		return
	}
	_, err = temporary.Write(append(data, '\n'))
	if closed := temporary.Close(); err == nil {
		err = closed
	}
	if err != nil || os.Rename(temporary.Name(), filepath.Join(env.Cache, seenName)) != nil {
		os.Remove(temporary.Name())
	}
}

func readSeen(dir string) (seen, bool) {
	var kept seen
	data, err := os.ReadFile(filepath.Join(dir, seenName))
	if err != nil || json.Unmarshal(data, &kept) != nil {
		return seen{}, false
	}

	return kept, true
}

// lastPads are the ids of the pads the registry of the API petiole calls
// last listed; none when it was another API, or none was kept.
func lastPads(env Env) []string {
	base, _, err := origin(env)
	if err != nil || env.Cache == "" {
		return nil
	}
	kept, ok := readSeen(env.Cache)
	if !ok || kept.API != base {
		return nil
	}
	var ids []string
	for _, id := range kept.Pads {
		if padID.MatchString(id) {
			ids = append(ids, id)
		}
	}

	return ids
}

// lastSeen are the names of the workflows the API petiole calls last
// listed for the key, each once; none when it was another API, or none
// was kept.
func lastSeen(env Env) []string {
	base, _, err := origin(env)
	if err != nil || env.Cache == "" {
		return nil
	}
	kept, ok := readSeen(env.Cache)
	if !ok || kept.API != base {
		return nil
	}
	var names []string
	for _, id := range kept.Workflows {
		if name := folder.Name(id); folder.ValidWorkflow(id) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}
