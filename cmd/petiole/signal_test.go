//go:build unix

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/cli"
	"github.com/petiolepro/petiole-cli/internal/credentials"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

// A run that is asked to end, as by a system shutting down or a terminal
// that is closed, stops as it does at Ctrl-C: it says so, keeps what was
// sent in the record, and writes the table, where it was cut off without
// a word. The binary itself is run, against a mock of the API on this
// computer whose analysis never ends.
func TestARunAskedToEndStopsAndKeepsWhatWasSent(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		t.Run(signal.String(), func(t *testing.T) {
			sent := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1/workflows":
					w.Write([]byte(`{"object":"list","data":[{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d",` +
						`"inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1048576,"requiresCalibrationPad":true}}],"hasMore":false}`))
				case r.Method == http.MethodGet && r.URL.Path == "/v1/usage":
					w.Write([]byte(`{"object":"usage","days":[]}`))
				case r.Method == http.MethodPost && r.URL.Path == "/v1/analyses":
					w.WriteHeader(http.StatusAccepted)
					w.Write([]byte(`{"id":"ana_01","object":"analysis","workflow":"leaf_area_v1","status":"queued","createdAt":"2026-12-03T10:00:00Z"}`))
					sent <- struct{}{}
				case r.Method == http.MethodGet && r.URL.Path == "/v1/analyses":
					w.Write([]byte(`{"object":"list","data":[{"id":"ana_01","workflow":"leaf_area_v1","status":"queued","final":false}],"hasMore":false}`))
				default:
					// No batches here: the photo goes alone.
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusNotFound)
					w.Write([]byte(`{"title":"Not found.","status":404,"code":"not_found"}`))
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "leaf.jpg"), []byte("\xff\xd8\xff\xe0 a leaf"), 0o644); err != nil {
				t.Fatal(err)
			}

			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(self, "measure", dir)
			command.Env = append(os.Environ(), asCommand+"=1", cli.EnvAPI+"="+server.URL, credentials.EnvKey+"="+e2eKey)
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- command.Wait() }()
			select {
			case <-sent:
			case err := <-ended:
				t.Fatalf("petiole measure ended before it sent the photo: %v\n%s%s", err, stdout.String(), stderr.String())
			case <-time.After(20 * time.Second):
				command.Process.Kill()
				t.Fatalf("petiole measure sent nothing:\n%s%s", stdout.String(), stderr.String())
			}

			// The API's answer is recorded a moment after it is given: the
			// signal comes once it is, so the test is of a run under way
			// and not of a send cut short, which is the next run's to find.
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
				if record, err := folder.LoadRecord(dir, folder.LeafArea); err == nil && record.Photos["leaf.jpg"] != nil {
					break
				}
				if time.Now().After(deadline) {
					command.Process.Kill()
					t.Fatalf("the analysis sent was never recorded:\n%s%s", stdout.String(), stderr.String())
				}
			}

			if err := command.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ended:
			case <-time.After(20 * time.Second):
				command.Process.Kill()
				t.Fatalf("petiole measure went on after %s:\n%s%s", signal, stdout.String(), stderr.String())
			}

			if code := command.ProcessState.ExitCode(); code != cli.ExitAgain {
				t.Errorf("exit %d, want %d: a run stopped by a signal is one to run again", code, cli.ExitAgain)
			}
			for _, line := range []string{"Stopped.", "1 analysis goes on running on the platform: run `petiole measure` again", "results.csv\n           0 photos measured"} {
				if !strings.Contains(stdout.String(), line) {
					t.Errorf("the output lacks %q:\n%s%s", line, stdout.String(), stderr.String())
				}
			}
			record, err := folder.LoadRecord(dir, folder.LeafArea)
			if err != nil || record.Photos["leaf.jpg"] == nil || record.Photos["leaf.jpg"].Analysis != "ana_01" {
				t.Errorf("the analysis sent is not in the record: %+v, %v", record, err)
			}
			if _, err := os.Stat(folder.TablePath(dir, folder.LeafArea)); err != nil {
				t.Errorf("no table was written: %v", err)
			}
		})
	}
}
