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

	// Nobody is online at the stop's first look; bob joins just after it,
	// so he is on when the warning ends, however long that takes here.
	r.game.JoinAfterNextOnlineAsk(ContainerName(id), "bob")
	done := make(chan error, 1)
	go func() {
		done <- r.c.Restart(context.Background(), id, Actor{Username: "restart schedule"},
			StopOptions{Countdown: 10 * time.Millisecond, WarnEmpty: true, OnlyRunning: true, CancelIfOnline: true}, StartOptions{})
	}()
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

// SPEC 14.8: a player chooses their own name. One named after the world's
// RCON password is masked where the stop shows it: in the countdown's
// player list and in the name the called-off stop gives the schedule,
// which the Server page shows.
func TestCancelIfOnlineMasksANameThatHoldsASecret(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Secret name")
	r.start(id)
	pw, err := r.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.game.Join(ContainerName(id), "x"+pw.Reveal()); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		ps, err := r.c.Players(context.Background(), id)
		return err == nil && len(ps) == 1
	}, "the player online")
	err = r.c.Restart(context.Background(), id, Actor{Username: "restart schedule"},
		StopOptions{Countdown: 10 * time.Millisecond, OnlyRunning: true, CancelIfOnline: true}, StartOptions{})
	je, ok := errors.AsType[*StopJoinedError](err)
	if !ok {
		t.Fatalf("restart = %v, want a StopJoinedError", err)
	}
	if je.Player != Mask {
		t.Errorf("the stop names %q, want the whole name replaced with %s", je.Player, Mask)
	}
	op := r.c.Status(id).Operation
	if op == nil || len(op.Players) != 1 {
		t.Fatalf("operation %+v, want the countdown's one player", op)
	}
	if op.Players[0].Name != Mask {
		t.Errorf("the countdown shows %q, want the whole name replaced with %s", op.Players[0].Name, Mask)
	}
}
