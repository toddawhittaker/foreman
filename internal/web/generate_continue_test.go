package web

import (
	"context"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.6, 12.9: whether step 4 was saved is the world's own state, so
// Continue after a skipped step 3 opens step 4, and the world is Ready,
// even once audit pruning has removed the save's entry.
func TestStepFourSaveOutlivesTheAuditLog(t *testing.T) {
	g := newModsRig(t, true)
	id := g.unfinished20("Fresh")
	g.writeMod(id, "alpha", "1.0.0")
	s := g.h.(*Handler).srv
	ctx := context.Background()
	sum, err := g.worlds.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if s.ready(ctx, sum) || s.continuePath(ctx, sum) != flowModSettingsPath(id) {
		t.Fatalf("nothing saved yet: ready %v, Continue %s, want step 3", s.ready(ctx, sum), s.continuePath(ctx, sum))
	}
	if msg, err := s.saveNewMap(ctx, game.Actor{Username: "admin"}, sum, world.NewMapFiles{Preset: "rich-resources"}, MapForm{Preset: "rich-resources"}); err != nil || !msg.IsZero() {
		t.Fatalf("save: %v %v", msg, err)
	}
	if _, err := s.store.DeleteAuditBefore(ctx, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := len(g.audit()); got != 0 {
		t.Fatalf("%d audit entries left after pruning", got)
	}
	if !s.ready(ctx, sum) {
		t.Error("the world is not Ready once the audit log lost the save")
	}
	if got := s.continuePath(ctx, sum); got != newMapPath(id) {
		t.Errorf("Continue opens %s once the audit log lost the save, want step 4", got)
	}
}
