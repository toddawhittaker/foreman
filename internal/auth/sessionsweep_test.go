package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func sweepLog() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// SPEC 12.8: a session unused for longer than the idle limit is gone after
// the sweep; one used within it stays. The sweep logs how many went.
func TestSweepRemovesIdleSessions(t *testing.T) {
	m, st, clk := setup(false)
	now := clk.Now()
	st.rows["old"] = fakeSession{7, now.Add(-idle - time.Minute)}
	st.rows["edge"] = fakeSession{7, now.Add(-idle)}
	st.rows["fresh"] = fakeSession{7, now}
	log, buf := sweepLog()
	m.Sweep(context.Background(), log)
	if _, ok := st.rows["old"]; ok {
		t.Error("the idle session survived the sweep")
	}
	for _, h := range []string{"edge", "fresh"} {
		if _, ok := st.rows[h]; !ok {
			t.Errorf("the sweep removed the live session %q", h)
		}
	}
	if !strings.Contains(buf.String(), `"count":1`) {
		t.Errorf("the sweep did not log its count: %s", buf.String())
	}
}

// A failed delete is logged as an error, unless Foreman is stopping and
// cancelled the query, which is not a fault.
func TestSweepLogsAFailureUnlessStopping(t *testing.T) {
	m, st, _ := setup(false)
	st.err = errors.New("disk on fire")
	log, buf := sweepLog()
	m.Sweep(context.Background(), log)
	if !strings.Contains(buf.String(), `"level":"ERROR"`) || !strings.Contains(buf.String(), "disk on fire") {
		t.Errorf("the failure was not logged: %s", buf.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	log, buf = sweepLog()
	m.Sweep(ctx, log)
	if strings.Contains(buf.String(), "ERROR") {
		t.Errorf("a cancelled sweep logged an error: %s", buf.String())
	}
}
