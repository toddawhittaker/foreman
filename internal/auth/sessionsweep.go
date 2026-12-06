package auth

import (
	"context"
	"log/slog"
)

// Sweep deletes the sessions unused for longer than the idle limit and logs
// how many went. Lookup and Check already refuse them; this only keeps the
// table small (SPEC 12.8).
func (m *SessionManager) Sweep(ctx context.Context, log *slog.Logger) {
	n, err := m.store.DeleteSessionsIdleSince(ctx, m.now().Add(-m.idle))
	if err != nil {
		// Foreman stopping cancels ctx mid-query; that is not a fault.
		if ctx.Err() == nil {
			log.Error("sweep idle sessions", "error", err)
		}
		return
	}
	log.Debug("swept idle sessions", "count", n)
}
