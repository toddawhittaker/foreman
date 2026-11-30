package game

import (
	"context"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/rcon"
	"github.com/toddawhittaker/foreman/internal/secret"
)

// These pin what each reset of a world's record clears and what it keeps,
// so a change to how the record is laid out cannot quietly change either
// (SPEC 7, 8.7, 8.9).

// Forgetting a container clears what was known of it, and keeps the crash
// history, the stop marks, the run and the facts the next container
// replaces.
func TestDropContainerForgetsOnlyTheContainer(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cancelled := false
	rc := &rcon.Client{}
	done := make(chan struct{})
	pw := secret.New("hunter2")
	// Set field by field, so the test holds however worldRun groups them.
	w := &worldRun{}
	w.containerID, w.logMark, w.dockerStatus, w.startedAt = "cid", 7, "running", t0
	w.seenRestarts, w.intent = 3, intentStopping
	w.crashLoop, w.crashStopping, w.crashes, w.lastCrash, w.crashedRun = true, true, []time.Time{t0}, t0, true
	w.oomKilled, w.exitAt, w.lastDie = true, t0, t0
	w.crashLog, w.runStarts = &crashLog{mark: 2}, []runStart{{mark: 1, at: t0}}
	w.run, w.save = runState{inGame: true, save: "a.zip"}, saveCount{starts: 2, ends: 1}
	w.rc, w.secrets, w.noSecrets = rc, []secret.Secret{pw}, true
	w.gameVersion, w.image, w.usage = "2.0.77", "img", usage{ok: true, cpu: 1}
	w.lanUnpublished = "lan"
	w.following, w.followGen, w.followCancel, w.followDone = true, 4, func() { cancelled = true }, done
	w.followedRun, w.lastLineAt = t0, t0
	w.evState = StateRunning
	got := (&Controller{}).dropContainerLocked(w)
	if got != rc {
		t.Error("the container's RCON connection was not handed back")
	}
	if !cancelled {
		t.Error("the log follower was not ended")
	}
	cleared := map[string]bool{
		"containerID":    w.containerID == "",
		"dockerStatus":   w.dockerStatus == "",
		"startedAt":      w.startedAt.IsZero(),
		"oomKilled":      !w.oomKilled,
		"exitAt":         w.exitAt.IsZero(),
		"lastDie":        w.lastDie.IsZero(),
		"crashLog":       w.crashLog == nil,
		"runStarts":      w.runStarts == nil,
		"rc":             w.rc == nil,
		"noSecrets":      !w.noSecrets,
		"usage":          w.usage == usage{},
		"lanUnpublished": w.lanUnpublished == "",
		"following":      !w.following,
		"followCancel":   w.followCancel == nil,
		"followedRun":    w.followedRun.IsZero(),
		"lastLineAt":     w.lastLineAt.IsZero(),
	}
	for name, ok := range cleared {
		if !ok {
			t.Errorf("%s was not cleared", name)
		}
	}
	kept := map[string]bool{
		"logMark":       w.logMark == 7,
		"seenRestarts":  w.seenRestarts == 3,
		"secrets":       len(w.secrets) == 1,
		"gameVersion":   w.gameVersion == "2.0.77",
		"image":         w.image == "img",
		"intent":        w.intent == intentStopping,
		"crashLoop":     w.crashLoop,
		"crashStopping": w.crashStopping,
		"crashes":       len(w.crashes) == 1,
		"lastCrash":     w.lastCrash.Equal(t0),
		"crashedRun":    w.crashedRun,
		"run":           w.run == runState{inGame: true, save: "a.zip"},
		"save":          w.save == saveCount{starts: 2, ends: 1},
		"followGen":     w.followGen == 4,
		"followDone":    w.followDone == done,
		"evState":       w.evState == StateRunning,
	}
	for name, ok := range kept {
		if !ok {
			t.Errorf("%s was not kept", name)
		}
	}
	// A game that should run has nothing left to crash once its container
	// is forgotten.
	w.intent = intentRunning
	(&Controller{}).dropContainerLocked(w)
	if w.intent != intentIdle {
		t.Errorf("intent %v after forgetting the container of a game that should run, want idle", w.intent)
	}
}

// A start clears the crash history of the last container, the time of its
// last crash too (SPEC 8.7).
func TestStartClearsTheLastCrash(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Crash then start")
	r.start(id)
	if err := r.game.Crash(ContainerName(id), 0, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !r.c.Status(id).LastCrash.IsZero() }, "the crash to be seen")
	r.waitState(id, StateRunning)
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	r.start(id)
	if st := r.c.Status(id); !st.LastCrash.IsZero() {
		t.Errorf("last crash %v after a start, want none", st.LastCrash)
	}
	if n := r.crashCount(id); n != 0 {
		t.Errorf("%d crashes kept after a start, want 0", n)
	}
}

// Taking on a container clears the crash history and the stop marks but
// keeps the time of the last crash (SPEC 3.8, 8.7).
func TestAttachKeepsOnlyTheLastCrash(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Taken on")
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	w := r.c.world(id)
	w.mu.Lock()
	w.lastCrash, w.crashes, w.crashLoop, w.crashedRun = t0, []time.Time{t0}, true, true
	w.intent = intentStopping
	w.run = runState{inGame: true, save: "a.zip"}
	w.evState = StateRunning
	ops := w.ops
	w.mu.Unlock()
	r.c.attach(w, docker.Container{ID: "other", State: docker.State{Status: "exited"}}, ops)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.lastCrash.Equal(t0) {
		t.Errorf("last crash %v, want %v kept", w.lastCrash, t0)
	}
	if w.crashes != nil || w.crashLoop || w.crashedRun {
		t.Errorf("crashes %v, crash loop %v, crashed run %v; want all cleared", w.crashes, w.crashLoop, w.crashedRun)
	}
	if w.intent != intentIdle {
		t.Errorf("intent %v; want idle for an exited container", w.intent)
	}
	if w.run != (runState{}) || w.evState != "" {
		t.Errorf("run %+v, event state %q; want both cleared", w.run, w.evState)
	}
}
