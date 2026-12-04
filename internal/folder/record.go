package folder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// RecordName is the record of what was sent, in a workflow's folder of
// results.
const RecordName = "sent.json"

// LeafArea is the workflow whose record, table and marked photos are
// Out's own, where 0.2.0 and the folder runner read them. Every other
// workflow's are in a folder of Out named by its id.
const LeafArea = "leaf_area_v1"

// workflowID is what a workflow's id may be to name a folder: the API's
// ids are such as leaf_area_v1.
var workflowID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ValidWorkflow says id may name a workflow's folder of results.
func ValidWorkflow(id string) bool {
	return workflowID.MatchString(id) && id != MarkedDir
}

// version is the version at the end of a workflow's id: leaf_area_v1's
// _v1.
var version = regexp.MustCompile(`_v[0-9]+$`)

// Name is a workflow's name, which the API calls it by: its id without
// its version, leaf_area for leaf_area_v1, as the API names one.
func Name(id string) string {
	return version.ReplaceAllString(id, "")
}

// Calls says word calls the workflow of id: its id, or its name, a
// hyphen read as an underscore, so leaf-area calls leaf_area_v1.
func Calls(word, id string) bool {
	if word == id {
		return true
	}
	word = strings.ReplaceAll(word, "-", "_")

	return word == id || word == Name(id)
}

// Calling are those of ids that word calls.
func Calling(ids []string, word string) []string {
	var called []string
	for _, id := range ids {
		if Calls(word, id) {
			called = append(called, id)
		}
	}

	return called
}

// OutOf is the folder of a workflow's results inside the folder of
// photos, with forward slashes: Out for the leaf area, Out/<id> for any
// other.
func OutOf(workflow string) string {
	if workflow == LeafArea {
		return Out
	}

	return path.Join(Out, workflow)
}

// recordVersion is the record's format. It is the earlier folder runner's
// (measure_folder.py), so a folder it measured
// goes on with the command line, and the other way round.
const recordVersion = 1

// The statuses of an entry: the API's, and refused, an image the API
// would not take, which the same image would not be either.
const (
	StatusSucceeded = "succeeded"
	StatusCancelled = "cancelled"
	StatusFailed    = "failed"
	StatusRefused   = "refused"
	// StatusSkipped: a batch's photo that never ran, and cost nothing:
	// it did not reach the batch, or the batch was cancelled or stopped.
	StatusSkipped = "skipped"
	// StatusUploading and StatusUploaded: a batch's photo before the batch
	// starts.
	StatusUploading = "uploading"
	StatusUploaded  = "uploaded"
	// StatusPending: a photo of a batch that has started, waiting its
	// turn. StatusStarted and StatusRunning: its analysis is under way.
	StatusPending = "pending"
	StatusStarted = "started"
	StatusRunning = "running"
)

// The statuses of a batch, the API's: uploading until it is started,
// queued while it is being started, running, then ended; or cancelled;
// or expired, when it was not started within a day of its making.
const (
	BatchUploading = "uploading"
	BatchQueued    = "queued"
	BatchRunning   = "running"
	BatchEnded     = "ended"
	BatchCancelled = "cancelled"
	BatchExpired   = "expired"
)

// The codes of a photo a batch skipped.
const (
	CodeBatchStopped   = "batch_stopped"
	CodePhotoMissing   = "photo_missing"
	CodeBatchCancelled = "batch_cancelled"
)

// Record is what was sent of a folder, and where each analysis stands.
type Record struct {
	Version int `json:"version"`
	// API is the origin the analyses were made at; their ids mean
	// nothing at another.
	API      string            `json:"api,omitempty"`
	Workflow string            `json:"workflow,omitempty"`
	Photos   map[string]*Entry `json:"photos"`
	// Batches are the batches the photos were sent in, by id.
	Batches map[string]*BatchRecord `json:"batches,omitempty"`

	// root is the folder of photos, and of the workflow whose record it
	// is, by where it is kept.
	root, of string
}

// Entry is one photo as it was sent, by its path inside the folder.
type Entry struct {
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes,omitempty"`
	ModTime string `json:"modTime,omitempty"`
	// Attempt counts the photo's sends, from 1. With its path and its
	// digest it makes the Idempotency-Key, so a send that is repeated
	// before it is recorded makes no second analysis.
	Attempt int `json:"attempt"`
	// Batch is the batch the photo was sent in; "" for one sent alone.
	Batch    string `json:"batch,omitempty"`
	Analysis string `json:"analysis,omitempty"`
	Status   string `json:"status,omitempty"`
	Code     string `json:"code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	SentAt   string `json:"sentAt,omitempty"`
	// CreatedAt is when the API accepted the analysis.
	CreatedAt  string `json:"createdAt,omitempty"`
	QueuedAt   string `json:"queuedAt,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
	// Leaves are a measured photo's leaves, in its result's order; nil
	// until the result is read, empty when it held none. The leaf area's
	// record keeps these.
	Leaves *[]Leaf `json:"leaves,omitempty"`
	// AlgorithmVersion is the version of the measurement that measured
	// the photo, as its result names it; for a photo the measurement
	// ended without measuring, the version live when the run recorded
	// that. Empty in a record of an earlier petiole.
	AlgorithmVersion string `json:"algorithmVersion,omitempty"`
	// Objects are a measured photo's objects, in its result's order; nil
	// until the result is read, empty when it held none. The record of
	// any other workflow keeps these.
	Objects *[]Object `json:"objects,omitempty"`
	// Marked is the photo with its leaves drawn, inside Out.
	Marked string `json:"marked,omitempty"`
	// ResultGone says the result can no longer be read: the API keeps
	// one 30 days.
	ResultGone bool `json:"resultGone,omitempty"`
	// Note says what went wrong here with a result that was read.
	Note string `json:"note,omitempty"`
}

// BatchRecord is a batch as it was last read.
type BatchRecord struct {
	// Status is one of the batch's statuses, such as BatchRunning.
	Status string `json:"status"`
	// Code and Reason say why it stopped before its last photo.
	Code      string      `json:"code,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	Items     int         `json:"items"`
	Counts    BatchCounts `json:"counts"`
	CreatedAt string      `json:"createdAt,omitempty"`
	ExpiresAt string      `json:"expiresAt,omitempty"`
	StartedAt string      `json:"startedAt,omitempty"`
	// CancelRequestedAt is when its cancellation was asked for; a batch
	// running then is cancelled once its photos under way have ended.
	CancelRequestedAt string `json:"cancelRequestedAt,omitempty"`
	EndedAt           string `json:"endedAt,omitempty"`
}

// Cancelling says the batch's cancellation was asked for, and it has not
// ended: its photos under way are ending.
func (b *BatchRecord) Cancelling() bool {
	return b.CancelRequestedAt != "" && !b.Final()
}

// BatchCounts is a batch's photos by where they stand.
type BatchCounts struct {
	Pending   int `json:"pending"`
	Succeeded int `json:"succeeded"`
	Cancelled int `json:"cancelled"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
}

// Final says no photo of the batch will run, or run again.
func (b *BatchRecord) Final() bool {
	return b.Status == BatchEnded || b.Status == BatchCancelled || b.Status == BatchExpired
}

// Leaf is one leaf of a measured photo, as the table has it; a value the
// result did not hold is nil. Its names are the folder runner's.
type Leaf struct {
	// Leaf is its number on the photo, from 1, in the result's order.
	Leaf        int      `json:"leaf"`
	AreaCM2     *float64 `json:"area_cm2"`
	PerimeterCM *float64 `json:"perimeter_cm"`
	// ScalePxPerCM is derived: the square root of the outline's area in
	// the photo's pixels over its area in cm2. The result holds no scale.
	ScalePxPerCM *float64 `json:"scale_px_per_cm"`
	Confidence   *float64 `json:"confidence"`
}

// Object is one object of a measured photo, as its result had it: its
// type, and those of its properties that are a number, a boolean, a
// string or a list of them, as they came. Outlines and boxes, which are
// objects or lists of them, are not kept: the table leaves them out.
type Object struct {
	Type string `json:"type"`
	// Version is the version of its type that its properties follow.
	Version    int                        `json:"version,omitempty"`
	ID         string                     `json:"id,omitempty"`
	Properties map[string]json.RawMessage `json:"properties"`
}

// HasResult says a measured photo's result was read: its leaves, or its
// objects, are kept.
func (e *Entry) HasResult() bool {
	return e.Leaves != nil || e.Objects != nil
}

// NeedsResult says a measured photo's result is to be read: its leaves or
// objects, or its marked copy, are not here.
func (e *Entry) NeedsResult(root string) bool {
	if e.Status != StatusSucceeded || e.ResultGone || e.Analysis == "" {
		return false
	}
	if !e.HasResult() {
		return true
	}
	if e.Marked == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(root, Out, filepath.FromSlash(e.Marked)))

	return errors.Is(err, os.ErrNotExist)
}

// Ended says the photo's analysis has ended, or the API refused it:
// nothing more comes of it.
func (e *Entry) Ended() bool {
	switch e.Status {
	case StatusSucceeded, StatusCancelled, StatusFailed, StatusRefused, StatusSkipped:
		return true
	}

	return false
}

// Running says the photo has an analysis, alone or in a batch, that has
// not ended.
func (e *Entry) Running() bool {
	return (e.Analysis != "" || e.Batch != "") && !e.Ended()
}

// ResultsDir is where a workflow's results are, in the folder of photos
// at root.
func ResultsDir(root, workflow string) string {
	return filepath.Join(root, filepath.FromSlash(OutOf(workflow)))
}

// RecordPath is where a folder's record of a workflow is.
func RecordPath(root, workflow string) string {
	return filepath.Join(ResultsDir(root, workflow), RecordName)
}

// Recorded are the workflows the folder at root has a record of: the
// leaf area first, then the others by id.
func Recorded(root string) []string {
	var workflows []string
	if isFile(RecordPath(root, LeafArea)) {
		workflows = append(workflows, LeafArea)
	}
	entries, _ := os.ReadDir(filepath.Join(root, Out))
	var others []string
	for _, entry := range entries {
		if entry.IsDir() && ValidWorkflow(entry.Name()) && entry.Name() != LeafArea && isFile(RecordPath(root, entry.Name())) {
			others = append(others, entry.Name())
		}
	}
	sort.Strings(others)

	return append(workflows, others...)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// FindRoot is the measured folder dir is in: dir itself, or the nearest
// folder above it with a record of the workflow, by its id or its name,
// or of any when it is "", as a folder inside a measured one is part of
// it.
func FindRoot(dir, workflow string) (string, bool) {
	at, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		if recorded := Recorded(at); len(recorded) > 0 && (workflow == "" || len(Calling(recorded, workflow)) > 0) {
			return at, true
		}
		parent := filepath.Dir(at)
		if parent == at {
			return "", false
		}
		at = parent
	}
}

// LoadRecord reads the record of a workflow of the folder at root; one
// with nothing in it when there is none.
func LoadRecord(root, workflow string) (*Record, error) {
	if !ValidWorkflow(workflow) {
		return nil, fmt.Errorf("%q names no workflow", workflow)
	}
	record := &Record{Version: recordVersion, Photos: map[string]*Entry{}, Batches: map[string]*BatchRecord{}, root: root, of: workflow}
	data, err := os.ReadFile(record.Path())
	if errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, record); err != nil {
		return nil, fmt.Errorf("%s is not a record of what was sent: %w", record.Path(), err)
	}
	if record.Version != recordVersion {
		return nil, fmt.Errorf("%s is a record of version %d, and this version of petiole reads version %d", record.Path(), record.Version, recordVersion)
	}
	if record.Photos == nil {
		record.Photos = map[string]*Entry{}
	}
	if record.Batches == nil {
		record.Batches = map[string]*BatchRecord{}
	}
	for rel, entry := range record.Photos {
		if entry == nil {
			delete(record.Photos, rel)
		}
	}

	return record, nil
}

// Path is where the record is kept.
func (r *Record) Path() string {
	return RecordPath(r.root, r.of)
}

// Root is the folder of photos the record is of.
func (r *Record) Root() string {
	return r.root
}

// Of is the workflow the record is of, by where it is kept.
func (r *Record) Of() string {
	return r.of
}

// KeepsLeaves says the record is the leaf area's: it keeps a measured
// photo's leaves, which are drawn on it, and not its objects.
func (r *Record) KeepsLeaves() bool {
	return r.of == LeafArea
}

// ResultsDir is the folder of the record's workflow's results.
func (r *Record) ResultsDir() string {
	return ResultsDir(r.root, r.of)
}

// Save writes the record whole: beside itself, then moved into place, so
// it is never found half written.
func (r *Record) Save() error {
	data, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}

	return writeWhole(r.Path(), append(data, '\n'))
}

// writeWhole writes a file beside itself, then moves it into place, so it
// is never found half written.
func writeWhole(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}

	return rename(temporary.Name(), path)
}
