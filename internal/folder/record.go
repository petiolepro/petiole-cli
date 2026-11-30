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

// Save writes the record whole: beside itself, then moved into place, so
// it is never found half written.
func (r *Record) Save() error {
	data, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(r.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, RecordName+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(append(data, '\n')); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}

	return os.Rename(temporary.Name(), r.path)
}
