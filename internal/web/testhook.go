package web

import (
	"fmt"
	"os"
	"strconv"

	"github.com/toddawhittaker/foreman/internal/world"
)

// testHookFreeBytes is the environment variable that, in a build with the
// end-to-end test hooks, makes every reading of free disk space report its
// value, so a browser test can reach the low-disk warning (SPEC 8.13).
const testHookFreeBytes = "FOREMAN_TEST_FREE_BYTES"

// The hooks are applied once, when the package loads, and only when the
// binary was built with the e2ehooks tag (testHooks). `make e2e` builds
// Foreman so; the image and every other build leave them out.
func init() {
	if _, err := applyTestHooks(testHooks, os.Getenv); err != nil {
		panic("foreman: " + err.Error())
	}
}

// applyTestHooks applies the test hooks the environment names, when on is
// set; with on unset it reads nothing and changes nothing. restore puts
// back what it changed.
func applyTestHooks(on bool, getenv func(string) string) (restore func(), err error) {
	restore = func() {}
	if !on {
		return restore, nil
	}
	if v := getenv(testHookFreeBytes); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return restore, fmt.Errorf("%s=%q is not a number of bytes", testHookFreeBytes, v)
		}
		restore = world.SetFreeBytesForTest(n)
	}
	return restore, nil
}
