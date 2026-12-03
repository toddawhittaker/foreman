package game

import (
	"fmt"
	"testing"
)

// A start that a stop overtook before it began did nothing, so it counts
// as refused, like a busy world, not as failed (SPEC 7.13, 24.6).
func TestStopBeforeStartCountsAsRefused(t *testing.T) {
	if !refusedBeforeOp(fmt.Errorf("start: %w", ErrCancelled)) {
		t.Error("a stop asked before the start began counts as failed")
	}
}
