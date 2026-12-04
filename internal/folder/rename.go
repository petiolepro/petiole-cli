package folder

import (
	"os"
	"time"
)

// renameFor bounds how long a rename that the system refuses for a moment
// is tried again: as long as Go's own tools wait for one.
const renameFor = 2 * time.Second

// rename moves a file into place over another. On Windows a file that
// another handle has open, as a petiole status reading the record, the
// live view, or a virus scanner, cannot be replaced while it is: the
// rename is refused, and tried again until the file is let go, for
// renameFor at most. Elsewhere a rename is not refused so.
func rename(from, to string) error {
	start := time.Now()
	for wait := time.Millisecond; ; wait = min(wait*2, 100*time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || !heldOpen(err) || time.Since(start) >= renameFor {
			return err
		}
		time.Sleep(wait)
	}
}
