package folder

import (
	"errors"
	"syscall"
)

// errorSharingViolation is Windows' ERROR_SHARING_VIOLATION, which the
// syscall package does not name.
const errorSharingViolation syscall.Errno = 32

// heldOpen says a rename was refused as its target is open elsewhere:
// Windows answers ERROR_ACCESS_DENIED, or ERROR_SHARING_VIOLATION.
func heldOpen(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation)
}
