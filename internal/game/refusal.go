package game

import (
	"context"
	"errors"
	"fmt"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// refusedActions names the audit action of each refusable action.
var refusedActions = map[string]string{
	AuditStart: AuditStartRefused, AuditRestart: AuditRestartRefused, AuditSwitch: AuditSwitchRefused,
	AuditUpdate: AuditUpdateRefused, AuditMods: AuditModsRefused,
	AuditRestore: AuditRestoreRefused, AuditRollback: AuditRollbackRefused,
}

// refusals are errors only a check makes before anything is done: the world
// or the game as it is refuses the action (SPEC 12.9). An error that can also
// come from inside an action, once it has begun, is not listed: such an
// error is a refusal only when the check before the action wraps it in a
// refusalError; world.ErrNewerFormat is one, which launchLocked and every
// world writer return too (SPEC 5.1). ErrSwitchUnsettled is left out on purpose: like a stop the
// game is not ready for, it is audited as the switch, which then failed.
var refusals = []error{
	// Switch (SPEC 7.8, 7.9).
	ErrSwitchSame, ErrSwitchNotActive, ErrSwitchNoTarget, ErrSwitchTargetRunning,
	ErrSwitchNoActive, ErrSwitchUnreadable, ErrSwitchNewer, ErrSwitchBusy,
	// Update target (SPEC 10.3).
	world.ErrVersionUnsupported, world.ErrVersionNotNewer,
	// Mod change (SPEC 9.4).
	world.ErrModsChanged, ErrNoModFetcher,
}

// refusalError marks an error a check made before anything was done. The
// same error from inside an action, such as ErrRCONUnreachable from a
// stop's save, is that action failing.
type refusalError struct{ err error }

func (e *refusalError) Error() string { return e.err.Error() }
func (e *refusalError) Unwrap() error { return e.err }

// Refusal marks err as found by a check before an action began, as
// checkFailed marks the pre-start check before a start; IsRefusal then
// reports it. The pages' tests use it to stand in for such a result.
func Refusal(err error) error { return &refusalError{err} }

// stopRefusal marks the error of the check an update or mod change makes,
// before it begins, that its stop would go ahead: a paused game, one RCON
// cannot reach, one not yet in game, or a container Foreman did not make.
// Any other error, such as Docker failing, is returned as it is.
func stopRefusal(err error) error {
	for _, r := range []error{ErrPaused, ErrRCONUnreachable, ErrNotReady, ErrForeign} {
		if errors.Is(err, r) {
			return &refusalError{err}
		}
	}
	return err
}

// refuseIfStopWould is the check every operation that stops the game makes
// before it writes its audit entry and begins (ADR 0039): would its stop
// refuse, and, while the game runs, would the start after it find no
// network. It returns nil when the operation may go ahead. A game the stop
// would refuse is a refusal (stopRefusal); no game to stop is none. A fault,
// such as Docker failing, is audited as the action, which then failed
// (checkFailed). A restore and a rollback record theirs as
// restore-refused and rollback-refused (SPEC 12.9); their other refusals,
// made before this check, stay unaudited.
func (c *Controller) refuseIfStopWould(ctx context.Context, by Actor, action, id, detail string) error {
	err := c.stopWouldRefuse(ctx, id)
	if err == nil {
		err = c.startWouldFindNoNetwork(ctx, id)
	}
	return c.stopCheckFailed(ctx, by, action, id, detail, err)
}

// stopCheckFailed records err, from refuseIfStopWould's checks, as
// refuseIfStopWould says. It returns nil for a nil err.
func (c *Controller) stopCheckFailed(ctx context.Context, by Actor, action, id, detail string, err error) error {
	if err == nil {
		return nil
	}
	if _, audited := refusedActions[action]; !audited && IsRefusal(err) {
		return err
	}
	return c.checkFailed(ctx, by, action, id, detail, err)
}

// stopWouldRefuse is the first of refuseIfStopWould's checks, unrecorded:
// whether the stop would refuse the game as it is.
func (c *Controller) stopWouldRefuse(ctx context.Context, id string) error {
	if _, err := c.planStop(ctx, c.world(id)); err != nil && !errors.Is(err, ErrNotRunning) {
		return stopRefusal(err)
	}
	return nil
}

// startWouldFindNoNetwork is the second, unrecorded: whether a running
// game, started again, would find no network. Only a game started again
// joins the network. An update runs its pre-start check between the two,
// so its problems win over the network's, as before ADR 0039.
func (c *Controller) startWouldFindNoNetwork(ctx context.Context, id string) error {
	if IsRunning(c.Status(id).State) {
		if _, err := c.gameNetwork(ctx); err != nil {
			return err
		}
	}
	return nil
}

// IsRefusal reports whether err is a check refusing the world as it is,
// rather than a fault such as Docker or the disk failing: an archived world,
// a refusalError, or one of refusals. A *PrecheckError is a refusal only
// when checkFailed wraps it, from the check before an action begins; the
// check after a stop, a snapshot or new files is the action failing. It is
// the one test both the audit log and the pages use (SPEC 12.9, 17.9).
func IsRefusal(err error) bool {
	if isArchived(err) {
		return true
	}
	if _, ok := errors.AsType[*refusalError](err); ok {
		return true
	}
	for _, r := range refusals {
		if errors.Is(err, r) {
			return true
		}
	}
	return false
}

// checkFailed handles an error from the checks a start, restart or switch
// runs before it does anything. A refusal is recorded as such, the pre-start
// check's among them; any other error is audited as the action itself,
// which then failed. The caller's preOp counts it.
func (c *Controller) checkFailed(ctx context.Context, by Actor, action, id, detail string, err error) error {
	if _, ok := errors.AsType[*PrecheckError](err); ok && !IsRefusal(err) {
		err = Refusal(err)
	}
	if IsRefusal(err) {
		return c.refused(ctx, by, action, id, detail, err)
	}
	if aerr := c.audit(ctx, by, action, id, detail); aerr != nil {
		// Only the audit fault is returned, so the check's own is logged.
		c.log.Error("a check before the action failed, and so did its audit entry", "world", id, "action", action, "error", err)
		return aerr
	}
	return err
}

// refused records a start, restart or switch that the checks refused before
// anything was done: one log line and one audit entry, each with the
// reason, under the action's own refused name (SPEC 12.9). The reason is the
// refusal's text, which names problems and never a secret. It returns err;
// the caller's preOp counts it.
func (c *Controller) refused(ctx context.Context, by Actor, action, id, detail string, err error) error {
	reason := err.Error()
	if detail != "" {
		reason = detail + ": " + reason
	}
	c.log.Warn(action+" refused", "world", id, "user", by.Username, "token", by.Token, "reason", reason)
	if aerr := c.audit(ctx, by, refusedActions[action], id, reason); aerr != nil {
		c.log.Error("could not record the refusal in the audit log", "world", id, "action", action, "error", aerr)
	}
	return err
}

// audit records an action. When it cannot, the action does not go ahead,
// so nothing is done that the audit log does not show (SPEC 12.9).
func (c *Controller) audit(ctx context.Context, by Actor, action, id, detail string) error {
	err := c.auditLog.AddAudit(ctx, store.AuditEntry{
		Time: c.now(), UserID: by.UserID, Username: by.Username, TokenName: by.Token,
		Action: action, WorldID: id, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("could not record this in the audit log, so it was not done: %w", err)
	}
	return nil
}
