package world

import (
	"context"
	"errors"
	"testing"
	"time"
)

// These tests set the global shareHook, so they must not run in parallel.

// blockFirstBuild makes the next read of the mods folder wait until the
// returned release is called, then run then. joined is told of each caller
// that waits on that read.
func blockFirstBuild(t *testing.T, then func()) (started <-chan struct{}, joined <-chan struct{}, release func()) {
	t.Helper()
	s := make(chan struct{})
	j := make(chan struct{}, 16)
	r := make(chan struct{})
	first := true
	t.Cleanup(SetModShareHookForTest(func(event string) {
		switch event {
		case "build":
			if !first {
				return
			}
			first = false
			close(s)
			<-r
			then()
		case "join":
			j <- struct{}{}
		}
	}))
	var released bool
	release = func() {
		if !released {
			released = true
			close(r)
		}
	}
	t.Cleanup(release)
	return s, j, release
}

// SPEC 14.18: a stranger's request waiting on another's read of the mods
// folder gives up when the request ends, so requests never pile up behind
// one slow read.
func TestModShareWaiterReturnsWhenItsRequestEnds(t *testing.T) {
	m, id, _ := sharedWorld(t, "a_1.0.0.zip")
	started, joined, release := blockFirstBuild(t, func() {})
	go func() { _, _ = m.ModShare(context.Background(), id) }()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() {
		_, err := m.ModShare(ctx, id)
		got <- err
	}()
	<-joined
	cancel()
	select {
	case err := <-got:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ModShare after its request ended = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ModShare still waits on the slow read after its request ended")
	}
	release()
}

// A read that panics still frees the callers waiting on it, with an error,
// and the next caller reads again instead of waiting for ever.
func TestModSharePanicFreesWaitersAndNextCallReads(t *testing.T) {
	m, id, _ := sharedWorld(t, "a_1.0.0.zip")
	started, joined, release := blockFirstBuild(t, func() { panic("read failed") })
	go func() {
		defer func() { _ = recover() }()
		_, _ = m.ModShare(context.Background(), id)
	}()
	<-started

	got := make(chan error, 1)
	go func() {
		_, err := m.ModShare(context.Background(), id)
		got <- err
	}()
	<-joined
	release()
	select {
	case err := <-got:
		if err == nil {
			t.Error("a caller waiting on a read that panicked got no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a caller waiting on a read that panicked never returned")
	}

	done := make(chan error, 1)
	go func() {
		share, err := m.ModShare(context.Background(), id)
		if err == nil && len(share.Mods) != 1 {
			err = errors.New("wrong mods")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ModShare after the panic = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ModShare after the panic never returned")
	}
}
