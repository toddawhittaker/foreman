package game

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// countRealReads makes the rig's players read the real one, counting each
// call.
func (r *seedRig) countRealReads() {
	r.c.seeds.read = func(ctx context.Context, id string) (saveplayers.Basis, []byte, error) {
		r.mu.Lock()
		r.calls++
		r.mu.Unlock()
		return r.c.readSavePlayers(ctx, id)
	}
}

// SPEC 5.1, 8.14, 8.16: a stopped world a newer Foreman wrote whose mod list
// cannot be read has its failed read remembered, so the next page loads do
// not run it again for the same save.
func TestNewerFormatCorruptModListReadRunsOnce(t *testing.T) {
	r := newSeedRig(t)
	r.countRealReads()
	r.writeNewerFormat(r.id)
	list := filepath.Join(r.worldDir(r.id), world.ModsDir, world.ModListFile)
	if err := os.WriteFile(list, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		r.view()
		r.waitIdle()
	}
	if n := r.count(); n != 1 {
		t.Fatalf("%d players reads for one save, want 1", n)
	}
	if _, ok := r.record(); ok {
		t.Error("players.json was written into a newer Foreman's world")
	}
}

// SPEC 5.1, 8.16: a world made newer after the read's own check but before
// its result is written keeps nothing, and that read is remembered like any
// other that could not be kept, so page loads do not run it again.
func TestNewerFormatSwapBeforeTheWriteIsRemembered(t *testing.T) {
	r := newSeedRig(t)
	var once sync.Once
	r.c.seeds.beforeKeep = func(id string) { once.Do(func() { r.writeNewerFormat(id) }) }
	for range 3 {
		r.view()
		r.waitIdle()
	}
	if n := r.count(); n != 1 {
		t.Fatalf("%d players reads for one save, want 1", n)
	}
	if _, ok := r.record(); ok {
		t.Error("players.json was written into a newer Foreman's world")
	}
}

// SPEC 8.16: page loads and clicks racing on a newer Foreman's world share
// one memory of the unkept read. Run with -race.
func TestNewerFormatConcurrentViewsShareTheMemory(t *testing.T) {
	r := newSeedRig(t)
	r.writeNewerFormat(r.id)
	r.view()
	r.waitIdle()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 5 {
				if _, err := r.c.SavePlayers(context.Background(), r.id); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	r.waitIdle()
	if n := r.count(); n != 1 {
		t.Fatalf("%d players reads for one save, want 1", n)
	}
}

// SPEC 5.2, 8.16: forgetting a deleted world drops its memory of an unkept
// players read too, so a new world that gets the same id reads its own
// save's players.
func TestForgetWorldDropsTheUnkeptRead(t *testing.T) {
	r := newSeedRig(t)
	r.countRealReads()
	r.writeNewerFormat(r.id)
	list := filepath.Join(r.worldDir(r.id), world.ModsDir, world.ModListFile)
	if err := os.WriteFile(list, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.view()
	r.waitIdle()
	unkept := func() bool {
		r.c.seeds.mu.Lock()
		defer r.c.seeds.mu.Unlock()
		_, ok := r.c.seeds.unkept[r.id]
		return ok
	}
	if !unkept() {
		t.Fatal("the unkept read was not remembered, so the test shows nothing")
	}
	r.c.ForgetWorld(r.id)
	if unkept() {
		t.Error("the controller kept the deleted world's unkept players read")
	}
}
