package run

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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

// batchServer is an API with one batch, bat_1, of the photos given, that
// takes their uploads and answers the batch's steps as answer says: nil
// leaves a step to its ordinary answer.
func batchServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request) bool) *httptest.Server {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != nil && answer(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/batches":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"bat_1","workflow":"leaf_area_v1","status":"uploading","counts":{"total":1,"pending":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/batches/bat_1/uploads":
			w.Write([]byte(`{"data":[{"customId":"a.jpg","url":"` + server.URL + `/put","headers":{},"received":false}],"hasMore":false}`))
		case r.Method == http.MethodPut:
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("the run asked for %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(server.Close)

	return server
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	w.Write([]byte(`{"title":"t","status":` + strconv.Itoa(status) + `,"code":"` + code + `","detail":"Why."}`))
}

// A batch the API cannot start for a moment is started at the next poll;
// one it cannot start at all ends the run once Lost has passed, where it
// was asked for without end. The batch waits, its photos put, for the
// next run.
func TestABatchTheAPICannotStartEndsTheRun(t *testing.T) {
	starts := 0
	server := batchServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/batches/bat_1/start" {
			return false
		}
		starts++
		problem(w, http.StatusInternalServerError, "internal_error")
		return true
	})
	record, plan := planOf(t, "a.jpg")
	options := fastOptions()
	options.Batches = true
	options.Lost = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	result := Run(ctx, &api.Client{BaseURL: server.URL, Key: "k"}, record, plan, options, nil)

	var apiErr *api.Error
	if ctx.Err() != nil || !errors.As(result.Err, &apiErr) || apiErr.Code != "internal_error" || starts < 2 {
		t.Fatalf("after %d starts, result = %+v", starts, result)
	}
	if batch := record.Batches["bat_1"]; batch == nil || batch.Status != folder.BatchUploading || record.Photos["a.jpg"].Status != folder.StatusUploaded {
		t.Fatalf("the batch is not left to the next run: %+v, %+v", batch, record.Photos["a.jpg"])
	}
}

// An answer that asking again will not change ends the run at once, with
// the API's words.
func TestABatchTheAPIRefusesToStartEndsTheRunAtOnce(t *testing.T) {
	starts := 0
	server := batchServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/batches/bat_1/start" {
			return false
		}
		starts++
		problem(w, http.StatusUnprocessableEntity, "invalid_request")
		return true
	})
	record, plan := planOf(t, "a.jpg")
	options := fastOptions()
	options.Batches = true

	result := Run(context.Background(), &api.Client{BaseURL: server.URL, Key: "k"}, record, plan, options, nil)

	var apiErr *api.Error
	if !errors.As(result.Err, &apiErr) || apiErr.Code != "invalid_request" || starts != 1 {
		t.Fatalf("after %d starts, result = %+v", starts, result)
	}
}

// A batch of the record that the API has not for this key is another
// organisation's: the run ends and says so, whether the batch was still
// taking its photos or had started.
func TestABatchTheAPIHasNotForThisKeyEndsTheRun(t *testing.T) {
	for _, status := range []string{folder.BatchUploading, folder.BatchQueued, folder.BatchRunning} {
		t.Run(status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				problem(w, http.StatusNotFound, "not_found")
			}))
			defer server.Close()
			record, plan := planOf(t, "a.jpg")
			send := plan.Send[0]
			record.Batches["bat_other"] = &folder.BatchRecord{Status: status, Items: 1}
			record.Photos["a.jpg"] = &folder.Entry{SHA256: send.SHA256, Attempt: 1, Batch: "bat_other", Status: folder.StatusUploaded}
			plan = folder.Plan{Batches: []folder.FollowBatch{{ID: "bat_other", Photos: []folder.Send{send}}}}
			options := fastOptions()
			options.Batches = true
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			result := Run(ctx, &api.Client{BaseURL: server.URL, Key: "k"}, record, plan, options, nil)

			var missing *BatchMissingError
			if ctx.Err() != nil || !errors.As(result.Err, &missing) || missing.Batch != "bat_other" || missing.Record != record.Path() {
				t.Fatalf("result = %+v", result)
			}
			// Nothing is forgotten: the key of its organisation follows it.
			if entry := record.Photos["a.jpg"]; entry.Batch != "bat_other" || !entry.Running() || record.Batches["bat_other"].Status != status {
				t.Fatalf("the record changed: %+v, %+v", entry, record.Batches["bat_other"])
			}
		})
	}
}
