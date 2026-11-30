package main

import (
	"context"
	"testing"
	"time"
)

// Stopping a worker cancels its context and returns only once the worker
// has returned, so a store it uses is never closed under it (SPEC 3.8).
func TestStopWorkerWaitsForItToReturn(t *testing.T) {
	started, done := make(chan struct{}), make(chan struct{})
	stop := startWorker(context.Background(), func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		close(done)
	})
	<-started
	stop()
	select {
	case <-done:
	default:
		t.Fatal("stop returned before the worker did")
	}
}

// A worker started under a context ends when that context does, before stop.
func TestWorkerEndsWithItsParent(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stop := startWorker(parent, func(ctx context.Context) { <-ctx.Done(); close(done) })
	defer stop()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker outlived its parent context")
	}
}
