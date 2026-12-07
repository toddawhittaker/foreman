package game

import (
	"context"
	"slices"
	"testing"
)

// SPEC 7.6, 8.7: a start whose first look finds the game already
// restarting has no RCON address to reach it by. When Docker's restart
// policy then brings the game up and it goes in game, Foreman reaches it
// over RCON, so a stop warns, saves and stops it as any stop does, and
// does not ask for Force stop.
func TestGameBackFromACrashAtStartIsReachedOverRCON(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Back by itself")
	name := ContainerName(id)
	r.game.SetCrashLoopFromNextStart(name)
	r.game.HoldRestarts(name, true)
	if err := r.c.Start(context.Background(), id, admin, StartOptions{}); err == nil {
		t.Fatal("a start whose game crashed while loading reported success")
	}
	if cs := r.container(id); cs.Status != "restarting" {
		t.Fatalf("container %s after the failed start, want restarting", cs.Status)
	}
	r.game.SetCrashLoop(name, false)
	r.game.HoldRestarts(name, false)
	w := r.c.world(id)
	eventually(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.dockerStatus == "running" && w.run.inGame
	}, "the restarted game to be in game")
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !slices.Contains(r.commands(id), "/server-save") {
		t.Errorf("the stop did not save; commands %v", r.commands(id))
	}
	if cs := r.container(id); cs.Status != "exited" {
		t.Errorf("container %s after the stop, want exited", cs.Status)
	}
}
