package game

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// SPEC 7.12: a scheduled restart runs only when nobody is online. A player
// who joins after the schedule's last look, before the warning ends, is
// found by the stop itself as the warning ends: it is called off before
// anything is saved or stopped, and the players are told so in chat.
func TestCancelIfOnlineCallsOffAStopSomeoneJoined(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Late join")
	r.start(id)
	cid := r.container(id).ID

	// The warning is short so the test is; the join comes as it begins,
	// with nobody online at the stop's first look.
	done := r.inCountdown(id, func() error {
		return r.c.Restart(context.Background(), id, Actor{Username: "restart schedule"},
			StopOptions{Countdown: time.Second, WarnEmpty: true, OnlyRunning: true, CancelIfOnline: true}, StartOptions{})
	})
	r.joinBob(id)
	err := r.waitDone(done)
	if je, ok := errors.AsType[*StopJoinedError](err); !ok || je.Player != "bob" {
		t.Fatalf("restart = %v, want a StopJoinedError naming bob", err)
	}
	if !errors.Is(err, ErrStopCancelled) {
		t.Errorf("restart = %v, want it to be ErrStopCancelled too", err)
	}
	r.requireNothingStopped(id, cid)
	if !slices.Contains(r.commands(id), cancelledText) {
		t.Errorf("players were not told the stop was off; commands %q", r.commands(id))
	}
}

// With nobody online as the warning ends, the restart goes ahead.
func TestCancelIfOnlineRestartsAnEmptyServer(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Empty")
	r.start(id)
	err := r.c.Restart(context.Background(), id, admin,
		StopOptions{Countdown: 10 * time.Millisecond, WarnEmpty: true, OnlyRunning: true, CancelIfOnline: true}, StartOptions{})
	if err != nil {
		t.Fatalf("restart = %v", err)
	}
	if !slices.Contains(r.commands(id), "/server-save") {
		t.Error("the empty server was not saved and restarted")
	}
}
