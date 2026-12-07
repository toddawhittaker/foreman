package web

import (
	"context"
	"net/http"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The mod change helpers every Mods page uses: start a change, name its
// undo snapshot, and say whether a new world is ready (SPEC 9.13, 5.6).

// setupReady says a world shows as Ready rather than Unfinished: it waits
// for its first map and its map settings were saved at step 4, so the first
// start makes the map. A world with a save is neither (SPEC 5.6).
func setupReady(sum world.Summary, mapSaved bool) bool { return sum.Unfinished && mapSaved }

// ready gives setupReady's answer for sum without calling it, so the
// world's new_map is read only for an Unfinished world.
func (s *server) ready(ctx context.Context, sum world.Summary) bool {
	return sum.Unfinished && s.mapSettingsSaved(ctx, sum.ID)
}

// inFlow says a world is in the guided Generate: Unfinished and not yet
// Ready (SPEC 5.6). The Mods tab and the review show its step bar.
func inFlow(sum world.Summary, ready bool) bool { return sum.Unfinished && !ready }

// mapSettingsSaved says step 4 has been saved for the world, as its
// new_map records (SPEC 5.6). A world saved before new_map recorded it has
// only the save's audit log entry (SPEC 12.9). A world that cannot be read
// says no, so Continue shows step 3, which can be skipped.
func (s *server) mapSettingsSaved(ctx context.Context, id string) bool {
	meta, err := s.worlds.Meta(id)
	if err != nil {
		s.log.Warn("read the world's new map", "world", id, "error", err)
		return false
	}
	if meta.NewMap != nil && meta.NewMap.Saved {
		return true
	}
	list, err := s.store.ListAudit(ctx, store.AuditFilter{Action: AuditNewMap, WorldID: id, Limit: 1})
	if err != nil {
		s.log.Warn("read the audit log", "world", id, "error", err)
		return false
	}
	return len(list) > 0
}

// applyMods runs one mod change in the background (SPEC 9.13). The
// Server page follows the active world's; the Mods tab any other world's.
// The result names the "Before mod change" snapshot, for undo. It reports
// whether the change was started.
func (s *server) applyMods(w http.ResponseWriter, r *http.Request, u store.User, sum world.Summary, op game.ModOp, stop game.StopOptions, unused string, shown modResult) bool {
	return s.applyModsThen(w, r, u, sum, op, stop, unused, shown, nil)
}

// applyModsThen is applyMods that runs done when the change ended without
// an error, so a failed install keeps the picks it did not install (SPEC 9.14).
func (s *server) applyModsThen(w http.ResponseWriter, r *http.Request, u store.User, sum world.Summary, op game.ModOp, stop game.StopOptions, unused string, shown modResult, done func(context.Context)) bool {
	return s.beginTo(w, r, modResultPath(sum), []string{sum.ID}, true, s.modActionThen(sum.ID, actor(u), op, stop, unused, shown, done))
}

// modResultPath is where a mod change of sum shows its result: the Server
// page for the active world, the Mods tab for any other. Both say they follow
// the asking page's action, so a result the page's stream took is shown
// again (SPEC 9.13, 17.9).
func modResultPath(sum world.Summary) string {
	if sum.Active {
		return PathServerResult
	}
	return modsPath(sum.ID) + ownResultQuery
}

// modAction is a mod change's background work, for the Mods pages and the
// MCP tools alike; its result names the snapshot that undoes it.
func (s *server) modAction(id string, by game.Actor, op game.ModOp, stop game.StopOptions, unused string, shown modResult) func(ctx context.Context) actionResult {
	return s.modActionThen(id, by, op, stop, unused, shown, nil)
}

// modActionThen is modAction that runs done after a change that ended
// without an error.
func (s *server) modActionThen(id string, by game.Actor, op game.ModOp, stop game.StopOptions, unused string, shown modResult, done func(context.Context)) func(ctx context.Context) actionResult {
	newest := s.newestModSnapshot(id)
	run, inRun := s.worlds.ModRunSnapshot(id)
	return func(ctx context.Context) actionResult {
		err := s.game.ApplyMods(ctx, id, by, op, stop)
		if err == nil && done != nil {
			done(ctx)
		}
		if unused != "" {
			s.removeStaged(unused)
		}
		res := s.finish(id, game.AuditMods, err)
		res.Mods = shown
		res.Undo, res.Mods.Since = s.modUndoSnapshot(id, err, newest, run, inRun)
		return res
	}
}

// newestModSnapshot is the name of the world's newest "Before mod change"
// snapshot, or "".
func (s *server) newestModSnapshot(id string) string {
	list, err := s.worlds.Snapshots(id)
	if err != nil {
		s.log.Error("list snapshots", "world", id, "error", err)
		return ""
	}
	for _, sn := range list {
		if sn.Reason == world.ReasonMods {
			return sn.Name
		}
	}
	return ""
}
