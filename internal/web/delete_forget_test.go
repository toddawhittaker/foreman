package web

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.2 makes a world's id from its name, so a world made after a delete
// can get the deleted world's id. The delete forgets what the controller
// and the web layer keep by that id, so the new world's pages show none of
// the old world's results, console replies, portal marks, player result or
// last operation (#1153).
func TestDeleteForgetsTheWorldsStateForANewWorldOfTheSameID(t *testing.T) {
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}})
	var ctrl *game.Controller
	hn := newHarnessWith(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		ctrl, _ = startController(t, fake.Host(), worlds, st, &syncBuffer{})
		return ctrl
	})
	s := hn.h.(*Handler).srv
	c := hn.signIn()
	_, id := hn.seedTwo()

	// The controller's last operation on the world: a restore of a stopped
	// world, which only swaps its files.
	snap, err := hn.worlds.TakeSnapshot(id, "Manual", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Restore(t.Context(), id, game.Actor{Username: "admin"}, snap.Name, game.StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if ctrl.Status(id).Operation == nil {
		t.Fatal("the restore left no operation, so the test shows nothing")
	}
	// The web layer's own records of the world.
	s.runs.mu.Lock()
	s.runs.results[id] = actionResult{Action: game.AuditRestore, Err: errors.New("old failure"), At: time.Now()}
	s.runs.asides[id] = []actionResult{{Action: game.AuditStop, Err: errors.New("old aside")}}
	s.runs.cancelled[id] = true
	s.runs.toasted[id] = map[string]toastMark{"old": {At: 1, Page: 1}}
	s.runs.mu.Unlock()
	s.console.add(id, consoleEntry{Command: "/old", Reply: "old reply"})
	s.playerResults.put(1, PlayerResult{WorldID: id, WorldName: "Second", Name: "old-player"})
	s.playerResults.put(2, PlayerResult{WorldID: "other", Name: "kept"})
	if s.marks != nil {
		s.marks.mu.Lock()
		s.marks.byWorld[id] = &marksEntry{failed: true}
		s.marks.mu.Unlock()
	}

	rec := hn.post(deletePath(id), url.Values{"confirm_name": {"Second"}}, withCookie(c))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d\n%s", rec.Code, rec.Body)
	}
	// The id is free again once nothing on disk holds it: the world gone
	// for good and its empty snapshot folder cleared away.
	if err := hn.worlds.DeleteForGood(id, func(world.DeletedWorld) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(hn.worlds.Dirs().Snapshots, id)); err != nil {
		t.Fatal(err)
	}
	again, err := hn.worlds.Create(t.Context(), "Second", "2.0.72", false)
	if err != nil || again != id {
		t.Fatalf("the new world has id %q (%v), want %q", again, err, id)
	}

	if op := ctrl.Status(id).Operation; op != nil {
		t.Errorf("the controller kept the old world's operation: %+v", op)
	}
	s.runs.mu.Lock()
	_, res := s.runs.results[id]
	asides, cancelled, toasted := len(s.runs.asides[id]), s.runs.cancelled[id], len(s.runs.toasted[id])
	s.runs.mu.Unlock()
	if res || asides != 0 || cancelled || toasted != 0 {
		t.Errorf("kept: result %v, %d asides, cancelled %v, %d toast marks", res, asides, cancelled, toasted)
	}
	if got := s.console.list(id); len(got) != 0 {
		t.Errorf("kept %d console entries", len(got))
	}
	s.playerResults.mu.Lock()
	old, oldKept := s.playerResults.byUser[1]
	_, otherKept := s.playerResults.byUser[2]
	s.playerResults.mu.Unlock()
	if oldKept {
		t.Errorf("kept the player result %+v", old)
	}
	if !otherKept {
		t.Error("forgot another world's player result")
	}
	if s.marks != nil {
		s.marks.mu.Lock()
		e := s.marks.byWorld[id]
		s.marks.mu.Unlock()
		if e != nil {
			t.Errorf("kept the portal marks %+v", e)
		}
	}
	if page := hn.get(worldPath(id), withCookie(c)).Body.String(); strings.Contains(page, "old failure") || strings.Contains(page, "old-player") {
		t.Errorf("the new world's page shows the old world's state:\n%s", page)
	}
}
