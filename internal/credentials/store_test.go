package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/zalando/go-keyring"
)

// memoryRing is a credential store in memory; broken, every call fails, as
// on a computer with none.
type memoryRing struct {
	secrets map[string]string
	broken  bool
}

var errNoStore = errors.New("no credential store here")

func (r *memoryRing) Get(service, account string) (string, error) {
	if r.broken {
		return "", errNoStore
	}
	secret, ok := r.secrets[service+"/"+account]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return secret, nil
}

func (r *memoryRing) Set(service, account, secret string) error {
	if r.broken {
		return errNoStore
	}
	r.secrets[service+"/"+account] = secret
	return nil
}

func (r *memoryRing) Delete(service, account string) error {
	if r.broken {
		return errNoStore
	}
	if _, ok := r.secrets[service+"/"+account]; !ok {
		return keyring.ErrNotFound
	}
	delete(r.secrets, service+"/"+account)
	return nil
}

func testStore(t *testing.T, broken bool) (*Store, *memoryRing) {
	t.Helper()
	ring := &memoryRing{secrets: map[string]string{}, broken: broken}
	return &Store{Account: "api.petiole.pro", Dir: t.TempDir(), Ring: ring, Getenv: func(string) string { return "" }}, ring
}

func TestAKeyIsKeptInTheSystemsStoreAndNoFileIsWritten(t *testing.T) {
	store, ring := testStore(t, false)

	source, err := store.Set("ptl_live_secret")
	if err != nil || source != SourceKeychain {
		t.Fatalf("Set = %s, %v", source, err)
	}

	if ring.secrets["petiole-cli/api.petiole.pro"] != "ptl_live_secret" {
		t.Fatalf("the store holds %v", ring.secrets)
	}
	if entries, _ := os.ReadDir(store.Dir); len(entries) != 0 {
		t.Fatalf("files written beside the system's store: %v", entries)
	}
	key, source, err := store.Get()
	if err != nil || key != "ptl_live_secret" || source != SourceKeychain {
		t.Fatalf("Get = %q, %s, %v", key, source, err)
	}
}

func TestWithoutASystemStoreTheKeyGoesToAFileOnlyTheUserReads(t *testing.T) {
	store, _ := testStore(t, true)

	source, err := store.Set("ptl_live_secret")
	if err != nil || source != SourceFile {
		t.Fatalf("Set = %s, %v", source, err)
	}

	path := filepath.Join(store.Dir, "credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows keeps a profile's files to its user by other means.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("the file's mode is %o, want 600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(store.Dir); len(entries) != 1 {
		t.Fatalf("files left: %v", entries)
	}
	key, source, err := store.Get()
	if err != nil || key != "ptl_live_secret" || source != SourceFile {
		t.Fatalf("Get = %q, %s, %v", key, source, err)
	}
}

func TestAKeyInTheEnvironmentIsUsedFirstAndKeptNowhere(t *testing.T) {
	store, ring := testStore(t, false)
	if _, err := store.Set("ptl_live_kept"); err != nil {
		t.Fatal(err)
	}
	store.Getenv = func(name string) string {
		if name == EnvKey {
			return "ptl_live_from_env"
		}
		return ""
	}

	key, source, err := store.Get()

	if err != nil || key != "ptl_live_from_env" || source != SourceEnvironment {
		t.Fatalf("Get = %q, %s, %v", key, source, err)
	}
	if ring.secrets["petiole-cli/api.petiole.pro"] != "ptl_live_kept" {
		t.Fatal("the key kept was replaced by the environment's")
	}
}

func TestNoKeyIsErrNoKey(t *testing.T) {
	for _, broken := range []bool{false, true} {
		store, _ := testStore(t, broken)
		if _, _, err := store.Get(); !errors.Is(err, ErrNoKey) {
			t.Fatalf("broken=%v: Get = %v, want ErrNoKey", broken, err)
		}
	}
}

func TestDeleteRemovesTheKeyFromBothPlaces(t *testing.T) {
	store, ring := testStore(t, true)
	if _, err := store.Set("ptl_live_in_the_file"); err != nil {
		t.Fatal(err)
	}
	// The system's store comes back, as after a desktop session starts.
	ring.broken = false
	if _, err := store.Set("ptl_live_in_the_store"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(store.Dir); len(entries) != 0 {
		t.Fatalf("the file's older key was left beside the store's: %v", entries)
	}

	removed, err := store.Delete()
	if err != nil || !removed {
		t.Fatalf("Delete = %v, %v", removed, err)
	}
	if _, _, err := store.Get(); !errors.Is(err, ErrNoKey) {
		t.Fatalf("a key is left after Delete: %v", err)
	}
	if removed, err := store.Delete(); err != nil || removed {
		t.Fatalf("a second Delete = %v, %v", removed, err)
	}
}

func TestAnotherAccountsKeyIsLeftInTheFile(t *testing.T) {
	store, _ := testStore(t, true)
	mock := &Store{Account: "127.0.0.1:4010", Dir: store.Dir, Ring: store.Ring, Getenv: store.Getenv}
	if _, err := store.Set("ptl_live_real"); err != nil {
		t.Fatal(err)
	}
	if _, err := mock.Set("ptl_live_mock"); err != nil {
		t.Fatal(err)
	}

	if _, err := mock.Delete(); err != nil {
		t.Fatal(err)
	}

	if key, _, err := store.Get(); err != nil || key != "ptl_live_real" {
		t.Fatalf("the real account's key after the mock's was removed: %q, %v", key, err)
	}
}

func TestAFileThatIsNotOursIsAnErrorAndIsNotOverwritten(t *testing.T) {
	store, _ := testStore(t, true)
	path := filepath.Join(store.Dir, "credentials.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Set("ptl_live_secret"); err == nil {
		t.Fatal("a broken file was overwritten")
	}
	if data, _ := os.ReadFile(path); string(data) != "not json" {
		t.Fatalf("the file now holds %q", data)
	}
}
