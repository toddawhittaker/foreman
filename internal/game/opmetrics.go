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

// preOp counts an action that returns before its operation began, by its
// checks or a fault, once and with a duration of 0, as refused or failed
// (SPEC 7.13, 24.6). Each entry point defers count on its named error and
// sets began as its operation begins; from then the operation counts
// itself (opRun.count).
type preOp struct {
	action string
	starts string // the world whose start the action would make, or ""
	began  bool
}

func (p *preOp) count(err *error) {
	// A success always begins its operation, so a nil error here is a
	// panic unwinding before it began: nothing to count as done.
	if p.began || *err == nil {
		return
	}
	result := telemetry.ResultOf(*err, refusedBeforeOp)
	if op, ok := opNames[p.action]; ok {
		telemetry.ObserveOperation(op, result, 0)
	}
	if p.starts != "" {
		telemetry.GameStart(p.starts, result)
	}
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
// began, counts as refused: RefusedBeforeOp's, and a forced or graceful
// stop asked before a start began, which did nothing (SPEC 7.13, 24.6).
// Only a start's checks end with ErrCancelled or StartStopAsked; from
// inside an operation either is a failure, so RefusedBeforeOp, which a
// caller asks of an action's result, leaves them out.
func refusedBeforeOp(err error) bool {
	return errors.Is(err, ErrCancelled) || isStartStopAsked(err) || RefusedBeforeOp(err)
}

// isStartStopAsked reports whether err is a start a graceful stop ended.
func isStartStopAsked(err error) bool {
	se, ok := errors.AsType[*StartError](err)
	return ok && se.Kind == StartStopAsked
}
