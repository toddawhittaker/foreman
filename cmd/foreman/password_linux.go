package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// hideInput turns off the echo of f when f is a terminal, and returns the
// function that turns it back on. Anything else is not a terminal and is
// left alone.
func hideInput(f *os.File) (restore func() error, isTerminal bool, err error) {
	fd := int(f.Fd()) //nolint:gosec // an fd fits in an int
	was, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, false, nil
	}
	hidden := *was
	hidden.Lflag &^= unix.ECHO
	// Still a line at a time, Enter ends it, and Ctrl+C still stops the command.
	hidden.Lflag |= unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return nil, true, err
	}
	return func() error { return unix.IoctlSetTermios(fd, unix.TCSETS, was) }, true, nil
}
