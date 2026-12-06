package game

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// The steps an update shows besides the download, stop and start steps
// (SPEC 10.3).
const (
	StepSnapshotUpdate = "Take the snapshot before the update"
	StepSetVersion     = "Set the game version"
)

// updateSteps lists an update's steps in the order of SPEC 10.3. The
// "Before update" snapshot stands in for the start-anyway one, so the start
// shows no snapshot step of its own.
var updateSteps = [][]string{{StepDownload}, stopSteps, {StepSnapshotUpdate, StepSetVersion}, {StepCheck}, launchSteps}

// Update moves a world to a newer game version (SPEC 10.3), whether or not
// it is the active one; a world that is not active never runs, so nothing
// stops or starts. Every check that could refuse runs before the game is
// stopped; a missing image is downloaded before the stop too. The game is
// stopped gracefully, the "Before update" snapshot taken, the version set,
// and the game started again only if it was running. The pre-start check's problems are a *PrecheckError: a refusal
// before the stop, the update failing after it. Run it with a context that outlives the request.
func (c *Controller) Update(ctx context.Context, id, version string, by Actor, stop StopOptions, opts StartOptions) error {
	countdown, err := stopCountdown(stop)
	if err != nil {
		countBeforeOp(AuditUpdate, id, err)
		return err
	}
	c.warmNewMapCatalogue(ctx, id)
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		countBeforeOp(AuditUpdate, id, err)
		return err
	}
	defer unlock()
	meta, err := c.readMeta(id)
	if err != nil {
		countBeforeOp(AuditUpdate, id, err)
		return err
	}
	detail := updateDetail(meta.GameVersion, version, opts)
	// A newer Foreman's world is never changed, so it is refused before the
	// stop, which would save the game (SPEC 5.1).
	if meta.Newer() {
		return c.checkFailed(ctx, by, AuditUpdate, id, detail, Refusal(world.ErrNewerFormat))
	}
	if err := world.CheckUpdateTarget(meta, version); err != nil {
		return c.checkFailed(ctx, by, AuditUpdate, id, detail, err)
	}
	// A game the stop would refuse is refused before the download.
	if _, err := c.planStop(ctx, c.world(id)); err != nil && !errors.Is(err, ErrNotRunning) {
		return c.checkFailed(ctx, by, AuditUpdate, id, detail, stopRefusal(err))
	}
	opts.running = IsRunning(c.Status(id).State)
	if _, err := c.precheckReadOnly(ctx, id, version, opts); err != nil {
		return c.checkFailed(ctx, by, AuditUpdate, id, detail, err)
	}
	// Only a game started again joins the network.
	if opts.running {
		if _, err := c.gameNetwork(ctx); err != nil {
			return c.checkFailed(ctx, by, AuditUpdate, id, detail, err)
		}
	}
	opts.confirmed = true
	ref, err := c.imageFor(version)
	if err != nil {
		countBeforeOp(AuditUpdate, id, err)
		return err
	}
	if err := c.audit(ctx, by, AuditUpdate, id, detail); err != nil {
		countBeforeOp(AuditUpdate, id, err)
		return err
	}
	op := newOperation(AuditUpdate, updateSteps...)
	op.Version = version
	ctx, o := c.beginOpOn(ctx, []*worldRun{c.world(id)}, op)
	return o.end(c.updateLocked(ctx, o, by, version, ref, countdown, opts))
}

func updateDetail(from, to string, opts StartOptions) string {
	d := "from " + from + " to " + to
	if opts.Anyway {
		d += ", start anyway"
	}
	return d
}

// updateLocked runs the update steps. The caller holds the world's lock.
func (c *Controller) updateLocked(ctx context.Context, o *opRun, by Actor, version, ref string, countdown time.Duration, opts StartOptions) error {
	id := o.w.id
	if err := c.downloadStep(ctx, o, ref); err != nil {
		return err
	}

	wasRunning, err := c.stopIfRunning(ctx, o, countdown)
	if err != nil {
		return err
	}

	o.begin(StepSnapshotUpdate)
	snap, err := c.worlds.AutoSnapshot(id, world.ReasonGameUpdate, world.LabelBeforeUpdate, by.Username)
	if err != nil {
		return fmt.Errorf("take the snapshot before the update: %w", err)
	}
	o.done(StepSnapshotUpdate)

	o.begin(StepSetVersion)
	// Once the snapshot is taken the version is set, even if a forced stop
	// arrives, so the world never sits between versions.
	if err := c.worlds.SetGameVersionHeld(id, snap, version); err != nil {
		return err
	}
	o.done(StepSetVersion)

	if !wasRunning {
		o.skip(StepCheck)
		o.skip(launchSteps...)
		return nil
	}
	o.begin(StepCheck)
	if _, err := c.precheck(ctx, id, opts); err != nil {
		return err
	}
	o.done(StepCheck)
	return c.launchLocked(ctx, o, by)
}

// Rollback restores the newest "Before update" snapshot from an older game
// version than the world's (SPEC 10.4), as a restore does, and returns the
// "Before restore" snapshot as the undo. A running game is stopped first
// and started again after; a missing old image refuses that start (SPEC
// 3.7), with the files already restored and nothing lost.
func (c *Controller) Rollback(ctx context.Context, id string, by Actor, stop StopOptions) (_ world.Snapshot, err error) {
	began := false
	defer func() {
		// The operation counts itself once it has begun (SPEC 24.6).
		if !began {
			countBeforeOp(AuditRollback, id, err)
		}
	}()
	countdown, err := stopCountdown(stop)
	if err != nil {
		return world.Snapshot{}, err
	}
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return world.Snapshot{}, err
	}
	defer unlock()
	// A newer Foreman's world is never changed, and a newer Foreman's
	// snapshot is never put back, so both are refused before the stop,
	// which would save the game (SPEC 5.1). There is no refused rollback to
	// audit.
	meta, err := c.readMeta(id)
	if err != nil {
		return world.Snapshot{}, err
	}
	if meta.Newer() {
		return world.Snapshot{}, Refusal(world.ErrNewerFormat)
	}
	snap, version, err := c.worlds.RollbackTarget(id)
	if err != nil {
		return world.Snapshot{}, err
	}
	// Checked before the audit entry and any stop, so its refusal is a
	// refusal, not a failure.
	if err := c.worlds.CheckSnapshotFormat(id, snap.Name); err != nil {
		return world.Snapshot{}, Refusal(err)
	}
	if err := c.audit(ctx, by, AuditRollback, id, "to "+version+" from snapshot "+snap.Name); err != nil {
		return world.Snapshot{}, err
	}
	ctx, o := c.beginOp(ctx, c.world(id), AuditRollback, stopSteps, []string{StepRestore}, startSteps(StartOptions{}))
	began = true
	before, err := c.restoreLocked(ctx, o, by, snap.Name, countdown)
	return before, o.end(err)
}
