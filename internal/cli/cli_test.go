package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/credentials"
)

const testKey = "ptl_live_AbCdEfGhIjKlMnOpQrStUvWxYz012345Q7hc"

// memoryRing is a credential store in memory.
type memoryRing struct{ secrets map[string]string }

func (r *memoryRing) Get(service, account string) (string, error) {
	secret, ok := r.secrets[service+"/"+account]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return secret, nil
}

func (r *memoryRing) Set(service, account, secret string) error {
	r.secrets[service+"/"+account] = secret
	return nil
}

func (r *memoryRing) Delete(service, account string) error {
	if _, ok := r.secrets[service+"/"+account]; !ok {
		return keyring.ErrNotFound
	}
	delete(r.secrets, service+"/"+account)
	return nil
}

// fixture is the command with an API of its own, a credential store in
// memory and its output kept.
type fixture struct {
	t      *testing.T
	server *httptest.Server
	ring   *memoryRing
	dir    string
	env    map[string]string
	stdin  string
	typed  *string
	stdout bytes.Buffer
	stderr bytes.Buffer
	// accepted is the one key the API takes; calls counts its requests.
	accepted string
	calls    int
	// workflows is the API's list of workflows, when not the fixture's two.
	workflows string
	// cache is Env.Cache: "" keeps nothing.
	cache string
	// pads is the API's registry of pads, when not testdata/pads.json.
	pads string
	// usage is the API's answer to GET /v1/usage, and noBatches an API
	// without batches.
	usage     string
	noBatches bool
	// now is this computer's clock, and latest the latest release.
	now    func() time.Time
	latest func(context.Context) (string, error)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, ring: &memoryRing{secrets: map[string]string{}}, dir: t.TempDir(), env: map[string]string{}, accepted: testKey}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		if r.Header.Get("Authorization") != "Bearer "+f.accepted {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"type":"https://docs.petiole.pro/errors/authentication_required","title":"An API key is required.","status":401,"code":"authentication_required","requestId":"req_01"}`))
			return
		}
		if r.URL.Path == "/v1/usage" {
			usage := f.usage
			if usage == "" {
				usage = `{"object":"usage","from":"","to":"","days":[],"predictions":[]}`
			}
			w.Write([]byte(usage))
			return
		}
		if r.URL.Path == "/v1/batches" {
			if f.noBatches {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"title":"Not found.","status":404,"code":"not_found"}`))
				return
			}
			w.Write([]byte(`{"object":"list","data":[],"hasMore":false}`))
			return
		}
		if r.URL.Path == "/v1/pads" {
			if f.pads == "" {
				data, err := os.ReadFile(filepath.Join("testdata", "pads.json"))
				if err != nil {
					t.Error(err)
				}
				f.pads = string(data)
			}
			w.Write([]byte(f.pads))
			return
		}
		if f.workflows != "" {
			w.Write([]byte(f.workflows))
			return
		}
		w.Write([]byte(`{"object":"list","data":[` +
			`{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d"},` +
			`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d"}],"hasMore":false}`))
	}))
	t.Cleanup(f.server.Close)
	f.env[EnvAPI] = f.server.URL

	return f
}

func (f *fixture) run(args ...string) int {
	f.t.Helper()
	f.stdout.Reset()
	f.stderr.Reset()
	env := Env{
		Stdin:   strings.NewReader(f.stdin),
		Stdout:  &f.stdout,
		Stderr:  &f.stderr,
		Getenv:  func(name string) string { return f.env[name] },
		Version: "1.2.3",
		Store: func(account string) *credentials.Store {
			return &credentials.Store{Account: account, Dir: f.dir, Ring: f.ring, Getenv: func(name string) string { return f.env[name] }}
		},
		Client: func(origin, key string) *api.Client {
			return &api.Client{BaseURL: origin, Key: key, UserAgent: "petiole-cli/test", Sleep: func(time.Duration) {}}
		},
		Cache:  f.cache,
		Now:    f.now,
		Latest: f.latest,
	}
	if f.typed != nil {
		env.ReadSecret = func(string) (string, error) { return *f.typed, nil }
	}

	return Run(context.Background(), args, env)
}

func (f *fixture) kept() string {
	for _, secret := range f.ring.secrets {
		return secret
	}
	return ""
}

func (f *fixture) output() string {
	return f.stdout.String() + f.stderr.String()
}

func TestLoginChecksTheKeyKeepsItAndNeverShowsIt(t *testing.T) {
	f := newFixture(t)
	typed := "  " + testKey + "\n"
	f.typed = &typed

	code := f.run("login")

	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}
	if f.kept() != testKey || f.calls != 1 {
		t.Fatalf("kept %q after %d calls", f.kept(), f.calls)
	}
	out := f.stdout.String()
	for _, want := range []string{"Signed in with ptl_live_…Q7hc, kept in the system's credential store.", "This key may use 2 workflows:", "  leaf_area", "  calibration", KeysPage} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(f.output(), testKey) || strings.Contains(f.output(), "AbCdEf") {
		t.Fatalf("the key is in the output:\n%s", f.output())
	}
}

func TestLoginTakesTheKeyFromStandardInputInAScript(t *testing.T) {
	f := newFixture(t)
	f.stdin = testKey + "\n"

	if code := f.run("login", "--with-key"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}

	if f.kept() != testKey {
		t.Fatalf("kept %q", f.kept())
	}
	if strings.Contains(f.output(), "paste it") {
		t.Fatalf("a script was asked to paste:\n%s", f.output())
	}
}

func TestLoginWithoutATerminalAsksForTheKeyRatherThanWaitInSilence(t *testing.T) {
	f := newFixture(t)
	f.stdin = testKey + "\n"

	if code := f.run("login"); code != ExitOK || f.kept() != testKey {
		t.Fatalf("exit %d, kept %q: %s", code, f.kept(), f.output())
	}

	for _, want := range []string{"Make an API key at " + KeysPage + ", paste it here and press Enter.", "It will show as you paste it"} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.stderr.String())
		}
	}
	if strings.Contains(f.stdout.String(), "paste it") {
		t.Fatalf("the question is on stdout:\n%s", f.stdout.String())
	}
}

func TestLoginKeepsNothingOfAKeyTheAPIRefuses(t *testing.T) {
	f := newFixture(t)
	f.stdin = "ptl_live_revoked0000000000000000000000000000\n"

	code := f.run("login", "--with-key")

	if code != ExitFailed || f.kept() != "" {
		t.Fatalf("exit %d, kept %q", code, f.kept())
	}
	for _, want := range []string{"The API did not accept the key: An API key is required. Make a new one at " + KeysPage, "Nothing was kept."} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.stderr.String())
		}
	}
}

func TestLoginSaysWhatAStagingKeyIs(t *testing.T) {
	f := newFixture(t)
	f.stdin = "ptl_test_000000000000000000000000000000000000\n"

	if code := f.run("login", "--with-key"); code != ExitFailed {
		t.Fatalf("exit %d", code)
	}

	if !strings.Contains(f.stderr.String(), "A ptl_test_ key is not production's") {
		t.Fatalf("stderr:\n%s", f.stderr.String())
	}
}

func TestLoginRefusesWhatIsNoKeyWithoutCallingTheAPI(t *testing.T) {
	for name, input := range map[string]string{"nothing": "\n", "no input": "", "another secret": "sk-something\n", "two words": "ptl_live_a b\n"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.stdin = input

			code := f.run("login", "--with-key")

			if code != ExitFailed || f.calls != 0 || f.kept() != "" {
				t.Fatalf("exit %d, %d calls, kept %q: %s", code, f.calls, f.kept(), f.output())
			}
		})
	}
}

func TestStatusNamesTheKeyAndWhatItMayUse(t *testing.T) {
	f := newFixture(t)
	f.ring.secrets["petiole-cli/"+strings.TrimPrefix(f.server.URL, "http://")] = testKey

	if code := f.run("status"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}

	out := f.stdout.String()
	for _, want := range []string{"Key        ptl_live_…Q7hc, kept in the system's credential store", "API        " + f.server.URL, "Workflows  leaf_area    Leaf area", "           calibration  Calibration"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(f.output(), testKey) {
		t.Fatal("the key is in the output")
	}
}

func TestStatusAsJSON(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = testKey

	if code := f.run("status", "--json"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, f.output())
	}

	var got statusJSON
	if err := json.Unmarshal(f.stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v:\n%s", err, f.stdout.String())
	}
	if !got.SignedIn || got.Key != "ptl_live_…Q7hc" || got.KeySource != "environment" || got.API != f.server.URL || len(got.Workflows) != 2 || got.Workflows[0] != (statusWorkflow{ID: "leaf_area_v1", Name: "Leaf area"}) {
		t.Fatalf("status = %+v", got)
	}
}

func TestStatusWithoutAKeySaysHowToSignIn(t *testing.T) {
	f := newFixture(t)

	code := f.run("status")

	if code != ExitFailed || f.calls != 0 || !strings.Contains(f.stdout.String(), "Not signed in. Run `petiole login` with a key from "+KeysPage+", or give one in the PETIOLE_API_KEY variable.") {
		t.Fatalf("exit %d, %d calls:\n%s", code, f.calls, f.output())
	}

	f.run("status", "--json")
	var got statusJSON
	if err := json.Unmarshal(f.stdout.Bytes(), &got); err != nil || got.SignedIn || got.Workflows == nil {
		t.Fatalf("%v: %+v\n%s", err, got, f.stdout.String())
	}
}

func TestStatusWithAKeyThatWasRevokedSaysSo(t *testing.T) {
	f := newFixture(t)
	f.env[credentials.EnvKey] = "ptl_live_revoked0000000000000000000000000000"

	code := f.run("status")

	if code != ExitFailed || !strings.Contains(f.stderr.String(), "The API did not accept the key") || !strings.Contains(f.stderr.String(), "ptl_live_…0000 is from the PETIOLE_API_KEY variable") {
		t.Fatalf("exit %d:\n%s", code, f.stderr.String())
	}
}

func TestLogoutRemovesTheKeyAndSaysItStillWorks(t *testing.T) {
	f := newFixture(t)
	f.stdin = testKey + "\n"
	f.run("login", "--with-key")

	if code := f.run("logout"); code != ExitOK || f.kept() != "" {
		t.Fatalf("exit %d, kept %q", code, f.kept())
	}
	if !strings.Contains(f.stdout.String(), "revoke it at "+KeysPage) {
		t.Fatalf("output:\n%s", f.stdout.String())
	}

	if code := f.run("logout"); code != ExitOK || !strings.Contains(f.stdout.String(), "No key was kept") {
		t.Fatalf("a second logout: exit %d\n%s", code, f.stdout.String())
	}
}

func TestAKeyIsSentOverHTTPSOnlyButToThisComputer(t *testing.T) {
	for address, allowed := range map[string]bool{
		"https://api.petiole.pro":  true,
		"http://127.0.0.1:4010":    true,
		"http://localhost:4010/":   true,
		"http://api.petiole.pro":   false,
		"http://192.168.1.20:4010": false,
		"ftp://api.petiole.pro":    false,
		"not an address":           false,
	} {
		_, _, err := origin(Env{Getenv: func(string) string { return address }})
		if (err == nil) != allowed {
			t.Errorf("origin(%q) error = %v, allowed %v", address, err, allowed)
		}
	}
	base, account, err := origin(Env{Getenv: func(string) string { return "" }})
	if err != nil || base != api.DefaultBaseURL || account != "api.petiole.pro" {
		t.Fatalf("the default origin = %q, %q, %v", base, account, err)
	}
}

func TestMaskShowsTheKindAndTheLastFourAndNoMore(t *testing.T) {
	for key, want := range map[string]string{
		testKey:               "ptl_live_…Q7hc",
		"ptl_test_0123456789": "ptl_test_…6789",
		"ptl_live_short":      "ptl_live_…",
		"whatever":            "…",
		"":                    "…",
	} {
		if got := Mask(key); got != want {
			t.Errorf("Mask(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestExplain(t *testing.T) {
	const origin = "https://api.petiole.pro"
	for name, testCase := range map[string]struct {
		err  error
		want string
	}{
		"no network": {errors.New("dial tcp: no route to host"), "Could not reach https://api.petiole.pro: dial tcp: no route to host"},
		"rate limit": {&api.Error{Status: 429, Code: "rate_limited", RetryAfter: 12 * time.Second}, "Try again in 12s."},
		"the edge":   {&api.Error{Status: 403, Title: "Forbidden"}, "answered 403 Forbidden, which is not the API's own answer"},
		"the API":    {&api.Error{Status: 500, Code: "internal_error", Title: "Something went wrong.", RequestID: "req_9"}, "The API answered 500 internal_error: Something went wrong. If you contact us, quote req_9."},
	} {
		if got := explain(testCase.err, origin); !strings.Contains(got, testCase.want) {
			t.Errorf("%s: %q lacks %q", name, got, testCase.want)
		}
	}
}

func TestTheCommandItself(t *testing.T) {
	f := newFixture(t)

	if code := f.run(); code != ExitOK || !strings.Contains(f.stdout.String(), "petiole login") {
		t.Fatalf("no command: exit %d\n%s", code, f.output())
	}
	if code := f.run("version"); code != ExitOK || f.stdout.String() != "petiole 1.2.3\n" {
		t.Fatalf("version: exit %d %q", code, f.stdout.String())
	}
	if code := f.run("upload"); code != ExitUsage || !strings.Contains(f.stderr.String(), `no command "upload"`) {
		t.Fatalf("an unknown command: exit %d\n%s", code, f.output())
	}
	if code := f.run("status", "--yaml"); code != ExitUsage {
		t.Fatalf("an unknown flag: exit %d", code)
	}
	if code := f.run("logout", "now"); code != ExitUsage || !strings.Contains(f.stderr.String(), `"now" is not expected`) {
		t.Fatalf("an argument too many: exit %d\n%s", code, f.output())
	}
}

// -h after a command is its usage, asked for: what petiole help says of
// it, on stdout, and no error. A flag that is none is still one.
func TestHelpAfterACommandIsItsUsage(t *testing.T) {
	f := newFixture(t)
	if code := f.run("help", "measure"); code != ExitOK {
		t.Fatalf("help measure: exit %d", code)
	}
	want := f.stdout.String()

	for _, args := range [][]string{{"measure", "--help"}, {"measure", "-h"}, {"measure", "--dry-run", "-help", "photos"}} {
		if code := f.run(args...); code != ExitOK || f.stdout.String() != want || f.stderr.Len() != 0 {
			t.Errorf("petiole %s: exit %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, f.stdout.String(), f.stderr.String())
		}
	}
	for _, command := range Commands() {
		if command.Name == "" {
			continue
		}
		if code := f.run(command.Name, "--help"); code != ExitOK || !strings.HasPrefix(f.stdout.String(), "Usage: petiole "+command.Name) || f.stderr.Len() != 0 {
			t.Errorf("petiole %s --help: exit %d\nstdout:\n%s\nstderr:\n%s", command.Name, code, f.stdout.String(), f.stderr.String())
		}
	}
	if f.calls != 0 {
		t.Errorf("asking for a usage made %d calls of the API", f.calls)
	}
	if code := f.run("measure", "--halp"); code != ExitUsage || f.stdout.Len() != 0 {
		t.Errorf("petiole measure --halp: exit %d, stdout %q", code, f.stdout.String())
	}
}

// After --, every word is an argument, whatever it begins with.
func TestAfterTwoDashesEveryWordIsAnArgument(t *testing.T) {
	f := newFixture(t)

	if code := f.run("measure", "--dry-run", "--", "-old"); code != ExitUsage || !strings.Contains(f.stderr.String(), "no folder or photo at -old.") {
		t.Errorf("measure -- -old: exit %d, stderr %q", code, f.stderr.String())
	}
	if code := f.run("measure", "--", "-h"); code != ExitUsage || !strings.Contains(f.stderr.String(), "no folder or photo at -h.") {
		t.Errorf("measure -- -h: exit %d, stderr %q", code, f.stderr.String())
	}
	if code := f.run("status", "--", "-a", "-b"); code != ExitUsage || !strings.Contains(f.stderr.String(), `petiole status: "-b" is not expected.`) {
		t.Errorf("status -- -a -b: exit %d, stderr %q", code, f.stderr.String())
	}
}

// What stopped a run is said with what the run was doing, and an error
// that is not the API's in its own words, not as a network's.
func TestWhatStoppedARunIsSaidInItsOwnWords(t *testing.T) {
	const origin = "https://api.petiole.pro"
	refused := &api.Error{Status: 500, Code: "internal_error", Detail: "Why."}
	for _, testCase := range []struct {
		err  error
		want string
	}{
		{refused, "The API answered 500 internal_error: Why."},
		{fmt.Errorf("batch bat_1: it could not be started for 2m0s: %w", refused), "Batch bat_1: it could not be started for 2m0s. The API answered 500 internal_error: Why."},
		{errors.New("/photos/Petiole/sent.json could not be written: no space left on device"), "/photos/Petiole/sent.json could not be written: no space left on device"},
	} {
		if got := stopWords(testCase.err, origin); got != testCase.want {
			t.Errorf("stopWords(%v) = %q, want %q", testCase.err, got, testCase.want)
		}
	}
}
