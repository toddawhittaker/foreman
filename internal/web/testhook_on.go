//go:build e2ehooks

package web

// testHooks is set in the end-to-end tests' build, made with the e2ehooks
// tag (see testhook.go).
const testHooks = true
