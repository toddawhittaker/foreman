package game

import (
	"errors"
	"slices"
	"time"

	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// opNames maps each operation's audit action to its name in
// foreman_operation_duration_seconds (SPEC 24.6). Every operation that
// runs through opRun is here.
var opNames = map[string]telemetry.Op{
	AuditStart: telemetry.OpStart, AuditStop: telemetry.OpStop, AuditRestart: telemetry.OpRestart,
	AuditSwitch: telemetry.OpSwitch, AuditUpdate: telemetry.OpUpdate, AuditRollback: telemetry.OpRollback,
	AuditMods: telemetry.OpMods, AuditRestore: telemetry.OpRestore,
}

// count records an ended operation: how long it took and how it ended, and
// for a start, a restart or a switch that starts the new world, a start of
// that world's game (SPEC 7.13, 24.6).
func (o *opRun) count(err error) {
	result := telemetry.ResultOf(err, IsRefusal)
	if op, ok := opNames[o.op.Action]; ok {
		telemetry.ObserveOperation(op, result, time.Since(o.began))
	}
	if id, ok := o.startsWorld(); ok {
		telemetry.GameStart(id, result)
	}
}

// startsWorld is the world whose game the operation starts, if it starts
// one. The operation has ended, so its steps no longer change.
func (o *opRun) startsWorld() (string, bool) {
	switch o.op.Action {
	case AuditStart, AuditRestart:
		return o.ws[0].id, true
	case AuditSwitch:
		starts := slices.ContainsFunc(o.op.Steps, func(s Step) bool { return s.Name == StepRCON })
		if o.op.Switch != nil && starts {
			return o.op.Switch.To, true
		}
	}
	return "", false
}

// countEarlyEnd records any action in opNames that its checks ended
// before any operation began, as refused or failed (SPEC
// 7.13). One the operation itself ended is counted by opRun.end instead.
// It took no time worth timing, so its duration is 0. A switch's start is
// counted by Switch, which knows the world it would start.
func (c *Controller) countEarlyEnd(action, id string, result telemetry.Result) {
	w := c.world(id)
	w.mu.Lock()
	inOp := w.opRun != nil
	w.mu.Unlock()
	if inOp {
		return
	}
	countNoOp(action, id, result)
}

// countBeforeOp records any action in opNames that returned err before
// its operation began, and before refused or checkFailed counted it
// (SPEC 7.13, 24.6): a busy world, one that is not the active world, or
// a restore's or rollback's own checks. Each is a
// check that changed nothing, so it counts as refused, as IsRefusal's
// refusals do; any other error, such as a disk fault, as failed.
func countBeforeOp(action, id string, err error) {
	countNoOp(action, id, telemetry.ResultOf(err, refusedBeforeOp))
}

// RefusedBeforeOp reports whether err, from an action, means a check
// refused it before its operation began, so nothing was done (SPEC 7.12,
// 7.13, 24.6): one of IsRefusal's refusals, or one of the checks every
// action makes first, which never come from inside an operation (a busy
// world, one that is not the active world, a countdown out of range, a
// snapshot or rollback that is not there). It is the one test of
// "refused" that the operation metrics and the scheduled restart's outcome
// both use. The pages keep IsRefusal, which these first checks answer
// before any result shows.
func RefusedBeforeOp(err error) bool {
	for _, r := range []error{world.ErrBusy, ErrWorldNotActive, ErrCountdown, world.ErrNoSnapshot, world.ErrNoRollback} {
		if errors.Is(err, r) {
			return true
		}
	}
	return IsRefusal(err)
}

// refusedBeforeOp reports whether err, returned before an operation
// began, counts as refused: RefusedBeforeOp's, and a forced stop asked
// before a start began, which did nothing (SPEC 7.13, 24.6). Only a
// start's checks end with ErrCancelled; from inside an operation it is a
// failure, so RefusedBeforeOp, which a caller asks of an action's result,
// leaves it out.
func refusedBeforeOp(err error) bool {
	return errors.Is(err, ErrCancelled) || RefusedBeforeOp(err)
}

// countNoOp records an action that ended before any operation began. It
// took no time worth timing, so its duration is 0.
func countNoOp(action, id string, result telemetry.Result) {
	if op, ok := opNames[action]; ok {
		telemetry.ObserveOperation(op, result, 0)
	}
	if action == AuditStart || action == AuditRestart {
		telemetry.GameStart(id, result)
	}
}
