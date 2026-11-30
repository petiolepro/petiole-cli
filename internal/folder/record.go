package folder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RecordName is the record of what was sent, in Out.
const RecordName = "sent.json"

// recordVersion is the record's format. It is the folder runner's
// (petiole-content's scripts/measure_folder.py), so a folder it measured
// goes on with the command line, and the other way round.
const recordVersion = 1

// The statuses of an entry: the API's, and refused, an image the API
// would not take, which the same image would not be either.
const (
	StatusSucceeded = "succeeded"
	StatusCancelled = "cancelled"
	StatusFailed    = "failed"
	StatusRefused   = "refused"
)

// Record is what was sent of a folder, and where each analysis stands.
type Record struct {
	Version int `json:"version"`
	// API is the origin the analyses were made at; their ids mean
	// nothing at another.
	API      string            `json:"api,omitempty"`
	Workflow string            `json:"workflow,omitempty"`
	Photos   map[string]*Entry `json:"photos"`

	path string
}

// Entry is one photo as it was sent, by its path inside the folder.
type Entry struct {
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes,omitempty"`
	ModTime string `json:"modTime,omitempty"`
	// Attempt counts the photo's sends, from 1. With its path and its
	// digest it makes the Idempotency-Key, so a send that is repeated
	// before it is recorded makes no second analysis.
	Attempt  int    `json:"attempt"`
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
	// until the result is read, empty when it held none.
	Leaves *[]Leaf `json:"leaves,omitempty"`
	// Marked is the photo with its leaves drawn, inside Out.
	Marked string `json:"marked,omitempty"`
	// ResultGone says the result can no longer be read: the API keeps
	// one 30 days.
	ResultGone bool `json:"resultGone,omitempty"`
	// Note says what went wrong here with a result that was read.
	Note string `json:"note,omitempty"`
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

// NeedsResult says a measured photo's result is to be read: its leaves,
// or its marked copy, are not here.
func (e *Entry) NeedsResult(root string) bool {
	if e.Status != StatusSucceeded || e.ResultGone || e.Analysis == "" {
		return false
	}
	if e.Leaves == nil {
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
	case StatusSucceeded, StatusCancelled, StatusFailed, StatusRefused:
		return true
	}

	return false
}

// Running says the photo has an analysis that has not ended.
func (e *Entry) Running() bool {
	return e.Analysis != "" && !e.Ended()
}

// RecordPath is where a folder's record is.
func RecordPath(root string) string {
	return filepath.Join(root, Out, RecordName)
}

// LoadRecord reads the record of the folder at root; one with nothing in
// it when there is none.
func LoadRecord(root string) (*Record, error) {
	record := &Record{Version: recordVersion, Photos: map[string]*Entry{}, path: RecordPath(root)}
	data, err := os.ReadFile(record.path)
	if errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, record); err != nil {
		return nil, fmt.Errorf("%s is not a record of what was sent: %w", record.path, err)
	}
	if record.Version != recordVersion {
		return nil, fmt.Errorf("%s is a record of version %d, and this version of petiole reads version %d", record.path, record.Version, recordVersion)
	}
	if record.Photos == nil {
		record.Photos = map[string]*Entry{}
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
	return r.path
}

// Root is the folder of photos the record is of.
func (r *Record) Root() string {
	return filepath.Dir(filepath.Dir(r.path))
}

// Save writes the record whole: beside itself, then moved into place, so
// it is never found half written.
func (r *Record) Save() error {
	data, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}

	return writeWhole(r.path, append(data, '\n'))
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

	return os.Rename(temporary.Name(), path)
}
