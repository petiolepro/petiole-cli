package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI is the API's analyses as far as the command uses them: it takes
// photos, runs each through a few statuses as it is read, and keeps the
// daily quota, the cap on analyses at once and the Idempotency-Key. How a
// photo ends is in its bytes: "cancel" ends it cancelled, "fail" failed,
// "refuse" is refused when sent; any other succeeds.
type fakeAPI struct {
	t      *testing.T
	server *httptest.Server
	key    string

	mu sync.Mutex
	// analyses by id, which sort by when they were made.
	analyses map[string]*fakeAnalysis
	byKey    map[string]fakeSent
	next     int
	// posts counts every POST, accepted or not.
	posts int
	// cap is the organisation's analyses at once; others are those of its
	// other keys and users, which count against it.
	cap    int
	others int
	// quota is the analyses the organisation may make today, and used
	// those it has made.
	quota int
	used  int
	// steps is how often an analysis is read before it ends; while
	// paused, none moves on.
	steps      int
	paused     bool
	maxRunning int
	// noList answers the list with 404, as an API without it.
	noList bool
	// withoutLeafArea lists calibration_v1 alone.
	withoutLeafArea bool
	// outcomes end the photos they name as they say, in place of their
	// bytes; results counts the results read.
	outcomes map[string]fakeOutcome
	results  int
	// pauseAfter, when not 0, pauses the analyses once that many have
	// ended.
	pauseAfter int
}

// fakeOutcome is how an analysis of a photo ends, and what it measured.
type fakeOutcome struct {
	Status  string            `json:"status"`
	Code    string            `json:"code"`
	Reason  string            `json:"reason"`
	Objects []json.RawMessage `json:"objects"`
}

// aLeaf is the leaf of a photo with no outcome of its own: a square in
// the middle of it, of 10 cm2.
var aLeaf = json.RawMessage(`{"objectType":"leaf","objectTypeVersion":2,"objectId":"leaf_1","properties":{"area_cm2":10,"perimeter_cm":12.6,"confidence":0.9,` +
	`"bbox":{"x":0.4,"y":0.4,"width":0.2,"height":0.2},"polygons":[[{"x":0.4,"y":0.4},{"x":0.6,"y":0.4},{"x":0.6,"y":0.6},{"x":0.4,"y":0.6}]]}}`)

type fakeAnalysis struct {
	id, file, ends string
	status, code   string
	reason         string
	objects        []json.RawMessage
	final          bool
	left           int
	createdAt      string
}

type fakeSent struct {
	id, fingerprint string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, key: testKey, analyses: map[string]*fakeAnalysis{}, byKey: map[string]fakeSent{}, cap: 10, quota: 500, steps: 2}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeAPI) problem(w http.ResponseWriter, status int, code, detail string, header ...string) {
	for i := 0; i+1 < len(header); i += 2 {
		w.Header().Set(header[i], header[i+1])
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"title": http.StatusText(status), "status": status, "code": code, "detail": detail, "requestId": "req_fake"})
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		f.problem(w, http.StatusUnauthorized, "invalid_api_key", "The key is not one of ours.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/workflows":
		leafArea := `,{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":1048576,"requiresCalibrationPad":true}}`
		if f.withoutLeafArea {
			leafArea = ""
		}
		w.Write([]byte(`{"object":"list","data":[` +
			`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1000,"requiresCalibrationPad":true}}` +
			leafArea + `],"hasMore":false}`))
	case r.Method == http.MethodGet && r.URL.Path == "/v1/usage":
		day := time.Now().UTC().Format(time.DateOnly)
		if r.URL.Query().Get("from") != day || r.URL.Query().Get("to") != day {
			f.t.Errorf("usage asked for %s", r.URL.RawQuery)
		}
		fmt.Fprintf(w, `{"object":"usage","from":%q,"to":%q,"days":[{"date":%q,"workflow":"leaf_area_v1","succeeded":%d,"cancelled":0,"failed":0}],"predictions":[]}`, day, day, day, f.used)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/analyses":
		f.create(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/analyses":
		if f.noList {
			f.problem(w, http.StatusNotFound, "not_found", "No list here.")
			return
		}
		f.list(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/analyses/") && strings.HasSuffix(r.URL.Path, "/result"):
		analysis := f.analyses[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/analyses/"), "/result")]
		if analysis == nil {
			f.problem(w, http.StatusNotFound, "not_found", "No such result.")
			return
		}
		f.results++
		body := map[string]any{"id": analysis.id, "object": "analysis_result", "status": analysis.status, "code": nil, "reason": nil, "result": nil, "artifacts": nil}
		if !analysis.final {
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(body)
			return
		}
		if analysis.code != "" {
			body["code"], body["reason"] = analysis.code, analysis.reason
		}
		if analysis.status == "succeeded" {
			body["result"] = map[string]any{"payloadKind": "object_list", "payloadVersion": 1, "jobId": analysis.id, "processorKey": "leaf_area",
				"algorithmVersion": "1.0.0", "objectTypesRegistryVersion": 1, "objects": analysis.objects}
			body["artifacts"] = map[string]any{}
		}
		json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/analyses/"):
		analysis := f.analyses[strings.TrimPrefix(r.URL.Path, "/v1/analyses/")]
		if analysis == nil {
			f.problem(w, http.StatusNotFound, "not_found", "No such analysis.")
			return
		}
		f.read(analysis)
		json.NewEncoder(w).Encode(f.view(analysis))
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAPI) create(w http.ResponseWriter, r *http.Request) {
	f.posts++
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		f.problem(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	file, _, err := r.FormFile("image")
	if err != nil || r.FormValue("workflow") != Workflow {
		f.problem(w, http.StatusBadRequest, "invalid_request", "image and workflow are required")
		return
	}
	data, _ := io.ReadAll(file)
	var metadata struct{ File string }
	json.Unmarshal([]byte(r.FormValue("metadata")), &metadata)
	sum := sha256.Sum256(data)
	fingerprint := r.FormValue("workflow") + r.FormValue("metadata") + hex.EncodeToString(sum[:])

	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		f.t.Errorf("a photo was sent without an Idempotency-Key")
	}
	if sent, ok := f.byKey[key]; ok {
		if sent.fingerprint != fingerprint {
			f.problem(w, http.StatusConflict, "idempotency_key_mismatch", "Another request was made with this key.")
			return
		}
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(f.created(f.analyses[sent.id]))
		return
	}
	if !bytes.HasPrefix(data, []byte("\xff\xd8\xff")) && !bytes.HasPrefix(data, []byte("\x89PNG")) || bytes.Contains(data, []byte("refuse")) {
		f.problem(w, http.StatusUnprocessableEntity, "image_type_not_allowed", "The image is of no type the API knows, and leaf_area_v1 takes image/jpeg, image/png.")
		return
	}
	if f.used >= f.quota {
		f.problem(w, http.StatusTooManyRequests, "quota_exceeded", "The organisation has made its analyses of today, UTC.", "Retry-After", "3600")
		return
	}
	if f.running()+f.others >= f.cap {
		f.problem(w, http.StatusTooManyRequests, "concurrency_limit_exceeded", "The organisation has analyses running, its limit.", "Retry-After", "1")
		return
	}

	f.next++
	analysis := &fakeAnalysis{
		id:        fmt.Sprintf("ana_%026d", f.next),
		file:      metadata.File,
		ends:      "succeeded",
		status:    "queued",
		left:      f.steps,
		createdAt: time.Now().UTC().Format(time.RFC3339),
	}
	switch outcome, ok := f.outcomes[metadata.File]; {
	case ok:
		analysis.ends, analysis.code, analysis.reason, analysis.objects = outcome.Status, outcome.Code, outcome.Reason, outcome.Objects
	case bytes.Contains(data, []byte("cancel")):
		analysis.ends, analysis.code, analysis.reason = "cancelled", "no_markers", "Why: no_markers."
	case bytes.Contains(data, []byte("fail")):
		analysis.ends, analysis.code, analysis.reason = "failed", "model_unavailable", "Why: model_unavailable."
	default:
		analysis.objects = []json.RawMessage{aLeaf}
	}
	f.analyses[analysis.id] = analysis
	f.byKey[key] = fakeSent{id: analysis.id, fingerprint: fingerprint}
	f.used++
	f.maxRunning = max(f.maxRunning, f.running()+f.others)
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(f.created(analysis))
}

func (f *fakeAPI) created(a *fakeAnalysis) map[string]any {
	return map[string]any{"id": a.id, "object": "analysis", "workflow": Workflow, "status": "queued", "createdAt": a.createdAt,
		"links": map[string]string{"self": "/v1/analyses/" + a.id, "result": "/v1/analyses/" + a.id + "/result"}}
}

// read moves an analysis on, as time does.
func (f *fakeAPI) read(a *fakeAnalysis) {
	if a.final || f.paused {
		return
	}
	a.left--
	a.status = "running"
	if a.left <= 0 {
		a.status, a.final = a.ends, true
		if f.pauseAfter > 0 && f.ended() >= f.pauseAfter {
			f.paused = true
		}
	}
}

func (f *fakeAPI) view(a *fakeAnalysis) map[string]any {
	view := map[string]any{"id": a.id, "object": "analysis", "workflow": Workflow, "status": a.status, "final": a.final,
		"code": nil, "reason": nil, "queuedAt": a.createdAt, "startedAt": nil, "finishedAt": nil, "metadata": map[string]string{"file": a.file}}
	if a.status != "queued" {
		view["startedAt"] = a.createdAt
	}
	if a.final {
		view["finishedAt"] = a.createdAt
		if a.code != "" {
			view["code"], view["reason"] = a.code, a.reason
		}
	}

	return view
}

func (f *fakeAPI) list(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("workflow") != Workflow {
		f.t.Errorf("the list was asked for %s", r.URL.RawQuery)
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	after := r.URL.Query().Get("startingAfter")
	ids := make([]string, 0, len(f.analyses))
	for id := range f.analyses {
		if after == "" || id < after {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	data := []map[string]any{}
	for _, id := range ids {
		f.read(f.analyses[id])
		data = append(data, f.view(f.analyses[id]))
	}
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "hasMore": more})
}

func (f *fakeAPI) ended() int {
	ended := 0
	for _, a := range f.analyses {
		if a.final {
			ended++
		}
	}

	return ended
}

func (f *fakeAPI) running() int {
	running := 0
	for _, a := range f.analyses {
		if !a.final {
			running++
		}
	}

	return running
}

// madeFor counts the analyses made of each file.
func (f *fakeAPI) madeFor() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	made := map[string]int{}
	for _, a := range f.analyses {
		made[a.file]++
	}

	return made
}

func (f *fakeAPI) do(change func(*fakeAPI)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}
