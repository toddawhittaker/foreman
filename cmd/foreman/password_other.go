//go:build !linux

package main

import "os"

// hideInput treats input as piped where Foreman does not run: its image is
// Linux only, so a terminal there is never asked for a password.
func hideInput(*os.File) (restore func() error, isTerminal bool, err error) {
	return nil, false, nil
}
