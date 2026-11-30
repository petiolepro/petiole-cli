//go:build windows

package tui

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVT lets Windows' console read the view's escape sequences, as it
// does since Windows 10, and gives back its mode after.
func enableVT(out *os.File) (func(), error) {
	handle := windows.Handle(out.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT); err != nil {
		return nil, err
	}

	return func() { windows.SetConsoleMode(handle, mode) }, nil
}
