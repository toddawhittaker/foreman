package game

import (
	"context"
	"errors"
	"testing"

	"github.com/toddawhittaker/foreman/internal/rcon"
)

// SPEC 5.2 makes a world's id from its name, so a new world can get the id
// of one deleted before it. Once the deleted world is forgotten, the new
// one shows none of its log, last operation or crash (SPEC 7.1, 8.7).
func TestForgetWorldDropsTheRunRecord(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Reused")
	r.start(id)
	if err := r.game.Crash(ContainerName(id), 0, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !r.c.Status(id).LastCrash.IsZero() }, "the crash to be seen")
	r.waitState(id, StateRunning)
	if err := r.c.ForceStop(context.Background(), id, admin); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, StateStopped)
	if len(r.c.Lines(id)) == 0 {
		t.Fatal("the first world logged nothing, so the test shows nothing")
	}
	// The world is deleted: its container goes, then the controller is told.
	cid := r.container(id).ID
	if err := r.docker.RemoveContainer(context.Background(), cid, true); err != nil {
		t.Fatal(err)
	}
	r.c.ForgetWorld(id)

	st := r.c.Status(id)
	if st.Operation != nil {
		t.Errorf("last operation %+v kept for a new world with the same id", st.Operation)
	}
	if !st.LastCrash.IsZero() {
		t.Errorf("last crash %v kept for a new world with the same id", st.LastCrash)
	}
	if lines := r.c.Lines(id); len(lines) != 0 {
		t.Errorf("%d log lines kept for a new world with the same id", len(lines))
	}
	v, _, stop := r.c.Watch(id)
	stop()
	if len(v.Lines) != 0 || v.Status.Operation != nil {
		t.Errorf("a page watching the new world sees the old one: %d lines, operation %+v", len(v.Lines), v.Status.Operation)
	}
}

// Forgetting a world the controller never knew does nothing.
func TestForgetUnknownWorld(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	r.c.ForgetWorld("never-seen")
	if n := len(r.c.allRuns()); n != 0 {
		t.Errorf("%d records after forgetting an unknown world", n)
	}
}

// #1292: the RCON client of a forgotten world is retired, not just closed,
// so a later command can never dial whatever game now has its address.
func TestForgetWorldRetiresItsRCONClient(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Gone")
	r.start(id)
	r.waitState(id, StateRunning)
	w := r.c.world(id)
	w.mu.Lock()
	rc := w.rc
	w.mu.Unlock()
	if rc == nil {
		t.Fatal("a running world has no RCON client, so the test shows nothing")
	}
	r.c.ForgetWorld(id)
	if _, err := rc.Exec(context.Background(), "/version"); !errors.Is(err, rcon.ErrRetired) {
		t.Errorf("a command on the forgotten world's client: %v, want rcon.ErrRetired", err)
	}
}
