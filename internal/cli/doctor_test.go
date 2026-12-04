package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/credentials"
)

// The ticket's "done when": petiole doctor on a computer whose clock is
// ten minutes off says so; its output holds no key.
func TestDoctorSaysAClockTenMinutesOffAndNeverTheKey(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	f.now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	code := f.run("doctor")
	out := f.output()
	if code != ExitFailed {
		t.Errorf("exit %d", code)
	}
	for _, want := range []string{
		"petiole      1.2.3\n",
		"Key          " + Mask(testKey) + ", from the PETIOLE_API_KEY variable\n",
		"API          " + f.server.URL + " answered in ",
		"Workflows    leaf_area, calibration\n",
		"Clock        this computer's is 10 min ",
		" ahead of the API's: an upload is refused by a clock minutes off, so set this computer's time\n",
		"To look at, above: this computer's clock.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor lacks %q", want)
		}
	}
	if strings.Contains(out, testKey) || strings.Contains(out, testKey[len(testKey)-8:]) {
		t.Errorf("doctor shows the key")
	}
	if t.Failed() {
		t.Logf("doctor:\n%s", out)
	}

	f.now = func() time.Time { return time.Now().Add(-90 * time.Second) }
	f.run("doctor")
	if !strings.Contains(f.stdout.String(), "Clock        this computer's is 1 min ") || !strings.Contains(f.stdout.String(), " behind the API's: an upload") {
		t.Errorf("90 s behind:\n%s", f.stdout.String())
	}
	f.now = func() time.Time { return time.Now().Add(20 * time.Second) }
	if code := f.run("doctor"); code != ExitOK || !strings.Contains(f.stdout.String(), "Clock        this computer's is ") || !strings.Contains(f.stdout.String(), " s ahead of the API's\n") {
		t.Errorf("20 s ahead: exit %d\n%s", code, f.stdout.String())
	}
}

func TestDoctorFindsNothingWrongWithAClockThatAgrees(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	if code := f.run("doctor"); code != ExitOK || !strings.HasSuffix(f.stdout.String(), "Clock        this computer's agrees with the API's\nNothing was found wrong.\n") {
		t.Errorf("exit %d\n%s", code, f.output())
	}
}

// Without a key, with one the API refuses, or with an API that does not
// answer, doctor says so, and exits 1.
func TestDoctorSaysWhatStandsInTheWay(t *testing.T) {
	f := newFixture(t)
	if code := f.run("doctor"); code != ExitFailed || !strings.Contains(f.stdout.String(), "Key          none: not signed in.") ||
		!strings.Contains(f.stdout.String(), "To look at, above: no key.\n") || strings.Contains(f.stdout.String(), "Workflows") {
		t.Errorf("no key: exit %d\n%s", code, f.output())
	}

	f.env[credentials.EnvKey] = "ptl_live_SomeoneElsesKey0000000000000000Zz99"
	if code := f.run("doctor"); code != ExitFailed || !strings.Contains(f.stdout.String(), "and refused the key: make a new one at "+KeysPage) {
		t.Errorf("a key refused: exit %d\n%s", code, f.output())
	}

	f.env[credentials.EnvKey] = testKey
	f.server.Close()
	if code := f.run("doctor"); code != ExitFailed || !strings.Contains(f.stdout.String(), " did not answer, after ") || !strings.Contains(f.stdout.String(), "To look at, above: the API.") {
		t.Errorf("no API: exit %d\n%s", code, f.output())
	}
}

// The latest release, as GitHub says it: the same, newer, or not read.
func TestDoctorSaysTheLatestRelease(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey
	for latest, want := range map[string]string{
		"1.2.3": "petiole      1.2.3, the latest\n",
		"1.3.0": "petiole      1.2.3; the latest is 1.3.0: brew upgrade petiole, or scoop update petiole, brings it\n",
		"1.1.0": "petiole      1.2.3; the latest release is 1.1.0\n",
	} {
		f.latest = func(context.Context) (string, error) { return latest, nil }
		f.run("doctor")
		if !strings.HasPrefix(f.stdout.String(), want) {
			t.Errorf("latest %s:\n%s", latest, f.stdout.String())
		}
	}
	f.latest = func(context.Context) (string, error) { return "", errors.New("no network") }
	f.run("doctor")
	if !strings.HasPrefix(f.stdout.String(), "petiole      1.2.3; the latest release could not be read: no network\n") {
		t.Errorf("latest not read:\n%s", f.stdout.String())
	}
}

func TestDoctorSaysWhetherTheLiveViewRuns(t *testing.T) {
	env := func(vars map[string]string) Env { return Env{Getenv: func(name string) string { return vars[name] }} }
	if got := terminalWords(env(map[string]string{"TERM": "dumb"})); got != "dumb: plain lines, no live view, as TERM=dumb asks" {
		t.Errorf("dumb: %s", got)
	}
	if got := terminalWords(env(nil)); got != "no TERM: the input or the output is no terminal, so plain lines, no live view" {
		t.Errorf("none: %s", got)
	}
	e := env(map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"})
	e.Screen = newFakeScreen(t, 100, 30)
	if got := terminalWords(e); got != "xterm-256color, 100 by 30, without colours, as NO_COLOR asks: the live view runs in it" {
		t.Errorf("a terminal: %s", got)
	}
	for d, want := range map[time.Duration]string{3 * time.Second: "3 s", 10 * time.Minute: "10 min", 2*time.Hour + 5*time.Second: "2 h 5 s"} {
		if got := spanWords(d); got != want {
			t.Errorf("spanWords(%s) = %s", d, got)
		}
	}
}
