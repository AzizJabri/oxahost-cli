package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableColours turns on ANSI sequences, which older consoles do not do by themselves.
func enableColours(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	return windows.GetConsoleMode(h, &mode) == nil &&
		windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
