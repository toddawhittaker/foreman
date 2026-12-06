//go:build !e2ehooks

package web

import "testing"

// Every build without the e2ehooks tag, the image's among them, has the
// test hooks off.
func TestTestHooksAreOffByDefault(t *testing.T) {
	if testHooks {
		t.Error("the test hooks are on in a build without the e2ehooks tag")
	}
}
