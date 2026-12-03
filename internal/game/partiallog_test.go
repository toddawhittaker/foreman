package game

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/secret"
)

// partialLogDaemon serves one container log whose single line Docker's
// json-file driver wrote as 16 KiB partial entries, each with its own time,
// as the logs API returns them with timestamps on.
func partialLogDaemon(t *testing.T, line string) *docker.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": docker.MaxAPIVersion})
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/logs") || r.URL.Query().Get("timestamps") != "1" {
			http.Error(w, "unexpected "+r.URL.String(), http.StatusBadRequest)
			return
		}
		stamps := []string{"2026-11-03T10:00:00.000000001Z", "2026-11-03T10:00:00.000000002Z", "2026-11-03T10:00:00.000000003Z"}
		for i := 0; len(line) > 0; i++ {
			n := min(16<<10, len(line))
			text := stamps[i%len(stamps)] + " " + line[:n]
			if line = line[n:]; line == "" {
				text += "\n"
			}
			var hdr [8]byte
			hdr[0] = byte(docker.Stdout)
			binary.BigEndian.PutUint32(hdr[4:], uint32(len(text))) //nolint:gosec // a test line is short
			_, _ = w.Write(hdr[:])
			_, _ = w.Write([]byte(text))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := docker.New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// SPEC 8.6, 14.8: a known secret, or a password-setting command, that
// Docker's partial entries cut in two is still masked, because the reader
// the monitor and the load-failure reader share joins the line without the
// continuation's time.
func TestPartialLogEntriesAreMaskedWhole(t *testing.T) {
	const known = "zq-known-secret"
	cases := map[string]struct{ line, hidden string }{
		"a known secret across the cut": {
			line:   "2026-11-03 10:00:00 [CHAT] " + strings.Repeat("x", 16<<10-35) + known + " rest",
			hidden: known,
		},
		"a command across the cut": {
			line:   "2026-11-03 10:00:00 [COMMAND] " + strings.Repeat("y", 16<<10-60) + "<server> (command): /config set password zq-fresh",
			hidden: "zq-fresh",
		},
	}
	w := &worldRun{secrets: []secret.Secret{secret.New(known)}}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := partialLogDaemon(t, tc.line)
			s, err := c.Logs(context.Background(), "c1", docker.LogOptions{Tail: maxLoadFailureLines, Timestamps: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			var lines []string
			for {
				l, err := s.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				_, text := splitDockerTime(l.Text)
				lines = append(lines, w.redact(text))
			}
			if len(lines) != 1 {
				t.Fatalf("got %d lines, want 1", len(lines))
			}
			if strings.Contains(lines[0], "2026-11-03T") {
				t.Error("a continuation's time is left in the line")
			}
			if strings.Contains(lines[0], tc.hidden) || !strings.Contains(lines[0], Mask) {
				t.Errorf("not masked: ...%s", lines[0][len(lines[0])-80:])
			}
		})
	}
}
