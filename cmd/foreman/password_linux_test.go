package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/toddawhittaker/foreman/internal/auth"
)

// openPTY opens a pseudo-terminal pair: what is written to the controller
// arrives as typing on the terminal, and what the terminal echoes comes back.
func openPTY(t *testing.T) (controller, terminal *os.File) {
	t.Helper()
	c, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	var n uint32
	var ioErr error
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Control(func(fd uintptr) {
		if ioErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); ioErr != nil {
			return
		}
		n, ioErr = unix.IoctlGetUint32(int(fd), unix.TIOCGPTN)
	}); err != nil || ioErr != nil {
		t.Skipf("cannot unlock the pseudo-terminal: %v %v", err, ioErr)
	}
	term, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("cannot open the terminal side: %v", err)
	}
	t.Cleanup(func() { _ = term.Close() })
	return c, term
}

func echoOn(t *testing.T, f *os.File) bool {
	t.Helper()
	tio, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return tio.Lflag&unix.ECHO != 0
}

// waitEchoOff waits for readPassword to hide the typing: typing before echo
// is off would be echoed by the terminal itself.
func waitEchoOff(t *testing.T, term *os.File) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for echoOn(t, term) {
		if time.Now().After(deadline) {
			t.Fatal("echo was never turned off")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// SPEC 12.12, 14: typed at a terminal, the new password is not shown. The
// prompt says what to type, echo is off while it is read and back on after.
func TestReadPasswordHidesWhatIsTyped(t *testing.T) {
	controller, term := openPTY(t)
	if !echoOn(t, term) {
		t.Fatal("a new terminal starts without echo")
	}
	type result struct {
		password string
		err      error
	}
	done := make(chan result, 1)
	var prompt bytes.Buffer
	go func() {
		p, err := readPassword(term, &prompt)
		done <- result{p, err}
	}()
	waitEchoOff(t, term)
	if _, err := controller.WriteString("a new passphrase\r"); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the password was never read")
	}
	if r.err != nil || r.password != "a new passphrase" {
		t.Fatalf("got %q, %v", r.password, r.err)
	}
	if !echoOn(t, term) {
		t.Error("echo was left off")
	}
	if got := prompt.String(); !strings.HasPrefix(got, "New password: ") || !strings.HasSuffix(got, "\n") || strings.Contains(got, "passphrase") {
		t.Errorf("prompt %q", got)
	}
	// Whatever the terminal echoed back is waiting on the controller.
	if err := controller.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Skipf("cannot time out a read here: %v", err)
	}
	buf := make([]byte, 256)
	n, err := controller.Read(buf)
	if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	if strings.Contains(string(buf[:n]), "passphrase") {
		t.Errorf("the terminal showed the password: %q", buf[:n])
	}
}

// SPEC 12.12: a password typed longer than the limit is read past the limit,
// so it is refused, and the rest of the line is dropped with the terminal's
// pending input: a shell that takes the terminal over next must not run it.
func TestReadPasswordDropsTheRestOfALongLine(t *testing.T) {
	controller, term := openPTY(t)
	type result struct {
		password string
		err      error
	}
	done := make(chan result, 1)
	go func() {
		p, err := readPassword(term, &bytes.Buffer{})
		done <- result{p, err}
	}()
	waitEchoOff(t, term)
	tail := "touch /tmp/oops"
	if _, err := controller.WriteString(strings.Repeat("x", auth.MaxPasswordBytes+50) + tail + "\r"); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the password was never read")
	}
	if r.err != nil || len(r.password) <= auth.MaxPasswordBytes {
		t.Fatalf("a password of %d bytes, %v: it would not be refused", len(r.password), r.err)
	}
	if !echoOn(t, term) {
		t.Error("echo was left off")
	}
	// Reading would block for good if nothing were left, so ask how much is.
	left, err := unix.IoctlGetInt(int(term.Fd()), unix.TIOCINQ)
	if err != nil {
		t.Skipf("cannot ask the terminal what is pending: %v", err)
	}
	if left != 0 {
		t.Errorf("%d bytes of input were left on the terminal", left)
	}
}
