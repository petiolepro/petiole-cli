package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// The usage was typed by hand until the commands were a table (B1-C08);
// written from the table, it is the same, but for two lines corrected
// then: status says which key is kept, not whose, and help also prints a
// command's usage. Since then it has gained workflows (B1-C10), cancel
// (B1-C13), completion (B1-C15), whose name widened the column of names
// by a space, pads (B1-C18), usage and doctor (B1-C16), check (B1-C12), and correct (B1-C20).
func TestTheUsageIsWhatItWasWhenTyped(t *testing.T) {
	want, err := os.ReadFile("testdata/usage.txt")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)

	if code := f.run("help"); code != ExitOK || f.stdout.String() != string(want) {
		t.Fatalf("help: exit %d\n%s", code, f.output())
	}
	if code := f.run("--help"); code != ExitOK || f.stdout.String() != string(want) {
		t.Fatalf("--help: exit %d\n%s", code, f.output())
	}
}

func TestHelpForACommand(t *testing.T) {
	f := newFixture(t)

	if code := f.run("help", "measure"); code != ExitOK {
		t.Fatalf("help measure: exit %d\n%s", code, f.output())
	}
	for _, want := range []string{"Usage: petiole measure [--again] [--checked] [--daily-limit n] [--detach] [--dry-run] [--json] [--limit n] [--plain] [--workflow name] [folder or photo]\n", "Measure the photos of this folder, or of the one given.\n", "  -limit n\n", `(default "leaf_area")`} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("help measure lacks %q:\n%s", want, f.stdout.String())
		}
	}
	if code := f.run("help", "upload"); code != ExitUsage || !strings.Contains(f.stderr.String(), `no command "upload"`) {
		t.Fatalf("help upload: exit %d\n%s", code, f.output())
	}
	if code := f.run(""); code != ExitUsage || !strings.Contains(f.stderr.String(), `no command ""`) {
		t.Fatalf("an empty command: exit %d\n%s", code, f.output())
	}
}

func reference(t *testing.T) Reference {
	t.Helper()
	var text bytes.Buffer
	if err := WriteReference(&text, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	var again bytes.Buffer
	WriteReference(&again, "1.2.3")
	if text.String() != again.String() {
		t.Fatal("the reference is not the same twice")
	}
	var ref Reference
	if err := json.Unmarshal(text.Bytes(), &ref); err != nil {
		t.Fatalf("the reference is no JSON: %v\n%s", err, text.String())
	}
	if ref.Schema != ReferenceSchema || ref.Name != "petiole" || ref.Version != "1.2.3" {
		t.Fatalf("the reference's head: %d %q %q", ref.Schema, ref.Name, ref.Version)
	}
	if !strings.Contains(text.String(), `"flags": []`) {
		t.Error("a command without flags should list none, not leave them out")
	}

	return ref
}

// optionLine is a flag's line in the usage the binary prints.
var optionLine = regexp.MustCompile(`^  -([a-z-]+)`)

// Every command the binary runs is in the reference, under its words, with
// the flags its own usage prints, and nothing else is.
func TestTheReferenceHasEveryCommandAndFlag(t *testing.T) {
	ref := reference(t)
	f := newFixture(t)

	var names []string
	for _, command := range ref.Commands {
		names = append(names, command.Name)
		if command.Summary == "" || command.Usage == "" {
			t.Errorf("command %q: no summary or usage", command.Name)
		}
		if command.Name == "" {
			continue
		}
		for _, word := range append([]string{command.Name}, command.Aliases...) {
			if code := f.run(word, "--no-such-flag"); code != ExitUsage || !strings.Contains(f.stderr.String(), "Usage: "+command.Usage+"\n") {
				t.Fatalf("%s --no-such-flag: exit %d\n%s", word, code, f.output())
			}
		}
		var printed []string
		lines := bufio.NewScanner(strings.NewReader(f.stderr.String()))
		for lines.Scan() {
			if match := optionLine.FindStringSubmatch(lines.Text()); match != nil {
				printed = append(printed, match[1])
			}
		}
		var listed []string
		for _, flag := range command.Flags {
			listed = append(listed, flag.Name)
			if flag.About == "" || flag.Type == "" {
				t.Errorf("%s --%s: no words or no type", command.Name, flag.Name)
			}
			if (flag.Type == "boolean") != (flag.Value == "") {
				t.Errorf("%s --%s: a %s that takes %q", command.Name, flag.Name, flag.Type, flag.Value)
			}
		}
		if !slices.Equal(printed, listed) {
			t.Errorf("%s: the usage prints the flags %v, the reference lists %v", command.Name, printed, listed)
		}
	}
	if want := []string{"", "login", "measure", "check", "correct", "cancel", "status", "usage", "workflows", "pads", "open", "logout", "doctor", "completion", "version", "help"}; !slices.Equal(names, want) {
		t.Errorf("the reference's commands are %q, not %q", names, want)
	}
	if code := f.run("upload"); code != ExitUsage {
		t.Errorf("a command not in the table ran: exit %d", code)
	}
}

func TestTheReferenceHasEveryExitCodeAndVariable(t *testing.T) {
	ref := reference(t)

	var codes []int
	for _, exit := range ref.ExitCodes {
		codes = append(codes, exit.Code)
	}
	if !slices.Equal(codes, []int{ExitOK, ExitFailed, ExitUsage, ExitAgain}) {
		t.Errorf("the exit codes are %v", codes)
	}
	var variables []string
	for _, variable := range ref.Environment {
		variables = append(variables, variable.Name)
	}
	if !slices.Equal(variables, []string{credentials.EnvKey, "NO_COLOR", "TERM"}) {
		t.Errorf("the variables are %v", variables)
	}
	if slices.Contains(variables, EnvAPI) {
		t.Errorf("%s is a test's, and not in the reference", EnvAPI)
	}
}

// The columns are those of the table the fixtures are expected to give,
// worked out by hand for B1-C03.
func TestTheReferenceHasTheTablesColumns(t *testing.T) {
	ref := reference(t)
	expected, err := os.ReadFile("testdata/fixtures-expected.csv")
	if err != nil {
		t.Fatal(err)
	}
	header := strings.Split(strings.SplitN(string(expected), "\n", 2)[0], ",")

	var columns []string
	units := map[string]string{}
	for _, column := range ref.Table.Columns {
		columns = append(columns, column.Name)
		units[column.Name] = column.Unit
		if column.About == "" {
			t.Errorf("column %s: no words", column.Name)
		}
	}
	if !slices.Equal(columns, header) {
		t.Errorf("the reference's columns are %v, the table's %v", columns, header)
	}
	if units["area_cm2"] != "cm²" || units["perimeter_cm"] != "cm" || units["scale_px_per_cm"] != "px/cm" {
		t.Errorf("the units are %v", units)
	}
	var files []string
	for _, file := range ref.Files {
		files = append(files, file.Path)
	}
	want := []string{"Petiole/sent.json", "Petiole/results.csv", "Petiole/marked/", "Petiole/<workflow>/sent.json", "Petiole/<workflow>/results.csv"}
	if ref.Table.Path != "Petiole/results.csv" || !slices.Equal(files, want) {
		t.Errorf("the files are %v, the table %s", files, ref.Table.Path)
	}
	// Another workflow's table says its columns, as folder has them.
	if about := ref.Files[4].About; !strings.Contains(about, "file, object") || !strings.Contains(about, "status, reason, analysis") {
		t.Errorf("another workflow's table is %q", about)
	}
}
