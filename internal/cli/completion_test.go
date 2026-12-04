package cli

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// inScript is how each shell's script names a command, and a flag.
var inScript = map[string]struct{ command, flag func(name string) string }{
	"bash": {
		command: func(name string) string { return "    " + name + ")\n" },
		flag:    func(name string) string { return "--" + name },
	},
	"zsh": {
		command: func(name string) string { return "'" + name + ":" },
		flag:    func(name string) string { return "--" + name },
	},
	"fish": {
		command: func(name string) string { return "-n __petiole_none -a " + name + " -d " },
		flag:    func(name string) string { return " -l " + name + " " },
	},
	"powershell": {
		command: func(name string) string { return "'" + name + "' = @{" },
		flag:    func(name string) string { return "'" + name + "' = @(" },
	},
}

// TestEveryCommandAndFlagIsInEachScript is the ticket's "done when": each
// shell's script has every command and flag of the table, and the aliases
// that are flags, as petiole alone's.
func TestEveryCommandAndFlagIsInEachScript(t *testing.T) {
	if names := shellNames(); !slices.Equal(names, []string{"bash", "zsh", "fish", "powershell"}) {
		t.Fatalf("shells %q", names)
	}
	for _, s := range shells() {
		f := newFixture(t)
		if code := f.run("completion", s.name); code != ExitOK || f.stderr.Len() > 0 {
			t.Fatalf("completion %s: exit %d\n%s", s.name, code, f.output())
		}
		script, in := f.stdout.String(), inScript[s.name]
		if s.name == "bash" && !strings.Contains(script, "_petiole_offer "+strings.Join(completedFrom(Commands(), "").names(), " ")+"\n") {
			t.Errorf("bash: the names offered are not the table's")
		}
		for _, command := range Commands() {
			set, _ := command.flagSet(io.Discard)
			set.VisitAll(func(fl *flag.Flag) {
				if !strings.Contains(script, in.flag(fl.Name)) {
					t.Errorf("%s: no --%s of %q", s.name, fl.Name, command.Name)
				}
			})
			for _, alias := range command.Aliases {
				if name, isFlag := strings.CutPrefix(alias, "--"); isFlag && !strings.Contains(script, in.flag(name)) {
					t.Errorf("%s: no %s", s.name, alias)
				}
			}
			if command.Name == "" {
				continue
			}
			// bash's script has a case only for a command with flags or
			// arguments; every command is in its list of names, above.
			bare := len(command.flagNames()) == 0 && command.complete == completeNothing
			if !(s.name == "bash" && bare) && !strings.Contains(script, in.command(command.Name)) {
				t.Errorf("%s: no command %q", s.name, command.Name)
			}
		}
	}
}

func (c Command) flagNames() []string {
	set, _ := c.flagSet(io.Discard)
	var names []string
	set.VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })

	return names
}

// TestEveryArgumentIsCompleted: a command that takes an argument says
// what a shell completes it with, so none is left to the shell's default.
func TestEveryArgumentIsCompleted(t *testing.T) {
	for _, command := range Commands() {
		if (command.MaxArgs > 0) != (command.complete != completeNothing) {
			t.Errorf("%q takes %d arguments, completed with %d", command.Name, command.MaxArgs, command.complete)
		}
	}
}

func TestEachScriptIsTheSameEachTimeAndSaysItsVersion(t *testing.T) {
	f := newFixture(t)
	for _, s := range shellNames() {
		f.run("completion", s)
		first := f.stdout.String()
		f.run("completion", s)
		if f.stdout.String() != first || !strings.Contains(first, "written by petiole 1.2.3.") {
			t.Errorf("%s:\n%s", s, first)
		}
	}
}

func TestCompletionNeedsAShellItKnows(t *testing.T) {
	f := newFixture(t)
	if code := f.run("completion"); code != ExitUsage || f.stderr.String() != "petiole completion: name a shell: bash, zsh, fish or powershell.\n" {
		t.Errorf("exit %d\n%s", code, f.output())
	}
	if code := f.run("completion", "tcsh"); code != ExitUsage || f.stderr.String() != "petiole completion: no script for \"tcsh\"; petiole writes one for bash, zsh, fish or powershell.\n" {
		t.Errorf("exit %d\n%s", code, f.output())
	}
	if code := f.run("completion", "bash", "zsh"); code != ExitUsage {
		t.Errorf("two shells: exit %d", code)
	}
	if f.calls != 0 {
		t.Errorf("%d calls of the API", f.calls)
	}
}

// TestTheWorkflowsLastSeenAreTheOnesCompleted: the ids a script completes
// --workflow with are those the API last listed for the key, kept by any
// command that asked, and only for the API that listed them.
func TestTheWorkflowsLastSeenAreTheOnesCompleted(t *testing.T) {
	f := newFixture(t)
	f.cache = t.TempDir()
	f.env[credentials.EnvKey] = testKey

	if code := f.run("completion", "--workflows"); code != ExitOK || f.output() != "" {
		t.Fatalf("none seen: exit %d\n%s", code, f.output())
	}
	if code := f.run("workflows"); code != ExitOK {
		t.Fatal(f.output())
	}
	f.run("completion", "--workflows")
	if got := f.stdout.String(); got != "calibration_v1\nleaf_area_v1\n" || f.stderr.Len() > 0 {
		t.Fatalf("after workflows:\n%s", f.output())
	}
	calls := f.calls
	f.run("completion", "--workflows")
	if f.calls != calls {
		t.Error("completion --workflows asked the API")
	}

	// The same list is not written again.
	path := filepath.Join(f.cache, seenName)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	f.run("status")
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the same list was written again: %v", err)
	}

	// status keeps a list that changed; an id that cannot name a workflow
	// is not kept.
	f.workflows = `{"object":"list","data":[{"id":"image_quality_v1","object":"workflow","name":"Image quality"},{"id":"$(rm -rf ~)","object":"workflow","name":"Not one"}],"hasMore":false}`
	f.run("status")
	f.run("completion", "--workflows")
	if got := f.stdout.String(); got != "image_quality_v1\n" {
		t.Errorf("after status:\n%s", f.output())
	}

	// Another API has none seen.
	f.env[EnvAPI] = "http://127.0.0.1:1"
	f.run("completion", "--workflows")
	if f.output() != "" {
		t.Errorf("another API:\n%s", f.output())
	}
	f.env[EnvAPI] = f.server.URL

	// login keeps the list too; a key with none, none.
	delete(f.env, credentials.EnvKey)
	f.workflows = `{"object":"list","data":[],"hasMore":false}`
	f.stdin = testKey
	if code := f.run("login", "--with-key"); code != ExitOK {
		t.Fatal(f.output())
	}
	f.run("completion", "--workflows")
	if f.output() != "" {
		t.Errorf("a key with none:\n%s", f.output())
	}
	data, _ := os.ReadFile(path)
	if want := "{\n  \"api\": \"" + f.server.URL + "\",\n  \"workflows\": []\n}\n"; string(data) != want {
		t.Errorf("%s is\n%s", seenName, data)
	}
}

// TestNothingIsKeptWithoutACache: a test's petiole, whose Env has no
// cache, writes nothing on this computer.
func TestNothingIsKeptWithoutACache(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	f.run("workflows")
	f.run("completion", "--workflows")
	if f.output() != "" {
		t.Errorf("%s", f.output())
	}
}

// TestTheZshScriptEscapesWhatItQuotes: a flag's words in zsh's script are
// one quoted word, their brackets and quotes escaped.
func TestTheZshScriptEscapesWhatItQuotes(t *testing.T) {
	got := zshFlag(completedFlag{name: "x", about: "it's [a] test", value: "n"}, "(1 *)")
	if want := `'(1 *)--x=[it'\''s \[a\] test]:n: '`; got != want {
		t.Errorf("%s, not %s", got, want)
	}
	if got := fishQuote(`it's a \ test`); got != `'it\'s a \\ test'` {
		t.Errorf("fish: %s", got)
	}
	if got := psQuote("it's"); got != "'it''s'" {
		t.Errorf("powershell: %s", got)
	}
}
