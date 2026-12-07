package game

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The steps a page shows while an operation runs (DESIGN 7.6).
const (
	StepWarn           = "Warn players"
	StepSave           = "Save the game"
	StepStopContainer  = "Stop the container"
	StepCheck          = "Check the world"
	StepSnapshot       = "Take a snapshot before starting anyway"
	StepImage          = "Check the game image"
	StepCreate         = "Create the game container"
	StepStartContainer = "Start the container"
	StepLoad           = "Wait for the game to load"
	StepRCON           = "Check RCON answers"
	StepRestore        = "Restore the snapshot"
	StepDownload       = "Download the game image"
)

var stopSteps = []string{StepWarn, StepSave, StepStopContainer}

// checkStepsFor lists the steps of checkLocked. Only a start anyway takes
// the snapshot, so only it shows that step (DESIGN 7.6).
func checkStepsFor(opts StartOptions) []string {
	if opts.Anyway {
		return []string{StepCheck, StepSnapshot}
	}
	return []string{StepCheck}
}

// launchSteps are the steps of launchLocked.
var launchSteps = []string{StepImage, StepCreate, StepStartContainer, StepLoad, StepRCON}

// startSteps lists a start's steps.
func startSteps(opts StartOptions) []string {
	return append(checkStepsFor(opts), launchSteps...)
}

// The automatic snapshot taken before "Start anyway" (SPEC 6.2, 7.4).
const (
	ReasonStartAnyway = "start-anyway"
	LabelStartAnyway  = "Before start anyway"
)

// StartOptions changes how Start treats the pre-start check.
type StartOptions struct {
	// Anyway starts despite problems that each allow it (SPEC 7.4), after a
	// snapshot. The caller asks only after the admin confirmed.
	Anyway bool
	// Seen is the AnywayFingerprint of what the admin confirmed. The first
	// check refuses an Anyway whose fingerprint no longer matches.
	Seen string
	// running is whether the game the action stops runs now; confirmed is
	// set once the first check has compared Seen, so later checks, after
	// the stop, do not compare again.
	running, confirmed bool
	// portal asks the mod portal in the check (SPEC 7.4). A start, restart
	// or switch asks it in its first check only; carryPortal hands what
	// that found, in gone and unchecked, to the checks after.
	portal, unchecked bool
	gone              []world.Problem
}

// AnywayFingerprint names what a go-ahead anyway confirms: the kinds of
// problem and the mods they name, and whether the game runs, since that
// changes the steps. Problem texts are left out, as their wording may
// change without the plan changing. Mods the portal no longer offers are
// left out too: the game deletes nothing for them, and a portal that
// cannot be asked the second time must not undo the admin's go-ahead.
func AnywayFingerprint(check world.PreCheck, running bool) string {
	parts := make([]string, 0, len(check.Problems)+1)
	for _, p := range check.Problems {
		if p.Kind == world.ProblemModGone {
			continue
		}
		mods := slices.Clone(p.Mods)
		slices.Sort(mods)
		parts = append(parts, string(p.Kind)+":"+strings.Join(mods, ","))
	}
	slices.Sort(parts)
	parts = append(parts, fmt.Sprintf("running=%t", running))
	return strings.Join(parts, ";")
}

// IsRunning reports whether a game in state s is one a stop would stop.
func IsRunning(s State) bool { return s == StateRunning || s == StateCrashed }

func (o StartOptions) auditDetail() string {
	if o.Anyway {
		return "start anyway"
	}
	return ""
}

// Start starts the world's game (SPEC 7.3, 7.4, 7.11). It holds the
// world's lock until the game is in game and answers over RCON, or the
// start has failed, which can take StartTimeout; run it with a context
// that outlives the request. A refusal by the pre-start check is a
// *PrecheckError. A stop asked from the moment the start is asked ends it
// (see askStart).
func (c *Controller) Start(ctx context.Context, id string, by Actor, opts StartOptions) (err error) {
	pre := preOp{action: AuditStart, starts: id}
	defer pre.count(&err)
	// A start cancels any save read of the world, and keeps new ones from
	// beginning, before it takes the lock a read may be holding (SPEC 8.16).
	defer c.beginStartSaveCopies(id)()
	ctx, s, asked, err := c.askStart(ctx, id)
	if err != nil {
		return err
	}
	defer asked()
	if c.afterStartAsked != nil {
		c.afterStartAsked(ctx)
	}
	c.warmNewMapCatalogue(ctx, id)
	unlock, err := c.lockAsked(id, s)
	if err != nil {
		// A stop, or an operation's start step, may have ended the start
		// as it found the lock held: that is what it reports.
		return stopAsked(ctx, err)
	}
	defer unlock()
	if ctx.Err() != nil {
		// A stop came first: nothing was done.
		return stopAsked(ctx, ctx.Err())
	}
	if err := c.checkStartable(ctx, by, AuditStart, id); err != nil {
		return err
	}
	if err := c.checkActive(ctx, id); err != nil {
		return err
	}
	// The check runs as the first step, so a refusal shows in the step
	// list, and is audited as a refusal rather than a start (SPEC 12.9).
	pre.began = true
	ctx, o := c.beginOp(ctx, c.world(id), AuditStart, startSteps(opts))
	end := func(err error) error { return o.end(stopAsked(ctx, err)) }
	o.begin(StepCheck)
	opts.running = IsRunning(c.Status(id).State)
	opts.portal = true
	if err := c.checkNetwork(ctx); err != nil {
		return end(c.checkFailed(ctx, by, AuditStart, id, opts.auditDetail(), err))
	}
	check, err := c.runCheck(ctx, o, opts)
	if err != nil {
		return end(c.checkFailed(ctx, by, AuditStart, id, opts.auditDetail(), err))
	}
	if err := c.audit(ctx, by, AuditStart, id, opts.auditDetail()); err != nil {
		return end(err)
	}
	if err := c.afterCheck(ctx, o, by, check); err != nil {
		return end(err)
	}
	return end(c.launchLocked(ctx, o, by))
}

// startAsk is a start in progress, from when it is asked until it
// returns: a Start, or the start step of an operation (see askStartStep).
type startAsk struct {
	cancel context.CancelCauseFunc
	done   chan struct{} // closed once the start has returned and let go of the world's lock
	// game is the world whose game the start starts. A switch's start step
	// is asked of both its worlds, and starts the new world's game.
	game string
	// ws are the worlds the start is asked of, in id order, as every
	// holder of more than one world's mu takes them.
	ws []*worldRun
	// locked says the start holds the lock of each world it is asked of.
	// A start step holds it from the moment it is asked; a Start once
	// lockAsked has taken it. It is set, and cleared as the start lets go
	// of the lock, under the mu of each world in ws, in the same step as
	// the lock is taken or let go of.
	locked bool
	// over says the start is finished, whatever it did, and only its
	// return is left: its game is in game and answers over RCON, so a stop
	// treats it as running, not starting (see launched); or the start has
	// let go of the lock, or was refused it, and takes it no more. It is
	// set under the same mu as locked.
	over bool
}

// askStart records a start of world id as asked, so a stop asked from now
// on ends it: a stop wins over a start, whichever reaches the world first,
// and the admin's latest wish to have no game running is never lost (SPEC
// 7.6, 7.7). The returned context ends when a stop asks, with the stop's
// result as its cause (see stopAsked). Call the returned function once the
// start has let go of the world's lock. A second start asked meanwhile is
// refused as busy.
func (c *Controller) askStart(ctx context.Context, id string) (context.Context, *startAsk, func(), error) {
	w := c.world(id)
	ctx, cancel := context.WithCancelCause(ctx)
	s := &startAsk{cancel: cancel, done: make(chan struct{}), game: id, ws: []*worldRun{w}}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.start != nil {
		cancel(nil)
		return nil, nil, nil, world.ErrBusy
	}
	w.start = s
	return ctx, s, func() { c.releaseStart(s) }, nil
}

// releaseStart drops start s from each world it was asked of, unless
// another has taken its place, and says it has returned.
func (c *Controller) releaseStart(s *startAsk) {
	if c.beforeStartReleased != nil {
		c.beforeStartReleased()
	}
	for _, w := range s.ws {
		w.mu.Lock()
		if w.start == s {
			w.start = nil
		}
		w.mu.Unlock()
	}
	s.cancel(nil)
	close(s.done)
}

// lockAsked takes world id's lock for start s, and marks s as holding it
// in the same step; the returned function lets go of the lock and clears
// the mark in the same step too. So a stop that finds the lock held knows
// whether the start holds it, and never ends a start that has let go of
// it (see lockForStop). The caller has begun its start, so no save read
// holds the world (SPEC 8.16), and the lock is taken without waiting on
// one.
func (c *Controller) lockAsked(id string, s *startAsk) (func(), error) {
	w := c.world(id)
	w.mu.Lock()
	defer w.mu.Unlock()
	unlock, err := c.worlds.LockBackground(id)
	if err != nil {
		// The start returns refused: a stop from now on does not end it.
		s.over = true
		return nil, err
	}
	s.locked = true
	return func() { s.letGo(unlock) }, nil
}

// letGo lets go of the world locks unlock holds, and marks s as no longer
// holding them, and over, in the same step, under the mu of each world it
// is asked of.
func (s *startAsk) letGo(unlock func()) {
	s.lockWorlds()
	s.locked, s.over = false, true
	unlock()
	s.unlockWorlds()
}

// launched marks s as over once its game is in game and answers over
// RCON, under the mu of each world it is asked of. A stop from then on
// treats the game as running: it waits for the start to return, ending
// nothing, and stops the game as any running game, refusing when RCON
// stops answering rather than stop it without a save (SPEC 7.6). A stop
// that ended the start before this mark keeps what it decided.
func (s *startAsk) launched() {
	s.lockWorlds()
	s.over = true
	s.unlockWorlds()
}

// lockWorlds takes the mu of each world s is asked of, in id order.
func (s *startAsk) lockWorlds() {
	for _, w := range s.ws {
		w.mu.Lock()
	}
}

// unlockWorlds lets go of what lockWorlds took.
func (s *startAsk) unlockWorlds() {
	for i := len(s.ws) - 1; i >= 0; i-- {
		s.ws[i].mu.Unlock()
	}
}

// startStep is the start step of an operation other than Start, asked as a
// start (see askStartStep). The operation lets go of its world locks with
// letGo, and defers release before it takes them, so release runs once
// they are let go of.
type startStep struct {
	ask *startAsk
}

// letGo lets go of the world locks unlock holds. Once the step is asked,
// it marks the step as no longer holding them in the same step, as
// lockAsked's function does for a Start.
func (s *startStep) letGo(unlock func()) {
	if s.ask == nil {
		unlock()
		return
	}
	s.ask.letGo(unlock)
}

func (s *startStep) release(c *Controller) {
	if s.ask != nil {
		c.releaseStart(s.ask)
	}
}

// askStartStep records the start step of a restart, update, mod change,
// restore or switch, whose caller holds the lock of each world in ids, as
// a start asked of each: a graceful stop asked during it, naming any of
// them, wins, as it does over Start, whatever start was asked (SPEC 7.6).
// The step starts the game of ids[0]. The returned context ends when a
// stop asks, with the stop's result as its cause (see stopAsked); when
// that has already happened, the error says so.
//
// A Start asked meanwhile has not taken the lock the caller holds, so it
// would be refused as busy: the step takes its place at once and ends it
// as busy, rather than wait for it, so a stop asked from here on finds the
// step.
func (c *Controller) askStartStep(ctx context.Context, step *startStep, ids ...string) (context.Context, error) {
	sctx, cancel := context.WithCancelCause(ctx)
	s := &startAsk{cancel: cancel, done: make(chan struct{}), game: ids[0], locked: true}
	for _, id := range ids {
		s.ws = append(s.ws, c.world(id))
	}
	// letGo takes the worlds' mu in id order, as every holder of more
	// than one does.
	slices.SortFunc(s.ws, func(a, b *worldRun) int { return strings.Compare(a.id, b.id) })
	for _, w := range s.ws {
		w.mu.Lock()
		if other := w.start; other != nil {
			other.cancel(world.ErrBusy)
		}
		w.start = s
		w.mu.Unlock()
	}
	step.ask = s
	if c.afterStartStepAsked != nil {
		c.afterStartStepAsked(sctx)
	}
	if err := sctx.Err(); err != nil {
		return sctx, stopAsked(sctx, err)
	}
	return sctx, nil
}

// endStart ends the start of world id in progress, if there is one, with
// cause as what the start reports, and waits until it has let go of the
// world's lock. It reports whether there was one.
func (c *Controller) endStart(ctx context.Context, w *worldRun, cause error) (bool, error) {
	w.mu.Lock()
	s := w.start
	w.mu.Unlock()
	if s == nil {
		return false, nil
	}
	return true, s.end(ctx, cause)
}

// end ends start s with cause as what it reports, and waits until it has
// let go of the world's lock.
func (s *startAsk) end(ctx context.Context, cause error) error {
	s.cancel(cause)
	return s.wait(ctx)
}

// wait waits until start s has returned and let go of the world's lock, or
// ctx ends.
func (s *startAsk) wait(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stopAsked returns what a start that failed with err reports: the stop
// that ended it, when one did, else err.
func stopAsked(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	if cause := context.Cause(ctx); !errors.Is(cause, ctx.Err()) {
		return cause
	}
	return err
}

// ErrWorldNotActive matches the refusal to start a world that is not the
// active one; its text names the world.
var ErrWorldNotActive = errors.New("the world is not the active world. Switch to it first")

// NotActiveError is ErrWorldNotActive naming the world.
type NotActiveError struct{ Name string }

func (e NotActiveError) Error() string {
	return e.Name + " is not the active world. Switch to it first"
}
func (e NotActiveError) Is(target error) bool { return target == ErrWorldNotActive }

// errArchived is the refusal to start or switch to an archived world
// (SPEC 5.9).
func errArchived() error { return &StartError{Kind: StartArchived} }

// isArchived reports whether err is that refusal.
func isArchived(err error) bool {
	se, ok := errors.AsType[*StartError](err)
	return ok && se.Kind == StartArchived
}

// checkStartable refuses a start or restart of a world that may not start
// before anything else runs, and records the refusal. launchLocked refuses
// again for every other way a game is started. The caller holds the world's
// lock, which archiving takes too, so world.json cannot change meanwhile.
func (c *Controller) checkStartable(ctx context.Context, by Actor, action, id string) error {
	if err := c.startRefusal(id); err != nil {
		return c.refused(ctx, by, action, id, "", Refusal(err))
	}
	return nil
}

// startRefusal is why the world may not start, or nil: a newer Foreman
// wrote it, and a start changes the world, which this Foreman may not
// (SPEC 5.1), or it is archived (SPEC 5.9), in the same order as
// planSwitch. A world.json that cannot be read is left to the pre-start
// check, which says so. The error is plain: a check before an action wraps
// it in Refusal, and launchLocked's, inside one, is that action failing.
func (c *Controller) startRefusal(id string) error {
	meta, err := c.readMeta(id)
	switch {
	case err != nil:
		return nil
	case meta.Newer():
		return world.ErrNewerFormat
	case meta.Archived:
		return errArchived()
	}
	return nil
}

// checkActive refuses a start of a world that is not the active one: a
// start runs the active world (SPEC 7.3), and only a switch changes which
// that is (SPEC 7.9). The caller holds the world's lock.
func (c *Controller) checkActive(ctx context.Context, id string) error {
	if c.switches == nil {
		return nil
	}
	active, found, err := c.switches.ActiveWorld(ctx)
	if err != nil {
		return err
	}
	if !found || active != id {
		return NotActiveError{Name: c.worldName(id)}
	}
	return nil
}

// startLocked runs the start steps. The caller holds the world's lock.
func (c *Controller) startLocked(ctx context.Context, o *opRun, by Actor, opts StartOptions) error {
	if err := c.checkLocked(ctx, o, by, opts); err != nil {
		return err
	}
	return c.launchLocked(ctx, o, by)
}

// startStepLocked is startLocked as the start step of an operation that
// stopped the game first: asked as a start, so a graceful stop asked
// during it ends it (SPEC 7.6). The caller holds the world's lock, lets go
// of it with step.letGo, and defers step's release before it took it.
func (c *Controller) startStepLocked(ctx context.Context, o *opRun, by Actor, opts StartOptions, step *startStep) error {
	sctx, err := c.askStartStep(ctx, step, o.w.id)
	if err != nil {
		return err
	}
	return stopAsked(sctx, c.startLocked(sctx, o, by, opts))
}

// checkLocked runs the check step: the pre-start check, then afterCheck
// (SPEC 7.4, 8.14). A restart and a restore run it once their stop is
// done, and a switch for the world it starts. Start runs the same two
// parts with its network check and audit entry inside the step. The caller
// holds the world's lock.
func (c *Controller) checkLocked(ctx context.Context, o *opRun, by Actor, opts StartOptions) error {
	o.begin(StepCheck)
	check, err := c.runCheck(ctx, o, opts)
	if err != nil {
		return err
	}
	return c.afterCheck(ctx, o, by, check)
}

// runCheck runs the pre-start check in the check step, which the caller
// has begun, and notes whether it could ask the mod portal (SPEC 7.4).
func (c *Controller) runCheck(ctx context.Context, o *opRun, opts StartOptions) (world.PreCheck, error) {
	check, err := c.precheck(ctx, o.w.id, opts)
	o.notePortal(check)
	return check, err
}

// afterCheck ends the check step once the check passed: it reads the
// save's players when they are due (SPEC 8.14), then takes the snapshot a
// start anyway needs (SPEC 7.4).
func (c *Controller) afterCheck(ctx context.Context, o *opRun, by Actor, check world.PreCheck) error {
	c.readPlayersBeforeStart(ctx, o.w.id)
	o.done(StepCheck)
	return c.anywaySnapshot(o, by, check)
}

// anywaySnapshot takes the snapshot a start anyway needs, or skips the step
// when the check found nothing (SPEC 7.4).
func (c *Controller) anywaySnapshot(o *opRun, by Actor, check world.PreCheck) error {
	if check.OK() {
		o.skip(StepSnapshot)
		return nil
	}
	o.begin(StepSnapshot)
	if _, err := c.worlds.AutoSnapshot(o.w.id, ReasonStartAnyway, LabelStartAnyway, by.Username); err != nil {
		return fmt.Errorf("take the snapshot before starting anyway: %w", err)
	}
	o.done(StepSnapshot)
	return nil
}

// checkNetwork refuses a start before the pre-start check, which may write
// the world's mod list, and before a restart stops the game, when the game
// network or the VPN sidecar would refuse it (SPEC 4.4, 4.13). The start
// checks again when it creates the container.
func (c *Controller) checkNetwork(ctx context.Context) error {
	_, err := c.gameNetwork(ctx)
	return err
}

// gameImage returns the world's metadata and image, or
// ErrImageMissing when Docker does not have the image: a start never
// downloads it (SPEC 3.7).
func (c *Controller) gameImage(ctx context.Context, id string) (world.Meta, string, error) {
	meta, err := c.readMeta(id)
	if err != nil {
		return world.Meta{}, "", err
	}
	ref, err := c.imageFor(meta.GameVersion)
	if err != nil {
		return world.Meta{}, "", err
	}
	if _, err := c.docker.InspectImage(ctx, ref); errors.Is(err, docker.ErrNotFound) {
		return world.Meta{}, "", ErrImageMissing
	} else if err != nil {
		return world.Meta{}, "", err
	}
	return meta, ref, nil
}

// PreStartCheck runs the pre-start check of SPEC 7.4 against the world's
// pinned game version.
func (c *Controller) PreStartCheck(id string) (world.PreCheck, error) {
	return c.worlds.PreStartCheck(id)
}

// precheck runs the pre-start check (SPEC 7.4) after making sure the world
// has a mod list (SPEC 7.3). It returns a *PrecheckError unless the world may
// start, with or without "Start anyway".
func (c *Controller) precheck(ctx context.Context, id string, opts StartOptions) (world.PreCheck, error) {
	if err := c.worlds.EnsureModList(id); err != nil {
		return world.PreCheck{}, err
	}
	check, err := c.PreStartCheck(id)
	if err != nil {
		return world.PreCheck{}, err
	}
	if check, err = c.staleControlsCheck(ctx, id, check); err != nil {
		return world.PreCheck{}, err
	}
	check = c.portalCheck(ctx, id, check, opts)
	return check, c.allowStart(check, opts)
}

// precheckReadOnly is precheck for the checks a switch or an update runs
// before the stop, which may change no world file before their snapshots
// (SPEC 6.2, 7.9, 10.3). version is the game version to check at, or "" for
// the world's own. A
// missing mod list is not written: the start writes one that matches the
// Space Age flag, so the problem it would cause is left out.
func (c *Controller) precheckReadOnly(ctx context.Context, id, version string, opts StartOptions) (world.PreCheck, error) {
	check, err := c.worlds.PreStartCheckAt(id, version)
	if err != nil {
		return world.PreCheck{}, err
	}
	missing, err := c.modListMissing(id)
	if err != nil {
		return world.PreCheck{}, err
	}
	if missing {
		check.Problems = slices.DeleteFunc(check.Problems, func(p world.Problem) bool {
			return p.Kind == world.ProblemModListSpaceAge
		})
	}
	if check, err = c.staleControlsCheck(ctx, id, check); err != nil {
		return world.PreCheck{}, err
	}
	check = c.portalCheck(ctx, id, check, opts)
	return check, c.allowStart(check, opts)
}

// allowStart returns a *PrecheckError unless the check lets the world start.
func (c *Controller) allowStart(check world.PreCheck, opts StartOptions) error {
	if allowed := check.OK() || (opts.Anyway && check.CanStartAnyway()); !allowed {
		return &PrecheckError{Check: check}
	}
	// A go-ahead confirms one plan; refuse it when the plan has changed, so
	// the page shows the new one to confirm (SPEC 7.4, 17.5).
	if opts.Anyway && !opts.confirmed && !check.OK() && AnywayFingerprint(check, opts.running) != opts.Seen {
		return &PrecheckError{Check: check, Changed: true}
	}
	return nil
}

// modListMissing reports whether the world has no mods/mod-list.json.
func (c *Controller) modListMissing(id string) (bool, error) {
	has, err := c.worlds.HasModList(id)
	return !has && err == nil, err
}

// Restart is a graceful stop followed by a start (SPEC 7.8). The pre-start
// check runs first too, so a start that would be refused never stops the
// game. A stopped game is just started.
func (c *Controller) Restart(ctx context.Context, id string, by Actor, stop StopOptions, opts StartOptions) (err error) {
	pre := preOp{action: AuditRestart, starts: id}
	defer pre.count(&err)
	countdown, err := stopCountdown(stop)
	if err != nil {
		return err
	}
	c.warmNewMapCatalogue(ctx, id)
	var step startStep
	defer step.release(c)
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return err
	}
	defer step.letGo(unlock)
	if err := c.checkActive(ctx, id); err != nil {
		return err
	}
	c.catchUpWorld(ctx, id)
	// Compared before the stop, so a restart never refuses with the game
	// already stopped.
	opts.running = IsRunning(c.Status(id).State)
	// A schedule's restart of a stopped game skips on its own, so it is not
	// refused here (SPEC 7.12).
	if opts.running || !stop.OnlyRunning {
		if err := c.checkStartable(ctx, by, AuditRestart, id); err != nil {
			return err
		}
	}
	opts.portal = true
	// A game the stop would refuse is refused before the stop (ADR 0039).
	if err := c.refuseIfStopWould(ctx, by, AuditRestart, id, opts.auditDetail()); err != nil {
		return err
	}
	// A stopped game is started too, so the network is checked whatever
	// the state.
	if err := c.checkNetwork(ctx); err != nil {
		return c.checkFailed(ctx, by, AuditRestart, id, opts.auditDetail(), err)
	}
	check, err := c.precheck(ctx, id, opts)
	if err != nil {
		return c.checkFailed(ctx, by, AuditRestart, id, opts.auditDetail(), err)
	}
	opts.confirmed = true
	opts.carryPortal(check)
	if err := c.audit(ctx, by, AuditRestart, id, opts.auditDetail()); err != nil {
		return err
	}
	pre.began = true
	ctx, o := c.beginOp(ctx, c.world(id), AuditRestart, stopSteps, startSteps(opts))
	err = c.stopWarn(ctx, o, countdown, stop)
	if errors.Is(err, ErrNotRunning) && !stop.OnlyRunning {
		err = nil
	}
	if err == nil {
		err = c.startStepLocked(ctx, o, by, opts, &step)
	}
	return o.end(err)
}

// HasImage reports whether Docker has the game image for a version, so the
// Import page can offer to download it (SPEC 3.7, 5.5).
func (c *Controller) HasImage(ctx context.Context, version string) (bool, error) {
	ref, err := c.imageFor(version)
	if err != nil {
		return false, err
	}
	_, err = c.docker.InspectImage(ctx, ref)
	if errors.Is(err, docker.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// PullImage downloads the image for the world's game version, as an
// action of its own (SPEC 3.7). It is audited, and shown as a step.
func (c *Controller) PullImage(ctx context.Context, id string, by Actor) error {
	meta, err := c.readMeta(id)
	if err != nil {
		return err
	}
	ref, err := c.imageFor(meta.GameVersion)
	if err != nil {
		return err
	}
	w := c.world(id)
	w.mu.Lock()
	if w.download.Running() {
		w.mu.Unlock()
		return ErrDownloading
	}
	w.download = &Operation{Action: AuditImageDownload, Steps: []Step{{Name: StepDownload, State: StepProgress}}}
	c.changedLocked(w, true)
	w.mu.Unlock()

	err = c.audit(ctx, by, AuditImageDownload, id, ref)
	if err == nil {
		if err = c.docker.PullImage(ctx, ref); err != nil {
			err = pullError(ref, err)
		}
	}
	w.mu.Lock()
	w.download.Done = true
	w.download.Steps[0].State = StepDone
	if err != nil {
		w.download.Steps[0].State = StepFailed
		w.download.Error, w.download.Err = err.Error(), err
	}
	c.changedLocked(w, true)
	w.mu.Unlock()
	return err
}
