package web

import (
	"maps"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

// serverAction is every word the pages name one Server action by (SPEC 7,
// 12.9, 17.9). Adding an action means adding one row to serverActions;
// TestServerActionTable checks each row fills every column.
type serverAction struct {
	// heading, failed and refused title the step list while the action
	// runs, after it failed, and after the checks refused it. An action the
	// checks never refuse has its failed words as refused.
	heading, failed, refused i18n.Msg
	// other says the action, asked for while another ran, did not finish;
	// its key takes the reason as "why".
	other i18n.Msg
	// cancelled says the action's stop countdown was cancelled, which
	// changed nothing, and cancelledSay is that for a screen reader (SPEC
	// 7.6).
	cancelled, cancelledSay i18n.Msg
	// done says what the finished action did when nothing else on the page
	// does, and doneSay is what a live page reads out for it; both are nil
	// or zero for an action whose page shows what it did.
	done    func(p ServerPage) i18n.Msg
	doneSay i18n.Msg
	// busy names the action in the note about what runs on a world.
	busy i18n.Msg
	// audit is the action in the audit log's words; zero for an action the
	// log does not record under this name.
	audit i18n.Msg
}

// otherAction is the row of an action the table does not know.
var otherAction = serverAction{
	heading: i18n.M("server.op.other"), failed: i18n.M("server.op.other_failed"), refused: i18n.M("server.op.other_failed"),
	other:     i18n.M("server.other.action"),
	cancelled: i18n.M("server.cancelled.action"), cancelledSay: i18n.M("server.cancelled.action_short"),
	busy: i18n.M("worlds.busy.action.other"),
}

// serverActions are the Server actions by their audit action.
var serverActions = map[string]serverAction{
	game.AuditStart: {
		heading: i18n.M("server.op.start"), failed: i18n.M("server.op.start_failed"), refused: i18n.M("server.op.start_refused"),
		other:     i18n.M("server.other.start"),
		cancelled: i18n.M("server.cancelled.action"), cancelledSay: i18n.M("server.cancelled.action_short"),
		busy: i18n.M("worlds.busy.action.start"), audit: i18n.M("audit.action.start"),
	},
	game.AuditStop: {
		heading: i18n.M("server.op.stop"), failed: i18n.M("server.op.stop_failed"), refused: i18n.M("server.op.stop_failed"),
		other:     i18n.M("server.other.stop"),
		cancelled: i18n.M("server.cancelled.stop"), cancelledSay: i18n.M("server.cancelled.stop_short"),
		busy: i18n.M("worlds.busy.action.stop"), audit: i18n.M("audit.action.stop"),
	},
	game.AuditRestart: {
		heading: i18n.M("server.op.restart"), failed: i18n.M("server.op.restart_failed"), refused: i18n.M("server.op.restart_refused"),
		other:     i18n.M("server.other.restart"),
		cancelled: i18n.M("server.cancelled.restart"), cancelledSay: i18n.M("server.cancelled.restart_short"),
		busy: i18n.M("worlds.busy.action.restart"), audit: i18n.M("audit.action.restart"),
	},
	game.AuditForceStop: {
		heading: i18n.M("server.op.other"), failed: i18n.M("server.op.other_failed"), refused: i18n.M("server.op.other_failed"),
		other:     i18n.M("server.other.force_stop"),
		cancelled: i18n.M("server.cancelled.action"), cancelledSay: i18n.M("server.cancelled.action_short"),
		busy: i18n.M("worlds.busy.action.force_stop"), audit: i18n.M("audit.action.force-stop"),
	},
	game.AuditImageDownload: {
		heading: i18n.M("server.op.other"), failed: i18n.M("server.op.other_failed"), refused: i18n.M("server.op.other_failed"),
		other:     i18n.M("server.other.download"),
		cancelled: i18n.M("server.cancelled.action"), cancelledSay: i18n.M("server.cancelled.action_short"),
		busy: i18n.M("worlds.busy.action.image_download"), audit: i18n.M("audit.action.image-download"),
	},
	game.AuditRestore: {
		heading: i18n.M("server.op.restore"), failed: i18n.M("server.op.restore_failed"), refused: i18n.M("server.op.restore_failed"),
		other:     i18n.M("server.other.restore"),
		cancelled: i18n.M("server.cancelled.restore"), cancelledSay: i18n.M("server.cancelled.restore_short"),
		done: func(ServerPage) i18n.Msg {
			return i18n.M("server.done.restore", "label", i18n.M("worlds.snapshot.label.before_restore"))
		},
		doneSay: i18n.M("server.done.restore_short"),
		busy:    i18n.M("worlds.busy.action.restore"), audit: i18n.M("audit.action.restore"),
	},
	game.AuditSwitch: {
		heading: i18n.M("server.op.switch"), failed: i18n.M("server.op.switch_failed"), refused: i18n.M("server.op.switch_refused"),
		other: i18n.M("server.other.switch"),
		// Its cancelled words name the worlds, which Done fills in.
		cancelled: i18n.M("server.cancelled.switch"), cancelledSay: i18n.M("server.cancelled.switch_short"),
		done: func(p ServerPage) i18n.Msg {
			return i18n.M("server.done.switch", "from", p.name(p.Result.From), "to", p.name(p.Result.Target),
				"label", i18n.M("worlds.snapshot.label.before_switch"))
		},
		doneSay: i18n.M("server.done.switch_short"),
		busy:    i18n.M("worlds.busy.action.switch"), audit: i18n.M("audit.action.switch"),
	},
	game.AuditUpdate: {
		heading: i18n.M("server.op.update"), failed: i18n.M("server.op.update_failed"), refused: i18n.M("server.op.update_refused"),
		other:     i18n.M("server.other.update"),
		cancelled: i18n.M("server.cancelled.update"), cancelledSay: i18n.M("server.cancelled.update_short"),
		done: func(ServerPage) i18n.Msg {
			return i18n.M("server.done.update", "label", i18n.M("worlds.snapshot.label.before_update"))
		},
		doneSay: i18n.M("server.done.update_short"),
		busy:    i18n.M("worlds.busy.action.update"), audit: i18n.M("audit.action.game-update"),
	},
	game.AuditRollback: {
		heading: i18n.M("server.op.rollback"), failed: i18n.M("server.op.rollback_failed"), refused: i18n.M("server.op.rollback_failed"),
		other:     i18n.M("server.other.rollback"),
		cancelled: i18n.M("server.cancelled.rollback"), cancelledSay: i18n.M("server.cancelled.rollback_short"),
		done: func(ServerPage) i18n.Msg {
			return i18n.M("server.done.rollback", "label", i18n.M("worlds.snapshot.label.before_restore"))
		},
		doneSay: i18n.M("server.done.rollback_short"),
		busy:    i18n.M("worlds.busy.action.rollback"), audit: i18n.M("audit.action.rollback"),
	},
	actionSnapshot: {
		heading: i18n.M("server.op.other"), failed: i18n.M("server.op.other_failed"), refused: i18n.M("server.op.other_failed"),
		other:     i18n.M("server.other.snapshot"),
		cancelled: i18n.M("server.cancelled.action"), cancelledSay: i18n.M("server.cancelled.action_short"),
		done: func(p ServerPage) i18n.Msg {
			return i18n.M("server.done.snapshot", "label", p.Result.Taken, "world", p.World.Name)
		},
		doneSay: i18n.M("server.done.snapshot_short"),
		busy:    i18n.M("worlds.busy.action.snapshot"), audit: i18n.M("audit.action.snapshot"),
	},
	game.AuditMods: {
		heading: i18n.M("server.op.mods"), failed: i18n.M("server.op.mods_failed"), refused: i18n.M("server.op.mods_refused"),
		other:     i18n.M("server.other.mods"),
		cancelled: i18n.M("server.cancelled.mods"), cancelledSay: i18n.M("server.cancelled.mods_short"),
		done:    func(p ServerPage) i18n.Msg { return modsDone(p.Result.Mods, p.World.Name) },
		doneSay: i18n.M("server.done.mods_short"),
		busy:    i18n.M("worlds.busy.action.mods"), audit: i18n.M("audit.action.mods"),
	},
}

// serverActionOf is action's row, or otherAction's.
func serverActionOf(action string) serverAction {
	if a, ok := serverActions[action]; ok {
		return a
	}
	return otherAction
}

// withServerActions is words with each Server action's audit words added.
func withServerActions(words map[string]i18n.Msg) map[string]i18n.Msg {
	out := maps.Clone(words)
	for action, a := range serverActions {
		out[action] = a.audit
	}
	return out
}
