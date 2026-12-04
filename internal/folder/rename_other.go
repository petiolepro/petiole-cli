//go:build !windows

package folder

// heldOpen says a rename was refused as its target is open elsewhere,
// which only Windows does.
func heldOpen(error) bool {
	return false
}
