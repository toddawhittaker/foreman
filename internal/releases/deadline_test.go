package releases

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// specDeadline and specSizeDeadline are the limits SPEC 14.10 states, written
// out rather than read from callTimeout and sizeTimeout, so a change to a
// constant fails these tests.
const (
	specDeadline     = 10 * time.Second
	specSizeDeadline = 3 * time.Second
)

// silentTransport dials a server that reads the request and never answers.
// It runs over net.Pipe so a synctest bubble's fake clock covers the wait.
func silentTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			_, _ = http.ReadRequest(bufio.NewReader(server))
			// Hold the connection open until the client gives up.
			_, _ = server.Read(make([]byte, 1))
		}()
		return client, nil
	}
	return tr
}

// 10.2, 10.7, 14.10: a release server that never answers fails the call
// within the client's own 10-second deadline, even when the caller gave none.
func TestASilentServerFailsWithinTheDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*Client) error
	}{
		{"Latest", func(c *Client) error { _, err := c.Latest(context.Background()); return err }},
		{"Versions", func(c *Client) error { _, err := c.Versions(context.Background()); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := silentTransport()
				defer tr.CloseIdleConnections()
				c := newClient("http://hub.test"+hubPath, "http://latest.test/api", &http.Client{Transport: tr}, time.Now)

				start := time.Now()
				err := tc.call(c)
				elapsed := time.Since(start)
				if !errors.Is(err, ErrUnreachable) {
					t.Fatalf("err = %v, want ErrUnreachable", err)
				}
				if elapsed < specDeadline || elapsed > specDeadline+time.Second {
					t.Fatalf("gave up after %v, want the %v deadline", elapsed, specDeadline)
				}
			})
		})
	}
}

// 3.7, 14.10: the image size is only a nicety, so it gives up after 3 seconds,
// sooner than a list.
func TestASilentServerFailsTheImageSizeWithinItsShortDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := silentTransport()
		defer tr.CloseIdleConnections()
		c := newClient("http://hub.test"+hubPath, "http://latest.test/api", &http.Client{Transport: tr}, time.Now)

		start := time.Now()
		_, err := c.ImageSize(context.Background(), "2.0.77")
		elapsed := time.Since(start)
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("err = %v, want ErrUnreachable", err)
		}
		if elapsed < specSizeDeadline || elapsed > specSizeDeadline+time.Second {
			t.Fatalf("gave up after %v, want the %v deadline", elapsed, specSizeDeadline)
		}
	})
}
