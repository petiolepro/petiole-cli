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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/petiolepro/petiole-cli/internal/folder"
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
	// withoutLeafArea lists calibration_v1 alone, and greenness adds
	// leaf_greenness_v1.
	withoutLeafArea bool
	greenness       bool
	// photoCheck lists photo_check_v1, the platform's check of photos, and
	// colourCalibration color_calibration_v1.
	photoCheck        bool
	colourCalibration bool
	// pads is the registry of pads, testdata's.
	pads []byte
	// version is the leaf area's measurement live now; an analysis
	// keeps the one live when it was made, and its result names it.
	version string
	// outcomes end the leaf area's photos they name as they say, in
	// place of their bytes, and outcomesOf any other workflow's;
	// results counts the results read.
	outcomes   map[string]fakeOutcome
	outcomesOf map[string]map[string]fakeOutcome
	results    int
	// registry is the object-types registry, testdata's.
	registry []byte
	// pauseAfter, when not 0, pauses the analyses once that many have
	// ended.
	pauseAfter int
	// noBatches answers batches with 404, as an API without them.
	noBatches bool
	// batchesDown answers batches with 503, as an API that has them and
	// cannot say so for a moment.
	batchesDown bool
	batches     map[string]*fakeBatch
	batchKeys   map[string]fakeSent
	// batchQuota is the batch photos the organisation may start today.
	batchQuota   int
	batchStarted int
	// failPuts are the files whose PUT always fails; puts counts the PUTs
	// taken.
	failPuts map[string]bool
	puts     int
	// holdPutsAt, when not 0, holds every PUT after that many unanswered
	// until its client goes away, as an upload cut short is.
	holdPutsAt int
}

// fakeBatch is a batch: its items, put to and then run, 10 at a time.
type fakeBatch struct {
	id, workflow         string
	status, code, reason string
	createdAt, endedAt   string
	cancelRequestedAt    string
	items                []*fakeItem
}

type fakeItem struct {
	CustomID    string `json:"customId"`
	ContentType string `json:"contentType"`
	SizeBytes   int    `json:"sizeBytes"`
	Metadata    struct {
		File string `json:"file"`
	} `json:"metadata"`
	data     []byte
	analysis *fakeAnalysis
	status   string
	code     string
}

// fakeOutcome is how an analysis of a photo ends, and what it measured.
type fakeOutcome struct {
	Status  string            `json:"status"`
	Code    string            `json:"code"`
	Reason  string            `json:"reason"`
	Objects []json.RawMessage `json:"objects"`
}

// aPhoto is what image_quality_v1 finds of a photo with no outcome of its
// own: a photo that can be measured.
var aPhoto = json.RawMessage(`{"objectType":"photo","objectTypeVersion":1,"objectId":"photo","properties":{"sharpness":640.5,"mean_luminance":0.48,` +
	`"clipped_shadows":0.002,"clipped_highlights":0.01,"megapixels":12.2,"long_side_px":4032,"plant_fraction":0.27,"pad":"found","verdict":"measurable","reasons":[]}}`)

// fakeTakes are the workflows the fake takes analyses of, with the
// objects a photo of each holds when no outcome says otherwise.
var fakeTakes = map[string][]json.RawMessage{
	folder.LeafArea: {aLeaf}, "image_quality_v1": {aPhoto}, "leaf_greenness_v1": {aGreenLeaf},
	"photo_check_v1":       {aCheckedPhoto, aFourColourPad, aColourReference, aReadiness(`["calibration","leaf_area"]`, "ready"), aReadiness(`["leaf_greenness"]`, "ready")},
	"color_calibration_v1": {aWhite, aPadFillingThePhoto},
}

// aWhite is a colour reference that takes a mid grey for the pad's white,
// and aPadFillingThePhoto a pad whose plane is the photo: its middle the
// pad's centre, 160 mm across.
var (
	aWhite = json.RawMessage(`{"objectType":"color_reference","objectTypeVersion":1,"objectId":"color_reference","properties":{"design":"ring-orig-ygdc","model":"white",` +
		`"white_rgb":[0.2158605,0.2158605,0.2158605],"verdict":"usable","reasons":[]}}`)
	aPadFillingThePhoto = json.RawMessage(`{"objectType":"calibration_pad","objectTypeVersion":2,"objectId":"pad","properties":{"design":"ring-orig-ygdc","markers_found":20,` +
		`"scale_px_per_cm":10,"tilt_deg":0,"homography":[160,0,-80,0,-160,80,0,0,1],"verdict":"calibrated","reasons":[]}}`)
)

// aCheckedPhoto, aFourColourPad and aColourReference are what the check
// finds of a photo with no outcome of its own: a sharp photo of the pad
// with four colours, which it can read. The pad names only its family, by
// its markers, as production's does; the colour reference names the pad.
var (
	aCheckedPhoto = json.RawMessage(`{"objectType":"photo","objectTypeVersion":2,"objectId":"photo","properties":{"sharpness":640.5,"mean_luminance":0.48,` +
		`"clipped_shadows":0.002,"clipped_highlights":0.01,"megapixels":12.2,"long_side_px":4032,"plant_fraction":0.27,"pad":"found","verdict":"measurable","reasons":[],"warnings":[]}}`)
	aFourColourPad = json.RawMessage(`{"objectType":"calibration_pad","objectTypeVersion":2,"objectId":"pad","properties":{"design":"ring-orig","dictionary":"DICT_ARUCO_ORIGINAL",` +
		`"markers_found":20,"scale_px_per_cm":61.5,"tilt_deg":4.2,"verdict":"calibrated","reasons":[]}}`)
	aColourReference = json.RawMessage(`{"objectType":"color_reference","objectTypeVersion":1,"objectId":"color_reference","properties":{"design":"ring-orig-ygdc","model":"white_black","verdict":"usable","reasons":[]}}`)
)

// aReadiness is the check's verdict for the workflows named, a JSON list,
// with the reasons given.
func aReadiness(workflows, verdict string, reasons ...string) json.RawMessage {
	list, _ := json.Marshal(append([]string{}, reasons...))
	return json.RawMessage(`{"objectType":"readiness","objectTypeVersion":1,"objectId":"readiness","properties":{"workflows":` + workflows +
		`,"verdict":"` + verdict + `","reasons":` + string(list) + `,"warnings":[]}}`)
}

// aLeaf is the leaf of a photo with no outcome of its own: a square in
// the middle of it, of 10 cm2.
var aLeaf = json.RawMessage(`{"objectType":"leaf","objectTypeVersion":2,"objectId":"leaf_1","properties":{"area_cm2":10,"perimeter_cm":12.6,"confidence":0.9,` +
	`"bbox":{"x":0.4,"y":0.4,"width":0.2,"height":0.2},"polygons":[[{"x":0.4,"y":0.4},{"x":0.6,"y":0.4},{"x":0.6,"y":0.6},{"x":0.4,"y":0.6}]]}}`)

// aGreenLeaf is a leaf of the greenness, version 3, its colours corrected.
var aGreenLeaf = json.RawMessage(`{"objectType":"leaf","objectTypeVersion":3,"objectId":"leaf_1","properties":{"area_cm2":10,"perimeter_cm":12.6,"confidence":0.9,` +
	`"dgci":0.5,"color_correction":"white_black"}}`)

type fakeAnalysis struct {
	id, file, ends string
	workflow       string
	status, code   string
	reason         string
	objects        []json.RawMessage
	// batch is the batch it runs in; "" for one sent alone.
	batch     string
	final     bool
	left      int
	createdAt string
	// version is the measurement's live when it was made.
	version string
}

type fakeSent struct {
	id, fingerprint string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, key: testKey, analyses: map[string]*fakeAnalysis{}, byKey: map[string]fakeSent{}, cap: 10, quota: 500, steps: 2, version: "1.0.0",
		batches: map[string]*fakeBatch{}, batchKeys: map[string]fakeSent{}, batchQuota: 5000}
	// Read before a test moves to a folder of its own.
	registry, err := os.ReadFile(filepath.Join("testdata", "object-types.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.registry = registry
	if f.pads, err = os.ReadFile(filepath.Join("testdata", "pads.json")); err != nil {
		t.Fatal(err)
	}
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
	if strings.HasPrefix(r.URL.Path, "/upload/") {
		f.upload(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/batches") {
		if f.noBatches {
			f.problem(w, http.StatusNotFound, "not_found", "No batches here.")
			return
		}
		if f.batchesDown {
			f.problem(w, http.StatusServiceUnavailable, "service_unavailable", "Try again in a moment.")
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.key {
			f.problem(w, http.StatusUnauthorized, "invalid_api_key", "The key is not one of ours.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		f.batch(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		f.problem(w, http.StatusUnauthorized, "invalid_api_key", "The key is not one of ours.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/workflows":
		leafArea := `,{"id":"leaf_area_v1","object":"workflow","name":"Leaf area","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":1048576,"requiresCalibrationPad":true},"objectTypes":["leaf"],"algorithmVersion":"` + f.version + `"}`
		if f.withoutLeafArea {
			leafArea = ""
		}
		if f.greenness {
			leafArea += `,{"id":"leaf_greenness_v1","object":"workflow","name":"Leaf greenness","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":1048576,"requiresCalibrationPad":true,` +
				`"pad":{"designs":["ring-orig-gd","ring-orig-ygdc","ring-4x4-olbm","ring-4x4-kpnw"],"needs":["scale","color"]}},"objectTypes":["leaf","color_reference"],"algorithmVersion":"` + f.version + `"}`
		}
		if f.colourCalibration {
			leafArea += `,{"id":"color_calibration_v1","object":"workflow","name":"Colour calibration","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":20971520,"requiresCalibrationPad":true},` +
				`"objectTypes":["color_reference","calibration_pad"],"algorithmVersion":"1.0.0"}`
		}
		if f.photoCheck {
			leafArea += `,{"id":"photo_check_v1","object":"workflow","name":"Photo check","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":20971520,"requiresCalibrationPad":false},` +
				`"objectTypes":["photo","calibration_pad","color_reference","readiness"],"algorithmVersion":"1.0.0"}`
		}
		w.Write([]byte(`{"object":"list","data":[` +
			`{"id":"calibration_v1","object":"workflow","name":"Calibration","description":"d","inputs":{"mimeTypes":["image/jpeg"],"maxSizeBytes":1000,"requiresCalibrationPad":true},"objectTypes":["calibration_pad"],"algorithmVersion":"1.0.0"},` +
			`{"id":"image_quality_v1","object":"workflow","name":"Image quality","description":"d","inputs":{"mimeTypes":["image/jpeg","image/png"],"maxSizeBytes":1048576,"requiresCalibrationPad":false},"objectTypes":["photo"],"algorithmVersion":"1.0.0"}` +
			leafArea + `],"hasMore":false}`))
	case r.Method == http.MethodGet && r.URL.Path == "/v1/object-types":
		w.Write(f.registry)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/pads":
		w.Write(f.pads)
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
				"algorithmVersion": analysis.version, "objectTypesRegistryVersion": 1, "objects": analysis.objects}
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
	if _, takes := fakeTakes[r.FormValue("workflow")]; err != nil || !takes {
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
		workflow:  r.FormValue("workflow"),
		status:    "queued",
		left:      f.steps,
		createdAt: time.Now().UTC().Format(time.RFC3339),
		version:   f.version,
	}
	f.ending(analysis, data)
	f.analyses[analysis.id] = analysis
	f.byKey[key] = fakeSent{id: analysis.id, fingerprint: fingerprint}
	f.used++
	f.maxRunning = max(f.maxRunning, f.running()+f.others)
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(f.created(analysis))
}

// ending sets how an analysis ends: as the outcomes of its workflow say
// for its file, else as its bytes say; a photo that succeeds holds its
// workflow's object.
func (f *fakeAPI) ending(a *fakeAnalysis, data []byte) {
	outcomes := f.outcomes
	if a.workflow != folder.LeafArea {
		outcomes = f.outcomesOf[a.workflow]
	}
	a.ends = "succeeded"
	switch outcome, ok := outcomes[a.file]; {
	case ok:
		a.ends, a.code, a.reason, a.objects = outcome.Status, outcome.Code, outcome.Reason, outcome.Objects
	case bytes.Contains(data, []byte("cancel")):
		a.ends, a.code, a.reason = "cancelled", "no_markers", "Why: no_markers."
	case bytes.Contains(data, []byte("fail")):
		a.ends, a.code, a.reason = "failed", "model_unavailable", "Why: model_unavailable."
	default:
		a.objects = fakeTakes[a.workflow]
	}
}

func (f *fakeAPI) created(a *fakeAnalysis) map[string]any {
	return map[string]any{"id": a.id, "object": "analysis", "workflow": a.workflow, "status": "queued", "createdAt": a.createdAt,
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
	view := map[string]any{"id": a.id, "object": "analysis", "workflow": a.workflow, "status": a.status, "final": a.final,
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
	workflow := r.URL.Query().Get("workflow")
	if _, takes := fakeTakes[workflow]; !takes {
		f.t.Errorf("the list was asked for %s", r.URL.RawQuery)
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	after := r.URL.Query().Get("startingAfter")
	ids := make([]string, 0, len(f.analyses))
	for id, a := range f.analyses {
		if a.workflow == workflow && (after == "" || id < after) {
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

// batch answers the batches' operations.
func (f *fakeAPI) batch(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/batches"), "/")
	id, what := "", ""
	if len(parts) > 1 {
		id = parts[1]
	}
	if len(parts) > 2 {
		what = parts[2]
	}
	b := f.batches[id]
	switch {
	case r.Method == http.MethodGet && id == "":
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{}, "hasMore": false})
	case r.Method == http.MethodPost && id == "":
		f.makeBatch(w, r)
	case b == nil:
		f.problem(w, http.StatusNotFound, "not_found", "No such batch.")
	case r.Method == http.MethodGet && what == "":
		f.runBatch(b)
		json.NewEncoder(w).Encode(f.batchView(b))
	case r.Method == http.MethodGet && what == "uploads" && b.status != "uploading":
		f.problem(w, http.StatusConflict, "batch_not_uploading", "The batch has started: its photos are taken.")
	case r.Method == http.MethodGet && what == "uploads":
		data := []any{}
		for i, item := range b.items {
			data = append(data, map[string]any{"customId": item.CustomID, "uploadId": fmt.Sprintf("upl_%026d", i), "url": fmt.Sprintf("%s/upload/%s/%d", f.server.URL, b.id, i),
				"headers": map[string]string{"Content-Type": item.ContentType}, "expiresAt": "2026-12-01T00:00:00Z", "received": item.data != nil})
		}
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "hasMore": false})
	case r.Method == http.MethodPost && what == "start":
		f.startBatch(w, b)
	case r.Method == http.MethodPost && what == "cancel":
		f.cancelBatch(b)
		json.NewEncoder(w).Encode(f.batchView(b))
	case r.Method == http.MethodGet && what == "items":
		data := []any{}
		for i, item := range b.items {
			view := map[string]any{"customId": item.CustomID, "analysisId": fmt.Sprintf("ana_9%025d", i), "status": item.status, "code": nil, "metadata": item.Metadata}
			if item.analysis != nil {
				view["analysisId"], view["status"] = item.analysis.id, item.analysis.status
				if item.analysis.final && item.analysis.code != "" {
					view["code"] = item.analysis.code
				}
			} else if item.code != "" {
				view["code"] = item.code
			}
			data = append(data, view)
		}
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "hasMore": false})
	default:
		f.problem(w, http.StatusNotFound, "not_found", "No such operation.")
	}
}

func (f *fakeAPI) makeBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Workflow string      `json:"workflow"`
		Items    []*fakeItem `json:"items"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	if _, takes := fakeTakes[body.Workflow]; err != nil || !takes || len(body.Items) == 0 || len(body.Items) > 1000 {
		f.problem(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("a batch is a workflow and 1 to 1000 items: %v", err))
		return
	}
	seen := map[string]bool{}
	for _, item := range body.Items {
		if n := utf8.RuneCountInString(item.CustomID); n == 0 || n > 128 || seen[item.CustomID] {
			f.problem(w, http.StatusBadRequest, "invalid_request", "a customId is 1 to 128 characters, unique in the batch: "+item.CustomID)
			return
		}
		seen[item.CustomID] = true
	}
	// A key used again answers the batch it made, if the request is the
	// same; another request with it is refused, as the API refuses it.
	fingerprint := body.Workflow
	for _, item := range body.Items {
		fingerprint += "\n" + item.CustomID
	}
	key := r.Header.Get("Idempotency-Key")
	if sent, ok := f.batchKeys[key]; ok && key != "" {
		if sent.fingerprint != fingerprint {
			f.problem(w, http.StatusConflict, "idempotency_key_mismatch", "Another request was made with this key.")
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(f.batchView(f.batches[sent.id]))
		return
	}
	open := 0
	for _, b := range f.batches {
		if b.status != "ended" && b.status != "cancelled" {
			open++
		}
	}
	if open >= 5 {
		f.problem(w, http.StatusTooManyRequests, "concurrency_limit_exceeded", "The organisation has 5 batches open.", "Retry-After", "1")
		return
	}
	f.next++
	b := &fakeBatch{id: fmt.Sprintf("bat_%026d", f.next), workflow: body.Workflow, status: "uploading", createdAt: time.Now().UTC().Format(time.RFC3339), items: body.Items}
	for _, item := range b.items {
		item.status = "pending"
	}
	f.batches[b.id] = b
	f.batchKeys[key] = fakeSent{id: b.id, fingerprint: fingerprint}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(f.batchView(b))
}

// upload takes a photo PUT to a batch's signed URL, which must carry no
// key: the URL is the storage's.
func (f *fakeAPI) upload(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		f.t.Errorf("a photo was put to its upload with the key")
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/upload/"), "/")
	b := f.batches[parts[0]]
	index, _ := strconv.Atoi(parts[len(parts)-1])
	if b == nil || r.Method != http.MethodPut || index >= len(b.items) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	item := b.items[index]
	data, _ := io.ReadAll(r.Body)
	// Held after its body is read: only then does the server notice the
	// client going away.
	if f.holdPutsAt > 0 && f.puts >= f.holdPutsAt {
		f.mu.Unlock()
		<-r.Context().Done()
		f.mu.Lock()
		return
	}
	if f.failPuts[item.CustomID] {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get("Content-Type") != item.ContentType || len(data) != item.SizeBytes {
		f.t.Errorf("%s was put as %s, %d bytes, not %s, %d", item.CustomID, r.Header.Get("Content-Type"), len(data), item.ContentType, item.SizeBytes)
		w.WriteHeader(http.StatusForbidden)
		return
	}
	item.data = data
	f.puts++
	w.WriteHeader(http.StatusOK)
}

// finishBatches runs every batch started to its end, as the platform does
// while no one follows it.
func (f *fakeAPI) finishBatches() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.batches {
		for b.status == "running" {
			f.runBatch(b)
		}
	}
}

// batchStatuses are the batches' statuses, by id.
func (f *fakeAPI) batchStatuses() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var statuses []string
	for _, b := range f.batches {
		statuses = append(statuses, b.status)
	}
	sort.Strings(statuses)
	return statuses
}

func (f *fakeAPI) startBatch(w http.ResponseWriter, b *fakeBatch) {
	if b.status == "uploading" {
		received := 0
		for _, item := range b.items {
			if item.data != nil {
				received++
			}
		}
		if f.batchStarted+received > f.batchQuota {
			f.problem(w, http.StatusTooManyRequests, "quota_exceeded", "The organisation has started its batch photos of today, UTC.", "Retry-After", "3600")
			return
		}
		f.batchStarted += received
		for _, item := range b.items {
			if item.data == nil {
				item.status, item.code = "skipped", "photo_missing"
				continue
			}
			f.next++
			a := &fakeAnalysis{id: fmt.Sprintf("ana_%026d", f.next), file: item.Metadata.File, workflow: b.workflow, status: "queued", left: f.steps,
				createdAt: time.Now().UTC().Format(time.RFC3339), batch: b.id, version: f.version}
			f.ending(a, item.data)
			f.analyses[a.id] = a
			item.analysis = a
		}
		b.status = "running"
	}
	json.NewEncoder(w).Encode(f.batchView(b))
}

// cancelBatch cancels a batch, as the API does: one not started at once,
// its photos skipped; one running once its photos under way have ended,
// those not started skipped, with no analysis; one that has ended is
// left as it is.
func (f *fakeAPI) cancelBatch(b *fakeBatch) {
	now := time.Now().UTC().Format(time.RFC3339)
	switch b.status {
	case "uploading", "queued":
		for _, item := range b.items {
			item.status, item.code = "skipped", "batch_cancelled"
		}
		b.status, b.cancelRequestedAt, b.endedAt = "cancelled", now, now
	case "running":
		if b.cancelRequestedAt == "" {
			b.cancelRequestedAt = now
		}
		for _, item := range b.items {
			if a := item.analysis; a != nil && !a.final && a.status == "queued" {
				delete(f.analyses, a.id)
				item.analysis, item.status, item.code = nil, "skipped", "batch_cancelled"
			}
		}
		// Answered running: it is cancelled once read with its photos
		// under way ended.
	}
}

// runBatch moves a batch on, as the platform does: 10 of its photos at a
// time, and the stop once more than half of its first 50 to end were not
// measured.
func (f *fakeAPI) runBatch(b *fakeBatch) {
	if b.status != "running" || f.paused {
		return
	}
	moved := 0
	for _, item := range b.items {
		if item.analysis != nil && !item.analysis.final && moved < 10 {
			f.read(item.analysis)
			moved++
		}
	}
	var ended []*fakeAnalysis
	for _, item := range b.items {
		if item.analysis != nil && item.analysis.final {
			ended = append(ended, item.analysis)
		}
	}
	if len(ended) >= 50 && b.code == "" {
		bad, codes := 0, map[string]int{}
		for _, a := range ended[:50] {
			if a.status != "succeeded" {
				bad++
				codes[a.code]++
			}
		}
		if bad > 25 {
			b.code, b.reason = "no_markers", "The photos do not show the calibration pad."
			for _, item := range b.items {
				if item.analysis != nil && !item.analysis.final && item.analysis.left == f.steps {
					item.analysis.final, item.analysis.status, item.analysis.code = true, "cancelled", "batch_stopped"
					item.status, item.code = "skipped", "batch_stopped"
					item.analysis = nil
				}
			}
		}
	}
	for _, item := range b.items {
		if item.analysis != nil && !item.analysis.final {
			return
		}
	}
	b.status, b.endedAt = "ended", time.Now().UTC().Format(time.RFC3339)
	if b.cancelRequestedAt != "" {
		b.status = "cancelled"
	}
}

func (f *fakeAPI) batchView(b *fakeBatch) map[string]any {
	counts := map[string]int{"total": len(b.items), "pending": 0, "succeeded": 0, "cancelled": 0, "failed": 0, "skipped": 0}
	for _, item := range b.items {
		switch {
		case item.analysis != nil && item.analysis.final:
			counts[item.analysis.status]++
		case item.status == "skipped":
			counts["skipped"]++
		default:
			counts["pending"]++
		}
	}
	view := map[string]any{"id": b.id, "object": "batch", "workflow": b.workflow, "status": b.status, "code": nil, "reason": nil, "counts": counts,
		"apiKeyId": "key_1", "userId": nil, "metadata": nil, "createdAt": b.createdAt, "expiresAt": "2026-12-01T00:00:00Z",
		"startedAt": nil, "cancelRequestedAt": nil, "endedAt": nil, "links": map[string]string{}}
	if b.code != "" {
		view["code"], view["reason"] = b.code, b.reason
	}
	if b.endedAt != "" {
		view["endedAt"] = b.endedAt
	}
	if b.cancelRequestedAt != "" {
		view["cancelRequestedAt"] = b.cancelRequestedAt
	}
	return view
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
		// A batch's analyses take no place in the cap.
		if !a.final && a.batch == "" {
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
