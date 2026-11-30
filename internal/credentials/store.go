// Package credentials keeps the API key on this computer: in the system's
// credential store (the macOS Keychain, the Windows Credential Manager,
// the Secret Service on Linux), and where there is none, as on a server
// without a desktop, in a file only the user can read.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
)

const (
	// service names the command line in the system's credential store.
	service = "petiole-cli"
	// EnvKey is the variable a key can be given in, for a script or a CI
	// job; it is used as it is and kept nowhere.
	EnvKey = "PETIOLE_API_KEY"
	// fileName is the file of keys in the configuration directory.
	fileName = "credentials.json"
)

// Source is where a key came from, or went.
type Source string

const (
	SourceEnvironment Source = "environment"
	SourceKeychain    Source = "keychain"
	SourceFile        Source = "file"
)

// Words says where a key is, for a person.
func (s Source) Words() string {
	switch s {
	case SourceEnvironment:
		return "from the " + EnvKey + " variable"
	case SourceKeychain:
		return "kept in the system's credential store"
	default:
		return "kept in a file only you can read"
	}
}

// ErrNoKey: no key is kept for the account, and none is in the
// environment.
var ErrNoKey = errors.New("no API key on this computer")

// Keyring is the system's credential store.
type Keyring interface {
	Get(service, account string) (string, error)
	Set(service, account, secret string) error
	Delete(service, account string) error
}

// system is the real credential store.
type system struct{}

func (system) Get(service, account string) (string, error) { return keyring.Get(service, account) }
func (system) Set(service, account, secret string) error {
	return keyring.Set(service, account, secret)
}
func (system) Delete(service, account string) error { return keyring.Delete(service, account) }

// Store keeps one key an account; the account is the API's host, so a key
// for a mock of the API never replaces the real one.
type Store struct {
	// Account is the API's host, such as api.petiole.pro.
	Account string
	// Dir holds the file of keys; ConfigDir when empty.
	Dir string
	// Ring is the system's credential store; the real one when nil.
	Ring Keyring
	// Getenv reads the environment; os.Getenv when nil.
	Getenv func(string) string
}

// ConfigDir is the command line's own folder in the user's configuration
// directory.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, "petiole"), nil
}

func (s *Store) ring() Keyring {
	if s.Ring != nil {
		return s.Ring
	}

	return system{}
}

func (s *Store) path() (string, error) {
	dir := s.Dir
	if dir == "" {
		var err error
		if dir, err = ConfigDir(); err != nil {
			return "", err
		}
	}

	return filepath.Join(dir, fileName), nil
}

// Get returns the key and where it came from: the environment first, then
// the system's credential store, then the file. ErrNoKey when there is
// none.
func (s *Store) Get() (string, Source, error) {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if key := getenv(EnvKey); key != "" {
		return key, SourceEnvironment, nil
	}
	// A store that cannot be reached is not an error here: the file may
	// hold the key, as on a computer without one.
	if key, err := s.ring().Get(service, s.Account); err == nil && key != "" {
		return key, SourceKeychain, nil
	}
	keys, err := s.readFile()
	if err != nil {
		return "", "", err
	}
	if key := keys[s.Account]; key != "" {
		return key, SourceFile, nil
	}

	return "", "", ErrNoKey
}

// Set keeps the key: in the system's credential store, and in the file
// only when that store cannot take it. A key in the other place is
// removed, so one key is kept and not two.
func (s *Store) Set(key string) (Source, error) {
	if err := s.ring().Set(service, s.Account, key); err == nil {
		if err := s.setFile(""); err != nil {
			return SourceKeychain, fmt.Errorf("the key is in the system's credential store, and an older one could not be removed from the file: %w", err)
		}
		return SourceKeychain, nil
	}
	if err := s.setFile(key); err != nil {
		return "", err
	}

	return SourceFile, nil
}

// Delete removes the key from both places, and reports whether one was
// there.
func (s *Store) Delete() (bool, error) {
	removed := false
	switch err := s.ring().Delete(service, s.Account); {
	case err == nil:
		removed = true
	case errors.Is(err, keyring.ErrNotFound):
	default:
		// No credential store here: only the file can hold a key.
	}
	keys, err := s.readFile()
	if err != nil {
		return removed, err
	}
	if keys[s.Account] != "" {
		removed = true
	}
	if err := s.setFile(""); err != nil {
		return removed, err
	}

	return removed, nil
}

func (s *Store) readFile() (map[string]string, error) {
	path, err := s.path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var content struct {
		Keys map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(data, &content); err != nil {
		return nil, fmt.Errorf("%s is not the command line's file of keys: %w", path, err)
	}
	if content.Keys == nil {
		content.Keys = map[string]string{}
	}

	return content.Keys, nil
}

// setFile writes the account's key to the file, or removes it when key is
// empty; a file left with no key is deleted. The file is written beside
// itself and moved into place, readable by the user alone from its first
// byte.
func (s *Store) setFile(key string) error {
	path, err := s.path()
	if err != nil {
		return err
	}
	keys, err := s.readFile()
	if err != nil {
		return err
	}
	if key == "" {
		if _, found := keys[s.Account]; !found {
			return nil
		}
		delete(keys, s.Account)
	} else {
		keys[s.Account] = key
	}
	if len(keys) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}

	data, err := json.MarshalIndent(struct {
		Keys map[string]string `json:"keys"`
	}{keys}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), fileName+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(append(data, '\n')); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}

	return os.Rename(temporary.Name(), path)
}
