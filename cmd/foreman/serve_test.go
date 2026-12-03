package main

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// SPEC 14.3: a request still running when Foreman stops, such as a map
// preview with its helper container, has its context cancelled, and its
// clean-up finishes before serveHTTP returns, while the store and Docker are
// still there.
func TestServeHTTPCancelsRunningRequestsAndWaitsForTheirCleanUp(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var cleaned atomic.Bool
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Minute):
			return
		}
		// The preview's deferred container and folder removal.
		time.Sleep(100 * time.Millisecond)
		cleaned.Store(true)
	}), ReadHeaderTimeout: time.Second}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveHTTP(ctx, srv, ln, func() {}) }()
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the request never started")
	}
	began := time.Now()
	stop()
	if err := <-done; err != nil {
		t.Errorf("serveHTTP: %v", err)
	}
	if !cleaned.Load() {
		t.Error("serveHTTP returned before the running request was cancelled and cleaned up")
	}
	if took := time.Since(began); took >= shutdownLimit {
		t.Errorf("shutdown took %v: the running request was not cancelled", took)
	}
}
