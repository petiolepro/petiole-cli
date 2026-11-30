package run

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
)

func TestTheIdempotencyKeyIsThePhotosAttempt(t *testing.T) {
	key := IdempotencyKey("plot 1/a.jpg", "abc", 1)

	if key != IdempotencyKey("plot 1/a.jpg", "abc", 1) || len(key) > 255 || len(key) < 40 {
		t.Fatalf("key = %q", key)
	}
	for _, other := range []string{IdempotencyKey("plot 1/a.jpg", "abc", 2), IdempotencyKey("plot 1/a.jpg", "abd", 1), IdempotencyKey("plot 2/a.jpg", "abc", 1)} {
		if other == key {
			t.Fatalf("another attempt, digest or path has the same key %q", key)
		}
	}
}

func fastOptions() Options {
	options := Defaults("leaf_area_v1")
	options.Poll = time.Millisecond
	options.Lag = 10 * time.Millisecond
	options.Lost = time.Second
	return options
}

func planOf(t *testing.T, names ...string) (*folder.Record, folder.Plan) {
	t.Helper()
	root := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(root, name), []byte("\xff\xd8\xff"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check, err := folder.Scan(root, folder.Takes{Workflow: "leaf_area_v1", Types: []string{"image/jpeg"}, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	record, err := folder.LoadRecord(root)
	if err != nil {
		t.Fatal(err)
	}

	return record, record.Plan(check, false)
}

// A photo the network will not carry is tried a few times, and is then
// not sent: nothing is recorded of it, so the next run sends it with the
// same key.
func TestAPhotoTheNetworkWillNotCarryIsTriedThenLeft(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	record, plan := planOf(t, "a.jpg", "b.jpg")
	var events []Event
	sending := 0

	result := Run(context.Background(), &api.Client{BaseURL: server.URL, Key: "k"}, record, plan, fastOptions(), func(event Event) {
		if event.Kind == Sending {
			sending++
			return
		}
		events = append(events, event)
	})

	if result.Sent != 0 || len(result.NotSent) != 2 || result.Err != nil || len(events) != 2 || events[0].Kind != NotSent || sending != 6 {
		t.Fatalf("result = %+v, events %+v", result, events)
	}
	if len(record.Photos) != 0 {
		t.Fatalf("a photo that was not sent is recorded: %+v", record.Photos)
	}
}

// An API that stops answering while analyses run ends the run, and the
// analyses are left to the next.
func TestAnAPIThatStopsAnsweringEndsTheRun(t *testing.T) {
	accepted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"id":"ana_1","workflow":"leaf_area_v1","status":"queued","createdAt":"2026-11-30T15:00:00Z"}`))
			accepted <- struct{}{}
			return
		}
		// Hijacked and closed: no answer at all.
		connection, _, _ := w.(http.Hijacker).Hijack()
		connection.Close()
	}))
	defer server.Close()
	record, plan := planOf(t, "a.jpg")
	options := fastOptions()
	options.Lost = 50 * time.Millisecond

	result := Run(context.Background(), &api.Client{BaseURL: server.URL, Key: "k"}, record, plan, options, nil)

	if !errors.Is(result.Err, ErrLost) || result.Sent != 1 || len(result.Running) != 1 || result.Running[0] != "a.jpg" {
		t.Fatalf("result = %+v", result)
	}
	if entry := record.Photos["a.jpg"]; entry == nil || !entry.Running() {
		t.Fatalf("the running analysis is not recorded: %+v", entry)
	}
}
