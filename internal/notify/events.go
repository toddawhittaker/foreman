package notify

import (
	"strings"
	"time"
)

// Event is the stable id of something Foreman reports (SPEC 8.10). The ids
// are part of the generic webhook body, so they never change.
type Event string

// The events a webhook can be sent.
const (
	Start            Event = "start"
	Stop             Event = "stop"
	Crash            Event = "crash"
	CrashLoop        Event = "crash-loop"
	PlayerJoin       Event = "player-join"
	PlayerLeave      Event = "player-leave"
	ScheduledRestart Event = "scheduled-restart"
	LowDisk          Event = "low-disk"
	TokenExpiring    Event = "token-expiring" //nolint:gosec // an event id, not a credential
)

// Events lists every event in the order the page shows them.
var Events = []Event{Start, Stop, Crash, CrashLoop, PlayerJoin, PlayerLeave, ScheduledRestart, LowDisk, TokenExpiring}

// OffByDefault reports whether a new webhook starts with e turned off. A
// token reminder is off until an admin asks for it, because a webhook often
// posts to a channel players read (SPEC 8.10).
func (e Event) OffByDefault() bool { return e == TokenExpiring }

// Known reports whether e is one of Events.
func (e Event) Known() bool {
	for _, k := range Events {
		if e == k {
			return true
		}
	}
	return false
}

// RestartOutcome is how a scheduled restart ended, for ScheduledRestart
// (SPEC 7.12). The values are part of the generic webhook body.
type RestartOutcome string

// The outcomes of a scheduled restart.
const (
	RestartRan RestartOutcome = "ran"
	// RestartSkipped: players stayed online past the wait limit.
	RestartSkipped RestartOutcome = "skipped"
	// RestartFailed: the restart stopped the game and did not end with it
	// running again.
	RestartFailed RestartOutcome = "failed"
	// RestartRefused: a check refused the restart before it touched the
	// game, which kept running. Reason holds the check's id when it has one.
	RestartRefused RestartOutcome = "refused"
	// RestartCancelled: an admin pressed Cancel stop during its countdown.
	RestartCancelled RestartOutcome = "cancelled"
	// RestartMissed: Foreman was paused or stalled at the set time, as on a
	// suspended host, and woke too late to act; it is not made up.
	RestartMissed RestartOutcome = "missed"
)

// World names the world an event happened in.
type World struct {
	ID   string
	Name string
}

// Token names the API token a reminder is about. It never holds the secret.
type Token struct {
	Name    string
	Owner   string
	Expires time.Time
}

// Message is one event to send. Fields that do not belong to its event are
// left zero.
type Message struct {
	Event Event
	// Time is when it happened; Emit fills in the current time when zero.
	Time  time.Time
	World World
	// Player is who joined or left.
	Player string
	// Reason is the stable id of a crash's cause, when one is known.
	Reason string
	// Mod is the mod a crash's cause names, and OtherMod the second mod of
	// a clash between mods, by title, else by name. The sender keeps them
	// only once they match the world's installed mods, as the game's log is
	// untrusted (SPEC 8.7, 14.6).
	Mod, OtherMod string
	// ModVersion is the version a control-stage error gives Mod by, with
	// its title, for the sender's match only; the sender clears it.
	ModVersion string
	// OtherUnnamed says a clash names a second mod the world does not
	// have, so the text says "another mod".
	OtherUnnamed bool
	// Outcome is how a scheduled restart ended.
	Outcome RestartOutcome
	// FreeBytes is the free disk space, for LowDisk.
	FreeBytes uint64
	// Token is the token a TokenExpiring message is about. That event has
	// no world.
	Token Token
}

// eventsOff and parseEventsOff turn the set of events turned off into the
// stored text and back. Storing the ones turned off keeps an event added
// later on by default.
func eventsOff(on map[Event]bool) string {
	var off []string
	for _, e := range Events {
		if !on[e] {
			off = append(off, string(e))
		}
	}
	return strings.Join(off, ",")
}

func parseEventsOff(s string) map[Event]bool {
	off := map[Event]bool{}
	for _, part := range strings.Split(s, ",") {
		if part != "" {
			off[Event(part)] = true
		}
	}
	return off
}
