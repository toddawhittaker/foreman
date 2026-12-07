package game

import (
	"fmt"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// A start that a stop overtook before it began did nothing, so it counts
// as refused, like a busy world, not as failed (SPEC 7.13, 24.6).
func TestStopBeforeStartCountsAsRefused(t *testing.T) {
	if !refusedBeforeOp(fmt.Errorf("start: %w", ErrCancelled)) {
		t.Error("a stop asked before the start began counts as failed")
	}
}

// The checks every action makes first refuse it, and the scheduled restart
// reads them so too; a forced stop is a refusal only before a start began,
// so the test a caller asks of an action's result leaves it out (SPEC 7.12,
// 24.6).
func TestRefusedBeforeOpIsTheOneTest(t *testing.T) {
	for _, err := range []error{world.ErrBusy, NotActiveError{Name: "w"}, ErrCountdown, world.ErrNoSnapshot, world.ErrNoRollback, ErrSwitchSame} {
		if !RefusedBeforeOp(err) || !refusedBeforeOp(err) {
			t.Errorf("%v is not counted as refused", err)
		}
	}
	if RefusedBeforeOp(ErrCancelled) {
		t.Error("a forced stop reads as refused from an action's result")
	}
}

// An operation runs while there is one and it has not finished.
func TestOperationRunning(t *testing.T) {
	var none *Operation
	for _, tc := range []struct {
		op   *Operation
		want bool
	}{{none, false}, {&Operation{}, true}, {&Operation{Done: true}, false}} {
		if got := tc.op.Running(); got != tc.want {
			t.Errorf("%+v.Running() = %t, want %t", tc.op, got, tc.want)
		}
	}
}
