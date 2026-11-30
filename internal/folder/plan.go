package folder

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"time"
)

// Send is a photo to send now.
type Send struct {
	Photo
	SHA256 string
	// Attempt is this send's, from 1.
	Attempt int
	// Again says it was sent before: its analysis failed, or the photo
	// has changed since.
	Again bool
}

// Follow is a photo whose analysis, sent by an earlier run, has not
// ended: it is followed, and not sent again.
type Follow struct {
	Rel      string
	Analysis string
}

// Collect is a photo measured by an earlier run whose result is still to
// be read.
type Collect struct {
	Rel      string
	Path     string
	Analysis string
}

// Plan is what a run does with a folder's photos.
type Plan struct {
	Send    []Send
	Follow  []Follow
	Collect []Collect
	// Measured counts the photos measured before, and NotMeasured those
	// whose analysis ended without a measurement, or that the API
	// refused: the same photo would end the same way, so neither is sent
	// again.
	Measured    int
	NotMeasured int
	// Unread are the photos that could not be read to be told apart from
	// what was sent.
	Unread []Left
}

// Plan sorts the check's photos by the record: the new, the changed and
// those whose analysis failed are sent; the ones still running are
// followed; the rest are left as they are. A photo is read whole to be
// told apart, unless its size and time match what was sent.
func (r *Record) Plan(check Check) Plan {
	var plan Plan
	for _, photo := range check.Photos {
		entry := r.Photos[photo.Rel]
		modTime := photo.ModTime.UTC().Format(time.RFC3339Nano)
		digest := ""
		if entry != nil && entry.SHA256 != "" && entry.Bytes == photo.Size && entry.ModTime == modTime {
			digest = entry.SHA256
		} else {
			var err error
			if digest, err = Digest(photo.Path); err != nil {
				plan.Unread = append(plan.Unread, Left{Rel: photo.Rel, Code: CodeUnreadable, Reason: "could not be read: " + reasonOf(err)})
				continue
			}
		}

		if entry != nil && entry.SHA256 == digest {
			switch {
			case entry.Status == StatusSucceeded:
				plan.Measured++
				if entry.NeedsResult(check.Root) {
					plan.Collect = append(plan.Collect, Collect{Rel: photo.Rel, Path: photo.Path, Analysis: entry.Analysis})
				}
				continue
			case entry.Status == StatusCancelled || entry.Status == StatusRefused:
				plan.NotMeasured++
				continue
			case entry.Running():
				plan.Follow = append(plan.Follow, Follow{Rel: photo.Rel, Analysis: entry.Analysis})
				continue
			}
		}
		send := Send{Photo: photo, SHA256: digest, Attempt: 1}
		if entry != nil {
			send.Attempt = entry.Attempt + 1
			send.Again = entry.Analysis != "" || entry.Status != ""
		}
		plan.Send = append(plan.Send, send)
	}

	return plan
}

// Digest is the SHA-256 of the file at path, in hex.
func Digest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}
