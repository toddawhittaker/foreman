package notify

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// peer is a raw TCP listener for answers httptest cannot give. serve runs
// for each connection; the connections close when the test ends.
func peer(t *testing.T, serve func(c net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

// SPEC 8.12: a target that answers 101 Switching Protocols and then holds
// the connection does not hold the delivery, or Foreman's shutdown: the
// answer is a failure that is not retried, and the connection is closed at
// once, long before the attempt's time runs out.
func TestUpgradeAnswerFailsAtOnce(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	closed := make(chan struct{})
	addr := peer(t, func(c net.Conn) {
		if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: held\r\n\r\n")
		_, _ = io.Copy(io.Discard, c)
		close(closed)
	})
	n.timeout = 5 * time.Second
	raw := "http://" + addr + "/hook"
	type result struct {
		retry   bool
		problem string
	}
	done := make(chan result, 1)
	go func() {
		retry, problem := n.attempt(context.Background(), target{raw: raw}, request{url: raw, contentType: "application/json", body: []byte("{}")})
		done <- result{retry, problem}
	}()
	select {
	case r := <-done:
		if r.retry || !strings.Contains(r.problem, "101") {
			t.Errorf("attempt: retry %v, problem %q", r.retry, r.problem)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the attempt still waits on the upgraded connection")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Error("the upgraded connection was left open")
	}
}

// SPEC 8.12: a peer that takes the connection and never answers the TLS
// ClientHello holds it no longer than the attempt, not for the
// transport's own handshake timeout.
func TestTLSHandshakeEndsWithTheAttempt(t *testing.T) {
	n, _, _ := newTest(t, testKey)
	closed := make(chan time.Time, 1)
	addr := peer(t, func(c net.Conn) {
		_, _ = io.Copy(io.Discard, c)
		closed <- time.Now()
	})
	g := newGuard()
	g.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.9")}, nil
	}
	// The checks pass on a public address; the socket is the local peer.
	var d net.Dialer
	g.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return d.DialContext(ctx, network, addr)
	}
	n.guard, n.client.Transport = g, g.transport()
	n.timeout = 150 * time.Millisecond
	raw := "https://stall.example/hook"
	start := time.Now()
	retry, problem := n.attempt(context.Background(), target{raw: raw}, request{url: raw, contentType: "application/json", body: []byte("{}")})
	if !retry || problem == "" {
		t.Errorf("attempt: retry %v, problem %q", retry, problem)
	}
	select {
	case at := <-closed:
		if d := at.Sub(start); d > n.timeout+500*time.Millisecond {
			t.Errorf("the stalled handshake held the connection for %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Error("the stalled handshake still holds the connection")
	}
}
