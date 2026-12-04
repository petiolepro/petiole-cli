package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/petiolepro/petiole-cli/internal/cli"
	"github.com/petiolepro/petiole-cli/internal/credentials"
)

const (
	// asCommand makes the test binary run as the command itself.
	asCommand = "PETIOLE_TEST_AS_COMMAND"
	// systemStore asks for the test that writes to this computer's own
	// credential store, and names where the key should go: "keychain",
	// or "file" where there is no store.
	systemStore = "PETIOLE_TEST_SYSTEM_STORE"
	// service is the command's name in the system's credential store;
	// changing it would lose every key already kept.
	service = "petiole-cli"

	e2eKey = "ptl_live_EndToEndTestKeyOfNoAccount000000Ab12"
)

func TestMain(m *testing.M) {
	if os.Getenv(asCommand) == "1" {
		main()
	}
	os.Exit(m.Run())
}

// result is what one run of the command printed, and its exit code.
type result struct {
	stdout, stderr string
	code           int
}

// petiole runs the command as a person does: the binary, with this
// process's environment and stdin as its standard input.
func petiole(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(self, args...)
	command.Env = append(os.Environ(), asCommand+"=1")
	command.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := command.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatalf("petiole %s: %v", strings.Join(args, " "), err)
	}

	return result{stdout.String(), stderr.String(), command.ProcessState.ExitCode()}
}

// TestLoginStatusLogoutWithTheSystemsCredentialStore is the ticket's
// "done when": `petiole login`, then `petiole status` names what the key
// may use. It runs the binary against a mock of the API on this computer,
// with the system's own credential store: the Keychain on macOS, the
// Credential Manager on Windows, the Secret Service on Linux, or the file
// where there is none. The key is kept under the mock's address, never
// production's, and removed at the end.
func TestLoginStatusLogoutWithTheSystemsCredentialStore(t *testing.T) {
	want := credentials.Source(os.Getenv(systemStore))
	switch want {
	case "":
		t.Skip("it writes to this computer's credential store: set " + systemStore + "=keychain, or =file where there is none, to run it")
	case credentials.SourceKeychain, credentials.SourceFile:
	default:
		t.Fatalf("%s is %q, which is neither keychain nor file", systemStore, want)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		// The API's edge refuses a client that does not name itself.
		case !strings.HasPrefix(r.UserAgent(), "petiole-cli/"):
			w.WriteHeader(http.StatusForbidden)
		case r.Method != http.MethodGet || r.URL.Path != "/v1/workflows":
			w.WriteHeader(http.StatusNotFound)
		case r.Header.Get("Authorization") != "Bearer "+e2eKey:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"title":"An API key is required.","status":401,"code":"authentication_required"}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"object":"list","data":[{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d"}],"hasMore":false}`))
		}
	}))
	defer server.Close()
	account := strings.TrimPrefix(server.URL, "http://")

	// The file of keys goes to a folder of the test's own, and so do the
	// workflows seen, but on macOS, where both are under $HOME, which the
	// Keychain also depends on.
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", t.TempDir())
		t.Setenv("LocalAppData", t.TempDir())
	case "darwin":
	default:
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
	}
	t.Setenv(credentials.EnvKey, "")
	t.Setenv(cli.EnvAPI, server.URL)
	config, err := credentials.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(config, "credentials.json")
	t.Cleanup(func() {
		(&credentials.Store{Account: account}).Delete()
	})

	masked := cli.Mask(e2eKey)
	where := want.Words()

	login := petiole(t, e2eKey+"\n", "login", "--with-key")
	if login.code != cli.ExitOK {
		t.Fatalf("login: exit %d\n%s%s", login.code, login.stdout, login.stderr)
	}
	for _, line := range []string{"Signed in with " + masked + ", " + where + ".", "This key may use 1 workflow:", "  leaf_area_v1"} {
		if !strings.Contains(login.stdout, line) {
			t.Errorf("login's output lacks %q:\n%s", line, login.stdout)
		}
	}
	if strings.Contains(login.stdout+login.stderr, e2eKey) {
		t.Errorf("login shows the key:\n%s%s", login.stdout, login.stderr)
	}

	// The key is where the command says, as the system itself has it.
	switch want {
	case credentials.SourceKeychain:
		if kept, err := keyring.Get(service, account); err != nil || kept != e2eKey {
			t.Errorf("the system's credential store has %q, %v", kept, err)
		}
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a file of keys as well as the store: %v", err)
		}
	case credentials.SourceFile:
		info, err := os.Stat(file)
		if err != nil {
			t.Fatalf("no file of keys: %v", err)
		}
		// Windows has no such mode: the file is in the user's own AppData.
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("the file of keys is %v, not readable by the user alone", info.Mode().Perm())
		}
		data, _ := os.ReadFile(file)
		var content struct{ Keys map[string]string }
		if err := json.Unmarshal(data, &content); err != nil || content.Keys[account] != e2eKey {
			t.Errorf("the file of keys is not what was kept: %v", err)
		}
	}

	status := petiole(t, "", "status")
	if status.code != cli.ExitOK {
		t.Fatalf("status: exit %d\n%s%s", status.code, status.stdout, status.stderr)
	}
	for _, line := range []string{"Key        " + masked + ", " + where, "API        " + server.URL, "Workflows  leaf_area_v1  Leaf area"} {
		if !strings.Contains(status.stdout, line) {
			t.Errorf("status's output lacks %q:\n%s", line, status.stdout)
		}
	}

	asJSON := petiole(t, "", "status", "--json")
	var got struct {
		SignedIn  bool
		KeySource string
		Workflows []struct{ ID string }
	}
	if err := json.Unmarshal([]byte(asJSON.stdout), &got); err != nil || asJSON.code != cli.ExitOK {
		t.Fatalf("status --json: exit %d, %v\n%s%s", asJSON.code, err, asJSON.stdout, asJSON.stderr)
	}
	if !got.SignedIn || got.KeySource != string(want) || len(got.Workflows) != 1 || got.Workflows[0].ID != "leaf_area_v1" {
		t.Errorf("status --json = %+v", got)
	}

	logout := petiole(t, "", "logout")
	if logout.code != cli.ExitOK || !strings.Contains(logout.stdout, "Signed out: the key is removed from this computer.") {
		t.Fatalf("logout: exit %d\n%s%s", logout.code, logout.stdout, logout.stderr)
	}
	if want == credentials.SourceKeychain {
		if _, err := keyring.Get(service, account); !errors.Is(err, keyring.ErrNotFound) {
			t.Errorf("after logout, the system's credential store answers %v", err)
		}
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after logout, the file of keys is still there: %v", err)
	}

	after := petiole(t, "", "status")
	if after.code != cli.ExitFailed || !strings.Contains(after.stdout, "Not signed in.") {
		t.Errorf("status after logout: exit %d\n%s%s", after.code, after.stdout, after.stderr)
	}
}
