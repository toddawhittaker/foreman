package main

import (
	"bytes"
	"os"
	"testing"
)

// Piped input, as scripts and `docker exec -i ... < file` send it, is read
// as before: the first line, with no prompt written (SPEC 12.12).
func TestReadPasswordFromAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, err := w.WriteString("a new passphrase\r\nsecond line\n"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	var prompt bytes.Buffer
	got, err := readPassword(r, &prompt)
	if err != nil || got != "a new passphrase" {
		t.Fatalf("got %q, %v", got, err)
	}
	if prompt.Len() != 0 {
		t.Errorf("a pipe got a prompt: %q", prompt.String())
	}
}
