package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/cli"
	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// These tests complete petiole's command lines in each shell found on this
// computer, through the script petiole completion writes: bash and
// PowerShell on GitHub's runners, zsh on macOS's, fish where it is
// installed. A shell that is not found is skipped.
//
// PETIOLE_TEST_ZSHENV and PETIOLE_TEST_FISH_FUNCTIONS are for a zsh or a
// fish unpacked outside the prefix it was built for: a file the zsh
// sources first, to set its module_path and fpath, and the folder of
// fish's own functions.

// installed is petiole on PATH in a folder of its own, as a person has it,
// with the workflows of an API seen by `petiole workflows`, and dir, a
// folder to complete in: two folders and a photo.
func installed(t *testing.T) (dir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	name := "petiole"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, name), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(asCommand, "1")
	// Where the binary keeps what it saw: os.UserCacheDir's folder.
	cache := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LocalAppData", cache)
	case "darwin", "ios":
		t.Setenv("HOME", cache)
	default:
		t.Setenv("XDG_CACHE_HOME", cache)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/pads" {
			w.Write([]byte(`{"version":1,"pads":[` +
				`{"id":"ring-orig","version":1,"name":"Leaf pad","status":"current","dictionary":"DICT_ARUCO_ORIGINAL","markers":[],"circles":[],"provides":["scale"],"print":null},` +
				`{"id":"ring-4x4-kpnw","version":1,"name":"Pro pad","status":"current","dictionary":"DICT_4X4_250","markers":[],"circles":[],"provides":["scale"],"print":null}]}`))
			return
		}
		w.Write([]byte(`{"object":"list","data":[` +
			`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d"},` +
			`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d"}],"hasMore":false}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv(cli.EnvAPI, server.URL)
	t.Setenv(credentials.EnvKey, e2eKey)
	if out := petiole(t, "", "workflows"); out.code != 0 {
		t.Fatalf("petiole workflows: exit %d\n%s", out.code, out.stderr)
	}
	if out := petiole(t, "", "completion", "--workflows"); out.stdout != "calibration\nleaf_area\n" {
		t.Fatalf("petiole completion --workflows:\n%s%s", out.stdout, out.stderr)
	}
	if out := petiole(t, "", "pads"); out.code != 0 {
		t.Fatalf("petiole pads: exit %d\n%s", out.code, out.stderr)
	}

	dir = t.TempDir()
	for _, folder := range []string{"plot-1", "plot two"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), []byte("photo"), 0o644); err != nil {
		t.Fatal(err)
	}

	return dir
}

// shell runs script, a file of extension ext, in dir with the shell name,
// a minute at most, and returns what it printed.
func shell(t *testing.T, dir, script, ext, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	file := filepath.Join(t.TempDir(), "cases"+ext)
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, name, append(args, file)...)
	command.Dir = dir
	command.Stdin = strings.NewReader("")
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}

	return strings.ReplaceAll(string(out), "\r", "")
}

// completions are the lines "<case> -> <a>,<b>" a script printed, by case,
// each list sorted and cleaned by clean.
func completions(out string, clean func(string) string) map[string]string {
	got := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		key, list, found := strings.Cut(line, " -> ")
		if !found {
			continue
		}
		var items []string
		for _, item := range strings.Split(list, ",") {
			if item = clean(item); item != "" {
				items = append(items, item)
			}
		}
		slices.Sort(items)
		got[key] = strings.Join(items, ",")
	}

	return got
}

// check compares what a shell completed each line to with want; out is
// all it printed, shown when one differs.
func check(t *testing.T, shell, out string, got, want map[string]string) {
	t.Helper()
	failed := false
	for line, completed := range want {
		if got[line] != completed {
			t.Errorf("%s: %q completes to %q, not %q", shell, line, got[line], completed)
			failed = true
		}
	}
	if failed {
		t.Logf("%s printed:\n%s", shell, out)
	}
}

func TestBashCompletesPetiole(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no bash, or Windows'")
	}
	dir := installed(t)
	// Under set -e, as GitHub runs a step, a function of the script that
	// ends with a failing status stops the shell, and the cases after it.
	script := `set -e
eval "$(petiole completion bash)"
comp() {
    local line="$*"
    COMP_WORDS=("$@"); COMP_CWORD=$(($# - 1)); COMPREPLY=()
    _petiole
    local IFS=,
    echo "$line -> ${COMPREPLY[*]}"
}
comp petiole me
comp petiole ''
comp petiole --workflow ''
comp petiole measure --wo
comp petiole measure --workflow ''
comp petiole measure --workflow = le
comp petiole measure --limit ''
comp petiole measure --limit 5 ''
comp petiole measure ''
comp petiole status ''
comp petiole status plot-1 ''
comp petiole workflows c
comp petiole help st
comp petiole completion ''
comp petiole pads ring-
`
	out := shell(t, dir, script, ".sh", bash, "--norc", "--noprofile")
	check(t, "bash", out, completions(out, strings.TrimSpace), map[string]string{
		"petiole me":                      "measure",
		"petiole ":                        "cancel,check,completion,correct,doctor,help,login,logout,measure,open,pads,status,usage,version,workflows",
		"petiole --workflow ":             "calibration,leaf_area",
		"petiole measure --wo":            "--workflow",
		"petiole measure --workflow ":     "calibration,leaf_area",
		"petiole measure --workflow = le": "leaf_area",
		"petiole measure --limit ":        "",
		"petiole measure --limit 5 ":      "a.jpg,plot two,plot-1",
		"petiole measure ":                "a.jpg,plot two,plot-1",
		"petiole status ":                 "plot two,plot-1",
		"petiole status plot-1 ":          "",
		"petiole workflows c":             "calibration",
		"petiole help st":                 "status",
		"petiole completion ":             "bash,fish,powershell,zsh",
		"petiole pads ring-":              "ring-4x4-kpnw,ring-orig",
	})
}

// TestZshCompletesPetiole types each line into an interactive zsh, presses
// Tab, and reads the line back: what a person sees. The script is in a
// folder of $fpath, as Homebrew puts it.
func TestZshCompletesPetiole(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("no zsh")
	}
	hook := `[[ -n $PETIOLE_TEST_ZSHENV ]] && source $PETIOLE_TEST_ZSHENV` + "\n"
	// The system's own zshrc is not read, nor any of the person's.
	zshenv := "unsetopt global_rcs\n" + hook
	if out, err := exec.Command(zsh, "-fc", hook+"zmodload zsh/zpty").CombinedOutput(); err != nil {
		t.Skipf("zsh has no zpty: %v %s", err, out)
	}
	dir := installed(t)
	functions, home := t.TempDir(), t.TempDir()
	if out := petiole(t, "", "completion", "zsh"); out.code != 0 {
		t.Fatal(out.stderr)
	} else if err := os.WriteFile(filepath.Join(functions, "_petiole"), []byte(out.stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(home, ".zshenv"), []byte(zshenv), 0o644)
	os.WriteFile(filepath.Join(home, ".zshrc"), []byte(`fpath=(`+functions+` $fpath)
PS1='' PROMPT='' RPROMPT=''
unsetopt beep
autoload -Uz compinit && compinit -u -D
_said() { print -r -- $'\n'"LINE:$BUFFER"$'\n'"SAID"; exit }
zle -N _said
bindkey '^I' complete-word
bindkey '^X' _said
print -r -- READY
`), 0o644)
	t.Setenv("ZDOTDIR", home)
	lines := []string{
		"petiole me", "petiole measure --dr", "petiole measure --workflow le", "petiole measure --workflow=ca",
		"petiole status a", "petiole open plot-", "petiole completion f", "petiole help wo", "petiole pads ring-4",
	}
	script := hook + `zmodload zsh/zpty
for line in ` + strings.Join(quoteAll(lines), " ") + `; do
  zpty z zsh -i
  zpty -r z out '*READY*'
  zpty -w -n z "$line"$'\t\C-x'
  zpty -r z out '*SAID*'
  zpty -d z
  said=(${(M)${(f)${out//$'\r'/}}:#LINE:*})
  print -r -- "$line -> ${said#LINE:}"
done
`
	out := shell(t, dir, script, ".zsh", zsh, "-f")
	check(t, "zsh", out, completions(out, func(s string) string { return s }), map[string]string{
		"petiole me":                    "petiole measure ",
		"petiole measure --dr":          "petiole measure --dry-run ",
		"petiole measure --workflow le": "petiole measure --workflow leaf_area ",
		"petiole measure --workflow=ca": "petiole measure --workflow=calibration ",
		"petiole status a":              "petiole status a",
		"petiole open plot-":            "petiole open plot-1/",
		"petiole completion f":          "petiole completion fish ",
		"petiole help wo":               "petiole help workflows ",
		"petiole pads ring-4":           "petiole pads ring-4x4-kpnw ",
	})
}

func quoteAll(words []string) []string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}

	return quoted
}

func TestFishCompletesPetiole(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("no fish")
	}
	dir := installed(t)
	lines := []string{
		"petiole meas", "petiole measure --workflow ", "petiole measure --workflow=le", "petiole measure --limit ",
		"petiole measure ", "petiole status ", "petiole status plot-1 ", "petiole completion ", "petiole pads ",
	}
	script := `if set -q PETIOLE_TEST_FISH_FUNCTIONS
    set -g fish_function_path $PETIOLE_TEST_FISH_FUNCTIONS $fish_function_path
end
petiole completion fish | source
for line in ` + strings.Join(quoteAll(lines), " ") + `
    set -l joined (string join -- , (complete -C $line | string replace -r '\t.*' ''))
    echo "$line -> $joined"
end
`
	out := shell(t, dir, script, ".fish", fish, "--no-config")
	check(t, "fish", out, completions(out, strings.TrimSpace), map[string]string{
		"petiole meas":                  "measure",
		"petiole measure --workflow ":   "calibration,leaf_area",
		"petiole measure --workflow=le": "--workflow=leaf_area",
		"petiole measure --limit ":      "",
		"petiole measure ":              "a.jpg,plot two/,plot-1/",
		"petiole status ":               "plot two/,plot-1/",
		"petiole status plot-1 ":        "",
		"petiole completion ":           "bash,fish,powershell,zsh",
		"petiole pads ":                 "ring-4x4-kpnw,ring-orig",
	})
}

// TestPowerShellCompletesPetiole asks PowerShell 7, and Windows PowerShell
// 5.1 on Windows, what Tab completes each line to.
func TestPowerShellCompletesPetiole(t *testing.T) {
	var found []string
	for _, name := range []string{"pwsh", "powershell"} {
		if path, err := exec.LookPath(name); err == nil {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		t.Skip("no PowerShell")
	}
	dir := installed(t)
	lines := []string{
		"petiole me", "petiole measure --wo", "petiole measure --workflow ", "petiole measure --workflow=le",
		"petiole measure --limit ", "petiole measure ", "petiole status ", "petiole status plot-1 ",
		"petiole workflows c", "petiole completion p", "petiole help st", "petiole pads ring-o",
	}
	var quoted []string
	for _, line := range lines {
		quoted = append(quoted, "'"+strings.ReplaceAll(line, "'", "''")+"'")
	}
	script := `$ErrorActionPreference = 'Stop'
petiole completion powershell | Out-String | Invoke-Expression
foreach ($line in @(` + strings.Join(quoted, ", ") + `)) {
    try {
        $result = TabExpansion2 -inputScript $line -cursorColumn $line.Length
        $texts = @($result.CompletionMatches | ForEach-Object { $_.CompletionText })
    } catch {
        # The empty word the script gives alone, for nothing to complete,
        # is refused here; at the keyboard nothing is completed.
        if ($_.Exception.Message -notmatch '"completionText" is null') { throw }
        $texts = @()
    }
    $line + ' -> ' + ($texts -join ',')
}
`
	// A path is completed as PowerShell writes one: quoted when it has a
	// space, after .\ or ./, and a folder may end with its separator.
	clean := func(item string) string {
		item = strings.Trim(strings.TrimSpace(item), `'"`)
		item = strings.TrimPrefix(strings.TrimPrefix(item, `.\`), "./")
		return strings.TrimRight(item, `\/`)
	}
	args := []string{"-NoProfile", "-NonInteractive"}
	if runtime.GOOS == "windows" {
		args = append(args, "-ExecutionPolicy", "Bypass")
	}
	for _, path := range found {
		out := shell(t, dir, script, ".ps1", path, append(args, "-File")...)
		check(t, filepath.Base(path), out, completions(out, clean), map[string]string{
			"petiole me":                    "measure",
			"petiole measure --wo":          "--workflow",
			"petiole measure --workflow ":   "calibration,leaf_area",
			"petiole measure --workflow=le": "--workflow=leaf_area",
			"petiole measure --limit ":      "",
			"petiole measure ":              "a.jpg,plot two,plot-1",
			"petiole status ":               "plot two,plot-1",
			"petiole status plot-1 ":        "",
			"petiole workflows c":           "calibration",
			"petiole completion p":          "powershell",
			"petiole help st":               "status",
			"petiole pads ring-o":           "ring-orig",
		})
	}
}
