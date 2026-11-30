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
	w.seenRestarts, w.expectRunning, w.stopping = 3, true, true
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
		"expectRunning":  !w.expectRunning,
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
		"stopping":      w.stopping,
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

// Taking on a container clears the crash history, the time of the last
// crash too, and the stop marks, as a start does: the crash was another
// container's, and a crash of the one taken on would show that time
// (SPEC 3.8, 8.7).
func TestAttachClearsTheCrashHistory(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Taken on")
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	w := r.c.world(id)
	w.mu.Lock()
	w.lastCrash, w.crashes, w.crashLoop, w.crashedRun = t0, []time.Time{t0}, true, true
	w.stopping, w.expectRunning = true, false
	w.run = runState{inGame: true, save: "a.zip"}
	w.evState = StateRunning
	ops := w.ops
	w.mu.Unlock()
	r.c.attach(w, docker.Container{ID: "other", State: docker.State{Status: "exited"}}, ops)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.lastCrash.IsZero() {
		t.Errorf("last crash %v kept from the container before, want none", w.lastCrash)
	}
	if w.crashes != nil || w.crashLoop || w.crashedRun {
		t.Errorf("crashes %v, crash loop %v, crashed run %v; want all cleared", w.crashes, w.crashLoop, w.crashedRun)
	}
	if w.stopping || w.expectRunning {
		t.Errorf("stopping %v, expect running %v; want neither for an exited container", w.stopping, w.expectRunning)
	}
	if w.run != (runState{}) || w.evState != "" {
		t.Errorf("run %+v, event state %q; want both cleared", w.run, w.evState)
	}
}

// The facts of a run are shown only beside the container that ran it. A
// container that could not be taken on, after the last one was forgotten,
// is up but is not the one those facts describe (SPEC 7.2, 8.7).
func TestStatusShowsRunFactsOnlyBesideTheirContainer(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Facts")
	w := r.c.world(id)
	w.mu.Lock()
	w.containerID, w.dockerStatus = "cid", "running"
	w.gameVersion, w.image, w.run = "2.0.77", "img:2.0.77", runState{inGame: true, save: "a.zip"}
	w.mu.Unlock()
	if st := r.c.Status(id); st.GameVersion != "2.0.77" || st.Image != "img:2.0.77" || st.Save != "a.zip" {
		t.Fatalf("a running container's facts not shown: %q %q %q", st.GameVersion, st.Image, st.Save)
	}
	w.mu.Lock()
	old := r.c.dropContainerLocked(w)
	// The next look finds another container up that could not be taken on.
	w.dockerStatus = "running"
	w.mu.Unlock()
	closeRCON(old)
	if st := r.c.Status(id); st.GameVersion != "" || st.Image != "" || st.Save != "" {
		t.Errorf("the forgotten container's facts shown beside another: version %q, image %q, save %q", st.GameVersion, st.Image, st.Save)
	}
}
