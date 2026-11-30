package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCreateAnalysisSendsTheImageAsAFormWithItsKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/analyses" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "petiole-cli-abc" {
			t.Errorf("Idempotency-Key = %q", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		if got := r.FormValue("workflow"); got != "leaf_area_v1" {
			t.Errorf("workflow = %q", got)
		}
		var metadata map[string]string
		if err := json.Unmarshal([]byte(r.FormValue("metadata")), &metadata); err != nil || metadata["file"] != `plot 1/IMG "1".jpg` {
			t.Errorf("metadata = %q, %v", r.FormValue("metadata"), err)
		}
		file, header, err := r.FormFile("image")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(file)
		if string(data) != "\xff\xd8\xffimage" || header.Filename != `IMG "1".jpg` || header.Header.Get("Content-Type") != "image/jpeg" {
			t.Errorf("image = %q, %q, %q", data, header.Filename, header.Header.Get("Content-Type"))
		}
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"id":"ana_01JQ8ZC5T4V7B9K2MNPQRSTWXZ","object":"analysis","workflow":"leaf_area_v1","status":"queued","createdAt":"2026-11-30T15:00:00Z","links":{"self":"s","result":"r"}}`))
	}))
	defer server.Close()
	client, _ := testClient(server)

	created, err := client.CreateAnalysis(context.Background(), NewAnalysis{
		Workflow:       "leaf_area_v1",
		Image:          Image{Name: `IMG "1".jpg`, Type: "image/jpeg", Data: []byte("\xff\xd8\xffimage")},
		Metadata:       map[string]string{"file": `plot 1/IMG "1".jpg`},
		IdempotencyKey: "petiole-cli-abc",
	})

	if err != nil || created.ID != "ana_01JQ8ZC5T4V7B9K2MNPQRSTWXZ" || created.Status != "queued" || created.CreatedAt != "2026-11-30T15:00:00Z" {
		t.Fatalf("created = %+v, %v", created, err)
	}
}

// The day's quota and the cap on analyses at once are the run's to
// handle: the client does not wait them out.
func TestTheQuotaAndTheCapAreNotTriedAgain(t *testing.T) {
	for _, code := range []string{"quota_exceeded", "concurrency_limit_exceeded"} {
		t.Run(code, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.Header().Set("Retry-After", "10")
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte(`{"title":"t","status":429,"code":"` + code + `","detail":"d","requestId":"req_1"}`))
			}))
			defer server.Close()
			client, waits := testClient(server)

			_, err := client.CreateAnalysis(context.Background(), NewAnalysis{Workflow: "leaf_area_v1", Image: Image{Name: "a.jpg", Type: "image/jpeg", Data: []byte("x")}})

			var apiErr *Error
			if !errors.As(err, &apiErr) || apiErr.Code != code || apiErr.RetryAfter != 10*time.Second {
				t.Fatalf("error = %v", err)
			}
			if calls != 1 || len(*waits) != 0 {
				t.Fatalf("%d calls, waits %v", calls, *waits)
			}
		})
	}
}

func TestARepeatWhileTheFirstRunsIsTriedAgain(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"title":"t","status":409,"code":"idempotency_key_in_use","requestId":"req_1"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"id":"ana_1","workflow":"leaf_area_v1","status":"queued","createdAt":"2026-11-30T15:00:00Z"}`))
	}))
	defer server.Close()
	client, _ := testClient(server)

	created, err := client.CreateAnalysis(context.Background(), NewAnalysis{Workflow: "leaf_area_v1", Image: Image{Name: "a.jpg", Type: "image/jpeg", Data: []byte("x")}, IdempotencyKey: "k"})

	if err != nil || created.ID != "ana_1" || calls != 2 {
		t.Fatalf("%d calls: %+v, %v", calls, created, err)
	}
}

func TestTheAnalysesAndTheUsageAreAskedForAsTheSpecSays(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/v1/analyses":
			w.Write([]byte(`{"object":"list","data":[{"id":"ana_2","status":"running","final":false,"code":null,"reason":null}],"hasMore":true}`))
		case "/v1/analyses/ana_1":
			w.Write([]byte(`{"id":"ana_1","status":"cancelled","final":true,"code":"no_markers","reason":"No pad.","finishedAt":"2026-11-30T15:01:00Z"}`))
		case "/v1/usage":
			w.Write([]byte(`{"object":"usage","from":"2026-11-30","to":"2026-11-30","days":[{"date":"2026-11-30","workflow":"leaf_area_v1","succeeded":40,"cancelled":2,"failed":1}],"predictions":[]}`))
		}
	}))
	defer server.Close()
	client, _ := testClient(server)
	ctx := context.Background()

	page, err := client.Analyses(ctx, "leaf_area_v1", "ana_3")
	if err != nil || len(page.Analyses) != 1 || page.Analyses[0].ID != "ana_2" || page.Analyses[0].Code != "" || !page.HasMore {
		t.Fatalf("page = %+v, %v", page, err)
	}
	analysis, err := client.Analysis(ctx, "ana_1")
	if err != nil || !analysis.Final || analysis.Code != "no_markers" || analysis.FinishedAt != "2026-11-30T15:01:00Z" {
		t.Fatalf("analysis = %+v, %v", analysis, err)
	}
	usage, err := client.Usage(ctx, "2026-11-30", "2026-11-30")
	if err != nil || len(usage.Days) != 1 || usage.Days[0].Ended() != 43 {
		t.Fatalf("usage = %+v, %v", usage, err)
	}

	want := []string{"/v1/analyses?limit=100&startingAfter=ana_3&workflow=leaf_area_v1", "/v1/analyses/ana_1?", "/v1/usage?from=2026-11-30&to=2026-11-30"}
	if len(requests) != len(want) {
		t.Fatalf("requests = %v", requests)
	}
	for i := range want {
		if requests[i] != want[i] {
			t.Errorf("request %d = %q, want %q", i, requests[i], want[i])
		}
	}
}

func TestAPacerLetsABurstGoThenSpacesTheRest(t *testing.T) {
	pacer := &Pacer{Every: 40 * time.Millisecond, Burst: 3}
	ctx := context.Background()
	start := time.Now()

	for range 3 {
		pacer.Wait(ctx)
	}
	if burst := time.Since(start); burst > 20*time.Millisecond {
		t.Fatalf("a burst of 3 took %v", burst)
	}
	pacer.Wait(ctx)
	pacer.Wait(ctx)
	if spaced := time.Since(start); spaced < 70*time.Millisecond {
		t.Fatalf("two more after the burst took only %v", spaced)
	}

	pacer.Hold(100 * time.Millisecond)
	held := time.Now()
	pacer.Wait(ctx)
	if waited := time.Since(held); waited < 90*time.Millisecond {
		t.Fatalf("a request after a hold of 100 ms waited %v", waited)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	pacer.Hold(time.Hour)
	if err := pacer.Wait(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("a wait whose context ended = %v", err)
	}
}
