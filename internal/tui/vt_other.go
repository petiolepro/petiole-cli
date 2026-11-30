//go:build !windows

package tui

import "os"

// enableVT lets the terminal at out read the view's escape sequences,
// which every terminal but Windows' console reads already.
func enableVT(*os.File) (func(), error) {
	return func() {}, nil
}
