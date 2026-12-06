//go:build !e2ehooks

package web

// testHooks is unset in every build without the e2ehooks tag, the image's
// among them (see testhook.go).
const testHooks = false
