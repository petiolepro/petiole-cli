package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testClient(server *httptest.Server) (*Client, *[]time.Duration) {
	var waits []time.Duration
	return &Client{
		BaseURL:   server.URL,
		Key:       "ptl_live_secret",
		UserAgent: "petiole-cli/test",
		Sleep:     func(wait time.Duration) { waits = append(waits, wait) },
	}, &waits
}

func TestWorkflowsReadsEveryPageWithTheKey(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/workflows" || r.Method != http.MethodGet {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer ptl_live_secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "petiole-cli/test" {
			t.Errorf("User-Agent = %q", got)
		}
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("startingAfter") == "" {
			w.Write([]byte(`{"object":"list","data":[{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"Area of each leaf.","objectTypes":["leaf"],"algorithmVersion":"1.0.0","extra":1}],"hasMore":true}`))
			return
		}
		w.Write([]byte(`{"object":"list","data":[{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"The pad."}],"hasMore":false}`))
	}))
	defer server.Close()
	client, _ := testClient(server)

	workflows, err := client.Workflows(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if len(workflows) != 2 || workflows[0].ID != "leaf_area_v1" || workflows[0].Name != "Leaf area" || workflows[1].ID != "calibration_v1" ||
		len(workflows[0].ObjectTypes) != 1 || workflows[0].ObjectTypes[0] != "leaf" || workflows[0].AlgorithmVersion != "1.0.0" {
		t.Fatalf("workflows = %+v", workflows)
	}
	if len(queries) != 2 || queries[0] != "limit=100" || queries[1] != "limit=100&startingAfter=leaf_area_v1" {
		t.Fatalf("queries = %v", queries)
	}
}

func TestARefusedKeyIsTheAPIsProblem(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"type":"https://docs.petiole.pro/errors/authentication_required","title":"An API key is required.","status":401,"detail":"The key is not one of ours.","code":"authentication_required","requestId":"req_01"}`))
	}))
	defer server.Close()
	client, waits := testClient(server)

	_, err := client.Workflows(context.Background())

	var apiErr *Error
	if !errors.As(err, &apiErr) || !Denied(err) {
		t.Fatalf("error = %v, want the API's 401", err)
	}
	if apiErr.Code != "authentication_required" || apiErr.RequestID != "req_01" || apiErr.Detail != "The key is not one of ours." {
		t.Fatalf("problem = %+v", apiErr)
	}
	if len(*waits) != 0 {
		t.Fatalf("a refused key was tried again after %v", *waits)
	}
}

func TestAnAnswerToWaitIsTriedAgainAfterItsRetryAfter(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		switch calls {
		case 1:
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"title":"Too many requests.","status":429,"code":"rate_limited","requestId":"req_02"}`))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Write([]byte(`{"object":"list","data":[],"hasMore":false}`))
		}
	}))
	defer server.Close()
	client, waits := testClient(server)

	if _, err := client.Workflows(context.Background()); err != nil {
		t.Fatal(err)
	}

	if calls != 3 || len(*waits) != 2 || (*waits)[0] != 3*time.Second || (*waits)[1] != 2*time.Second {
		t.Fatalf("%d calls, waits %v", calls, *waits)
	}
}

func TestItGivesUpAfterFourAttempts(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"title":"Too many requests.","status":429,"code":"rate_limited","requestId":"req_03"}`))
	}))
	defer server.Close()
	client, waits := testClient(server)

	_, err := client.Workflows(context.Background())

	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "rate_limited" || apiErr.RetryAfter != 600*time.Second {
		t.Fatalf("error = %v", err)
	}
	if calls != maxAttempts || len(*waits) != maxAttempts-1 || (*waits)[0] != maxWait {
		t.Fatalf("%d calls, waits %v", calls, *waits)
	}
}

// The API's edge can refuse a request with a page of its own: the status
// is kept, and nothing of the page is taken for the API's words.
func TestAnAnswerThatIsNotTheAPIsKeepsItsStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("<html>error code: 1010</html>"))
	}))
	defer server.Close()
	client, _ := testClient(server)

	_, err := client.Workflows(context.Background())

	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != 403 || apiErr.Code != "" || apiErr.Title != "Forbidden" {
		t.Fatalf("error = %+v", err)
	}
	if got := apiErr.Error(); got != "403: Forbidden" {
		t.Fatalf("Error() = %q", got)
	}
}

func TestASuccessThatIsNotJSONIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("not json"))
	}))
	defer server.Close()
	client, _ := testClient(server)

	if _, err := client.Workflows(context.Background()); err == nil {
		t.Fatal("an answer that is not JSON passed")
	}
}
