package web

import (
	"errors"
	"maps"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

// serverActionWords are the words each Server action is named by, on the
// Server page, the Worlds list's busy note and the audit log (SPEC 7, 12.9,
// 17.9). An empty key means the action has none of that kind.
var serverActionWords = []struct {
	action                         string
	heading, failed                string
	other, cancelled, cancelledSay string
	done, doneSay, busy, audit     string
}{
	{game.AuditStart, "server.op.start", "server.op.start_failed", "server.other.start",
		"server.cancelled.action", "server.cancelled.action_short", "", "", "worlds.busy.action.start", "audit.action.start"},
	{game.AuditStop, "server.op.stop", "server.op.stop_failed", "server.other.stop",
		"server.cancelled.stop", "server.cancelled.stop_short", "", "", "worlds.busy.action.stop", "audit.action.stop"},
	{game.AuditRestart, "server.op.restart", "server.op.restart_failed", "server.other.restart",
		"server.cancelled.restart", "server.cancelled.restart_short", "", "", "worlds.busy.action.restart", "audit.action.restart"},
	{game.AuditForceStop, "server.op.other", "server.op.other_failed", "server.other.force_stop",
		"server.cancelled.action", "server.cancelled.action_short", "", "", "worlds.busy.action.force_stop", "audit.action.force-stop"},
	{game.AuditImageDownload, "server.op.other", "server.op.other_failed", "server.other.download",
		"server.cancelled.action", "server.cancelled.action_short", "", "", "worlds.busy.action.image_download", "audit.action.image-download"},
	{game.AuditRestore, "server.op.restore", "server.op.restore_failed", "server.other.restore",
		"server.cancelled.restore", "server.cancelled.restore_short", "server.done.restore", "server.done.restore_short",
		"worlds.busy.action.restore", "audit.action.restore"},
	{game.AuditSwitch, "server.op.switch", "server.op.switch_failed", "server.other.switch",
		"server.cancelled.switch", "server.cancelled.switch_short", "server.done.switch", "server.done.switch_short",
		"worlds.busy.action.switch", "audit.action.switch"},
	{game.AuditUpdate, "server.op.update", "server.op.update_failed", "server.other.update",
		"server.cancelled.update", "server.cancelled.update_short", "server.done.update", "server.done.update_short",
		"worlds.busy.action.update", "audit.action.game-update"},
	{game.AuditRollback, "server.op.rollback", "server.op.rollback_failed", "server.other.rollback",
		"server.cancelled.rollback", "server.cancelled.rollback_short", "server.done.rollback", "server.done.rollback_short",
		"worlds.busy.action.rollback", "audit.action.rollback"},
	{actionSnapshot, "server.op.other", "server.op.other_failed", "server.other.snapshot",
		"server.cancelled.action", "server.cancelled.action_short", "server.done.snapshot", "server.done.snapshot_short",
		"worlds.busy.action.snapshot", "audit.action.snapshot"},
	{game.AuditMods, "server.op.mods", "server.op.mods_failed", "server.other.mods",
		"server.cancelled.mods", "server.cancelled.mods_short", "mods.done", "server.done.mods_short",
		"worlds.busy.action.mods", "audit.action.mods"},
	// An action the page does not know has the general words.
	{"unknown", "server.op.other", "server.op.other_failed", "server.other.action",
		"server.cancelled.action", "server.cancelled.action_short", "", "", "worlds.busy.action.other", ""},
}

// Each Server action keeps its words wherever it is named: the step list's
// heading, an aside's error, a cancelled countdown, the Done message and
// what a live page reads out, the busy note and the audit log.
func TestServerActionWords(t *testing.T) {
	for _, w := range serverActionWords {
		var got struct {
			heading, failed                string
			other, cancelled, cancelledSay string
			done, doneSay, busy, audit     string
		}
		p := ServerPage{Status: game.Status{Operation: &game.Operation{Action: w.action}}}
		got.heading = p.OperationHeading().Key
		p.Status.Operation = &game.Operation{Action: w.action, Done: true, Error: "it broke"}
		got.failed = p.OperationHeading().Key
		got.other = otherError(w.action, i18n.M("server.error.unfinished")).Key
		cp := ServerPage{HaveResult: true, Result: actionResult{Action: w.action, Err: game.ErrStopCancelled}}
		got.cancelled = cp.Done().Key
		_, short := cancelledMsg(w.action)
		got.cancelledSay = short.Key
		dp := ServerPage{HaveResult: true, Result: actionResult{Action: w.action}}
		got.done = dp.Done().Key
		if !dp.Done().IsZero() {
			got.doneSay = resultAnnouncement(dp).Key
		}
		busy := busyText(&game.Operation{Action: w.action}, func(id string) string { return id })
		if a, ok := busy.Args["action"].(i18n.Msg); ok {
			got.busy = a.Key
		}
		got.audit = auditActionWords[w.action].Key
		want := got
		want.heading, want.failed, want.other = w.heading, w.failed, w.other
		want.cancelled, want.cancelledSay = w.cancelled, w.cancelledSay
		want.done, want.doneSay, want.busy, want.audit = w.done, w.doneSay, w.busy, w.audit
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", w.action, got, want)
		}
	}
}

// The errors above do not name the action; a failed result has no Done.
func TestServerActionFailedHasNoDone(t *testing.T) {
	for _, w := range serverActionWords {
		p := ServerPage{HaveResult: true, Result: actionResult{Action: w.action, Err: errors.New("it broke")}}
		if d := p.Done(); !d.IsZero() {
			t.Errorf("%s: a failure has the Done %s", w.action, d.Key)
		}
	}
}

// Every Server action fills every column of the table, each with words in
// the catalogue, so adding an action is adding one row (SPEC 22.3). Only an
// action whose page shows what it did has no Done, and then nothing to read
// out for it either.
func TestServerActionTable(t *testing.T) {
	rows := maps.Clone(serverActions)
	rows["(other)"] = otherAction
	for action, a := range rows {
		cols := map[string]i18n.Msg{"heading": a.heading, "failed": a.failed, "refused": a.refused, "other": a.other,
			"cancelled": a.cancelled, "cancelledSay": a.cancelledSay, "busy": a.busy}
		if action != "(other)" {
			cols["audit"] = a.audit
		}
		if a.done != nil || !a.doneSay.IsZero() {
			cols["doneSay"] = a.doneSay
			if a.done == nil {
				t.Errorf("%s: reads out a Done it does not show", action)
			}
		}
		for col, m := range cols {
			if m.IsZero() {
				t.Errorf("%s: no %s words", action, col)
				continue
			}
			// The i18n check holds every language to English's keys.
			if i18n.English.Format(i18n.Msg{Key: m.Key}) == m.Key {
				t.Errorf("%s: %s: %s is in no catalogue", action, col, m.Key)
			}
		}
	}
	// The table is every action server control runs, and the snapshot.
	for _, action := range []string{game.AuditStart, game.AuditStop, game.AuditRestart, game.AuditForceStop,
		game.AuditImageDownload, game.AuditRestore, game.AuditSwitch, game.AuditUpdate, game.AuditRollback,
		actionSnapshot, game.AuditMods} {
		if _, ok := serverActions[action]; !ok {
			t.Errorf("%s has no row", action)
		}
	}
}
