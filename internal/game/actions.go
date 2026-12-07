package game

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/rcon"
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
	ctx, asked, err := c.askStart(ctx, id)
	if err != nil {
		return err
	}
	defer asked()
	if c.afterStartAsked != nil {
		c.afterStartAsked(ctx)
	}
	c.warmNewMapCatalogue(ctx, id)
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return err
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

// startAsk is a Start in progress, from when it is asked until it returns.
type startAsk struct {
	cancel context.CancelCauseFunc
	done   chan struct{} // closed once the start has returned and let go of the world's lock
}

// askStart records a start of world id as asked, so a stop asked from now
// on ends it: a stop wins over a start, whichever reaches the world first,
// and the admin's latest wish to have no game running is never lost (SPEC
// 7.6, 7.7). The returned context ends when a stop asks, with the stop's
// result as its cause (see stopAsked). Call the returned function once the
// start has let go of the world's lock. A second start asked meanwhile is
// refused as busy.
func (c *Controller) askStart(ctx context.Context, id string) (context.Context, func(), error) {
	w := c.world(id)
	ctx, cancel := context.WithCancelCause(ctx)
	s := &startAsk{cancel: cancel, done: make(chan struct{})}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.start != nil {
		cancel(nil)
		return nil, nil, world.ErrBusy
	}
	w.start = s
	return ctx, func() {
		w.mu.Lock()
		w.start = nil
		w.mu.Unlock()
		cancel(nil)
		close(s.done)
	}, nil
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
	s.cancel(cause)
	select {
	case <-s.done:
		return true, nil
	case <-ctx.Done():
		return true, ctx.Err()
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

// MaxStopCountdown is the longest countdown a stop may ask for.
const MaxStopCountdown = 10 * time.Minute

// ErrCountdown refuses a countdown outside 0 to MaxStopCountdown.
var ErrCountdown = errors.New("the stop countdown must be between 0 and 10 minutes")

// StopOptions changes how a graceful stop warns players (SPEC 7.6: the
// countdown is configurable per action, SPEC 7.6).
type StopOptions struct {
	// Countdown is how long players are warned; zero warns nobody. The caller
	// supplies its own default; the web layer passes the app setting.
	Countdown time.Duration
	// WarnEmpty counts down even with nobody online, so a player who joins
	// meanwhile is warned and can be waited for. Only Restart honours it,
	// for the scheduled restart (SPEC 7.12).
	WarnEmpty bool
	// OnlyRunning makes Restart refuse with ErrNotRunning, starting nothing,
	// when there is no game in game to stop: stopped, or crashed even if
	// the monitor has not seen it yet. For the scheduled restart (SPEC 7.12).
	OnlyRunning bool
	// CancelIfOnline asks who is online once more as the warning ends, and
	// calls the stop off, with StopJoinedError, when anyone is or the game
	// cannot be asked. For the scheduled restart, which runs only when
	// nobody is online (SPEC 7.12).
	CancelIfOnline bool
	// startEnded says the stop ended a start in progress: its game is
	// stopped without a warning or save, since the start had not yet seen
	// RCON answer and no player can join before it does (SPEC 7.6, 8.7).
	startEnded bool
}

// StopJoinedError is ErrStopCancelled for a stop that called itself off
// because someone was online as its warning ended (StopOptions.
// CancelIfOnline). Player is the first online, "" when the game could not
// be asked.
type StopJoinedError struct{ Player string }

func (e *StopJoinedError) Error() string {
	if e.Player == "" {
		return ErrStopCancelled.Error() + ": the game could not be asked who is online as the warning ended"
	}
	return ErrStopCancelled.Error() + ": a player was online as the warning ended"
}

// Is makes errors.Is(err, ErrStopCancelled) true.
func (e *StopJoinedError) Is(target error) bool { return target == ErrStopCancelled }

// stopCountdown returns the countdown to use, or ErrCountdown.
func stopCountdown(o StopOptions) (time.Duration, error) {
	if o.Countdown < 0 || o.Countdown > MaxStopCountdown {
		return 0, ErrCountdown
	}
	return o.Countdown, nil
}

// ErrPaused refuses to act on a game container someone paused in Docker:
// the game is still live, so its files must not change under it.
var ErrPaused = errors.New("the game container is paused in Docker. Foreman never pauses it; unpause it with Docker, then try again")

// Stop stops the world's game gracefully (SPEC 7.5, 7.6): it warns players
// with a countdown, saves, then stops the container. When RCON cannot be
// reached it stops nothing and returns ErrRCONUnreachable, so the admin can
// choose a forced stop.
//
// A start in progress, from the moment it was asked, is ended first: the
// stop wins whichever reaches the world first (SPEC 7.6). Ending it was
// what the admin asked for, so a stop that finds no game left to stop then
// succeeds.
func (c *Controller) Stop(ctx context.Context, id string, by Actor, stop StopOptions) (err error) {
	pre := preOp{action: AuditStop}
	defer pre.count(&err)
	countdown, err := stopCountdown(stop)
	if err != nil {
		return err
	}
	unlock, ended, err := c.lockForStop(ctx, id, by)
	if err != nil {
		return err
	}
	defer unlock()
	if !ended {
		if err := c.audit(ctx, by, AuditStop, id, ""); err != nil {
			return err
		}
	}
	pre.began = true
	ctx, o := c.beginOp(ctx, c.world(id), AuditStop, stopSteps)
	err = c.stopWarn(ctx, o, countdown, StopOptions{startEnded: ended})
	if ended && errors.Is(err, ErrNotRunning) {
		err = nil
	}
	return o.end(err)
}

// lockForStop takes world id's lock for a graceful stop, ending a start in
// progress first. A start asked just as the stop takes the lock may win
// the lock; it is then ended too, and the lock taken again. ended reports
// whether a start was ended; the stop was audited before it was, so
// nothing is done that the audit log does not show (SPEC 12.9).
func (c *Controller) lockForStop(ctx context.Context, id string, by Actor) (unlock func(), ended bool, err error) {
	w := c.world(id)
	var busy error
	for {
		w.mu.Lock()
		asked := w.start != nil
		w.mu.Unlock()
		if !asked && busy != nil {
			// Something other than a start holds the lock.
			return nil, ended, busy
		}
		if asked {
			if !ended {
				if err := c.audit(ctx, by, AuditStop, id, ""); err != nil {
					return nil, false, err
				}
			}
			ended = true
			if _, err := c.endStart(ctx, w, &StartError{Kind: StartStopAsked}); err != nil {
				return nil, ended, err
			}
		}
		unlock, err := c.worlds.Lock(id)
		if errors.Is(err, world.ErrBusy) {
			// A start asked just now may hold it: the next turn ends it.
			busy = err
			continue
		}
		return unlock, ended, err
	}
}

// stopPlan is what a stop would do with the world's container.
type stopPlan struct {
	cont docker.Container
	rc   *rcon.Client
	save bool // warn and save over RCON before the stop
}

// planStop decides what a stop would do, without doing it. It returns
// ErrPaused, ErrNotRunning or ErrRCONUnreachable when the stop would refuse
// or has nothing to stop. ErrNotReady comes with a plan: the game is
// starting and not yet in game, so a stop stops it without a save (SPEC
// 8.7) while a check before another action refuses. ErrRCONUnreachable
// comes with the world's own container, for a stop that ended the start
// whose game it is (StopOptions.startEnded).
func (c *Controller) planStop(ctx context.Context, w *worldRun) (stopPlan, error) {
	cont, found, err := c.ourContainer(ctx, w.id)
	if err != nil {
		return stopPlan{}, err
	}
	status := cont.State.Status
	if found && status == docker.StatusPaused {
		return stopPlan{}, ErrPaused
	}
	if !found || !containerUp(status) {
		return stopPlan{}, ErrNotRunning
	}
	if status == docker.StatusRunning && c.catchUp(ctx, w, cont) {
		// Docker restarted the game since the monitor's last look; that look
		// is taken now, so the plan below sees the new run.
		return c.planStop(ctx, w)
	}
	w.mu.Lock()
	ours := w.containerID == cont.ID
	rc, inGame := w.rc, ours && w.run.inGame
	// A restart count above the last look is a crash no look has taken in,
	// here only while an operation runs (see catchUp).
	unseen := ours && cont.RestartCount > w.seenRestarts
	loadFailed := ours && w.run.loadFailed
	crashed := ours && w.crashedRun
	w.mu.Unlock()
	switch {
	case status == docker.StatusRestarting || unseen || loadFailed:
		// Docker is restarting the game after a crash, or it crashed and
		// cannot be in game: there is no game to warn or save.
		return stopPlan{cont: cont}, nil
	case !ours:
		return stopPlan{}, ErrRCONUnreachable
	case inGame && rc == nil:
		return stopPlan{cont: cont}, ErrRCONUnreachable
	case inGame || c.answers(ctx, rc):
		// The game opens RCON only once in game, so an answer means it is in
		// game even before its log line is read (a run back from a crash).
		return stopPlan{cont: cont, rc: rc, save: true}, nil
	case crashed:
		return stopPlan{cont: cont}, nil
	}
	return stopPlan{cont: cont}, ErrNotReady
}

// catchUp takes the monitor's look at the world's running container when
// Docker restarted the game since the last look, as the next poll would:
// it counts the crash, follows the new run's log and drops the RCON
// connection to the run that ended (SPEC 8.7). It reports whether it took
// the look. A look is not taken while an operation runs.
func (c *Controller) catchUp(ctx context.Context, w *worldRun, cont docker.Container) bool {
	w.mu.Lock()
	unseen := w.containerID == cont.ID && cont.RestartCount > w.seenRestarts
	if unseen && w.opDone == nil {
		// A monitor look read before this one would set the restart count
		// back and count the crash again, so this look counts as an
		// operation (see worldRun.ops), as in refresh: the older look is
		// dropped, whenever it arrives.
		w.ops++
	}
	ops := w.ops
	w.mu.Unlock()
	return unseen && c.observe(w, &cont, ops, c.readCrashLog(ctx, w, cont, ops))
}

// catchUpWorld is catchUp for an action about to begin its operation (see
// beginOpOn), whose stop would otherwise plan on a look taken before Docker
// restarted the game. The caller holds the world's lock and no w.mu.
func (c *Controller) catchUpWorld(ctx context.Context, id string) {
	if cont, found, err := c.ourContainer(ctx, id); err == nil && found && cont.State.Status == docker.StatusRunning {
		c.catchUp(ctx, c.world(id), cont)
	}
}

// answers reports whether the game answers over rc.
func (c *Controller) answers(ctx context.Context, rc *rcon.Client) bool {
	if rc == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, c.rconCallLimit)
	defer cancel()
	_, err := rc.Exec(ctx, "/players online")
	return err == nil
}

// stopLocked runs the stop steps. It returns ErrNotRunning, with the steps
// skipped, when there is no game to stop. The caller holds the world's lock.
func (c *Controller) stopLocked(ctx context.Context, o *opRun, countdown time.Duration) error {
	return c.stopWarn(ctx, o, countdown, StopOptions{})
}

// stopIfRunning is stopLocked for an action that goes on whether or not a
// game was running: it reports whether one was stopped, and a game already
// stopped is not an error.
func (c *Controller) stopIfRunning(ctx context.Context, o *opRun, countdown time.Duration) (wasRunning bool, err error) {
	err = c.stopLocked(ctx, o, countdown)
	if errors.Is(err, ErrNotRunning) {
		return false, nil
	}
	return err == nil, err
}

// stopWarn is stopLocked that honours opts.WarnEmpty and opts.OnlyRunning.
func (c *Controller) stopWarn(ctx context.Context, o *opRun, countdown time.Duration, opts StopOptions) error {
	w := o.w
	plan, err := c.planStop(ctx, w)
	if errors.Is(err, ErrNotReady) {
		// Not yet in game: stopped without a warning or save (SPEC 8.7).
		err = nil
	}
	if opts.startEnded && plan.cont.ID != "" {
		// A start this stop ended may have left its game in game before RCON
		// answered; no player can have joined such a game, so it stops
		// without a warning or save, as one not yet in game. A game whose
		// RCON answers may have players on, whatever start was asked, so it
		// is warned and saved as usual (SPEC 8.7).
		switch {
		case errors.Is(err, ErrRCONUnreachable):
			plan.save, err = false, nil
		case err == nil && plan.save && !c.answers(ctx, plan.rc):
			plan.save = false
		}
	}
	switch {
	case errors.Is(err, ErrRCONUnreachable):
		return err
	case err != nil:
		o.skip(stopSteps...)
		return err
	case opts.OnlyRunning && !plan.save:
		o.skip(stopSteps...)
		return ErrNotRunning
	}
	cont, rc := plan.cont, plan.rc
	if !plan.save {
		o.skip(StepWarn, StepSave)
	} else {
		o.show(StateStopping)
		o.begin(StepWarn)
		names, err := c.online(ctx, rc)
		if err != nil {
			return err
		}
		if (len(names) == 0 && !opts.WarnEmpty) || countdown == 0 {
			o.skip(StepWarn)
		} else {
			if err := c.countdown(ctx, o, rc, countdown, names); err != nil {
				return err
			}
			if opts.CancelIfOnline {
				if err := c.callOffIfOnline(ctx, o, rc); err != nil {
					return err
				}
			}
			o.done(StepWarn)
		}
		o.begin(StepSave)
		if err := c.saveGame(ctx, w); err != nil {
			return err
		}
		o.done(StepSave)
	}

	o.show(StateStopping)
	o.begin(StepStopContainer)
	restore := c.markStopping(w)
	w.mu.Lock()
	followEnd := w.followEndLocked(cont.ID)
	w.mu.Unlock()
	if err := c.docker.StopContainer(ctx, cont.ID, StopGraceSeconds); err != nil && !errors.Is(err, docker.ErrNotModified) {
		restore()
		return err
	}
	// The save the game writes as it quits reaches the players record only
	// once the follower has handled its line: what starts next, such as a
	// restart's read before its start, sees the record moved to it.
	c.waitFollowEnd(ctx, followEnd)
	c.refresh(ctx, w, cont.ID)
	o.done(StepStopContainer)
	return nil
}

// errCountdownCancelled is the cause CancelStop gives the countdown's context.
var errCountdownCancelled = errors.New("the stop countdown was canceled")

// cancelledText is the chat line that tells warned players the stop is off.
const cancelledText = "The server stop was canceled."

// countdown warns players and waits out the countdown, which CancelStop can
// end early. A cancel returns ErrStopCancelled with the stop's steps
// skipped, before anything is saved or stopped, so every caller of
// stopLocked ends its whole action there (SPEC 7.6).
func (c *Controller) countdown(ctx context.Context, o *opRun, rc *rcon.Client, d time.Duration, names []string) error {
	w := o.w
	cdCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	now := c.now()
	w.mu.Lock()
	w.countdownCancel = cancel
	secrets := w.secrets
	w.mu.Unlock()
	// A player chooses their own name, so the pages that show the stop see
	// it masked as the players list does (SPEC 14.8).
	o.showCountdown(now.Add(d), safePlayers(w.joins.Online(names, now), secrets))

	err := c.warnPlayers(cdCtx, rc, d)

	// Clearing the cancel under the lock CancelStop holds decides a race
	// between a late cancel and the end of the countdown: either it was
	// seen here, or CancelStop finds nothing to cancel.
	w.mu.Lock()
	cause := context.Cause(cdCtx)
	w.countdownCancel = nil
	w.mu.Unlock()
	if errors.Is(cause, errCountdownCancelled) {
		o.skip(stopSteps...)
		// Best effort: players were told the server would stop.
		_ = c.exec(ctx, rc, cancelledText)
		return ErrStopCancelled
	}
	return err
}

// callOffIfOnline ends a stop whose warning has run out with someone
// online, or with the game not answering who is, as a cancel does: before
// anything is saved or stopped, telling the players in chat. A player who
// joined after the last look of a scheduled restart is not kicked by it
// (SPEC 7.12).
func (c *Controller) callOffIfOnline(ctx context.Context, o *opRun, rc *rcon.Client) error {
	names, err := c.online(ctx, rc)
	if err == nil && len(names) == 0 {
		return nil
	}
	o.skip(stopSteps...)
	// Best effort, as for a cancel.
	_ = c.exec(ctx, rc, cancelledText)
	je := &StopJoinedError{}
	if err == nil {
		// The name reaches the Server page through the schedule, so it is
		// masked as the players list is (SPEC 14.8).
		je.Player = SafePlayerName(names[0], o.w.runSecrets()...)
	}
	return je
}

// showCountdown records when the countdown ends and who was online, for
// the pages that show the stop (SPEC 7.6).
func (o *opRun) showCountdown(until time.Time, players []Player) {
	o.lockAll()
	defer o.unlockAll()
	for i := range o.op.Steps {
		if o.op.Steps[i].Name == StepWarn {
			o.op.Steps[i].Until = until
		}
	}
	o.op.Players = players
	o.publishLocked()
}

// CancelStop ends the stop countdown running on the world's game, so the
// game is neither saved nor stopped and the action that began the countdown
// (stop, restart, switch, restore or update) ends with its error
// ErrStopCancelled and nothing changed; an image it had downloaded stays
// (SPEC 7.6). It returns ErrNoCountdown when there is no countdown, which
// includes one that has just ended, and waits until the action has ended.
func (c *Controller) CancelStop(ctx context.Context, id string, by Actor) error {
	w := c.world(id)
	w.mu.Lock()
	if w.countdownCancel == nil {
		w.mu.Unlock()
		return ErrNoCountdown
	}
	// Recorded under the lock, so the countdown cannot end between the
	// record and the cancel. The audit entry never claims a cancel that did
	// not happen.
	if err := c.audit(ctx, by, AuditStopCancel, id, ""); err != nil {
		w.mu.Unlock()
		return err
	}
	w.countdownCancel(errCountdownCancelled)
	done := w.opDone
	w.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// warnPlayers counts down in game before a stop (SPEC 7.6).
func (c *Controller) warnPlayers(ctx context.Context, rc *rcon.Client, countdown time.Duration) error {
	marks := warningMarks(countdown)
	for i, m := range marks {
		if err := c.exec(ctx, rc, warningText(m)); err != nil {
			return err
		}
		next := time.Duration(0)
		if i+1 < len(marks) {
			next = marks[i+1]
		}
		t := time.NewTimer(m - next)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
	return nil
}

// warningMarks are the times left at which players are warned: the whole
// countdown, then 30 and 10 seconds before the end.
func warningMarks(total time.Duration) []time.Duration {
	out := []time.Duration{total}
	for _, m := range []time.Duration{30 * time.Second, 10 * time.Second} {
		if m < total {
			out = append(out, m)
		}
	}
	return out
}

// warningText is sent as plain RCON text, which the game shows as a chat
// line from the server. Nothing in it comes from a user (SPEC 14.9).
func warningText(left time.Duration) string {
	return "The server will save and stop in " + durationWords(left) + "."
}

// durationWords says a duration in whole minutes or seconds, rounding up.
func durationWords(d time.Duration) string {
	secs := int(math.Ceil(d.Seconds()))
	switch {
	case secs == 60:
		return "1 minute"
	case secs > 60 && secs%60 == 0:
		return fmt.Sprintf("%d minutes", secs/60)
	case secs == 1:
		return "1 second"
	}
	return fmt.Sprintf("%d seconds", secs)
}

// refresh reads the container once more after Foreman stopped it. A
// monitor look read before the stop would show the game running again; a
// forced stop may run outside any operation, so refresh counts as one
// (see worldRun.ops) and that look is dropped.
func (c *Controller) refresh(ctx context.Context, w *worldRun, cid string) {
	cont, err := c.docker.InspectContainer(ctx, cid)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ops++
	if err == nil && w.containerID == cid {
		w.dockerStatus, w.seenRestarts = cont.State.Status, cont.RestartCount
	}
	c.changedLocked(w, true)
}

// ForceStop stops the game without saving (SPEC 7.7). It interrupts any
// start, stop, restart or restore in progress, and takes no world lock, so
// it works while one of those holds it. Docker keeps a killed container
// stopped (SPEC 7.7).
func (c *Controller) ForceStop(ctx context.Context, id string, by Actor) error {
	if err := c.audit(ctx, by, AuditForceStop, id, ""); err != nil {
		return err
	}
	w := c.world(id)
	w.mu.Lock()
	cancel, done, run, start := w.opCancel, w.opDone, w.opRun, w.start
	w.mu.Unlock()
	named := w
	interrupted := cancel != nil || start != nil
	if start != nil {
		// A start in progress, even one that has not yet begun its
		// operation, is ended too, and waited for below: the stop wins
		// (SPEC 7.6, 7.7).
		start.cancel(ErrCancelled)
	}
	if cancel != nil {
		// The operation's last marks are set before done closes, so the
		// marks set below are not overwritten.
		cancel()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		// A switch holds two worlds: the game to stop is the one its last
		// step acted on, whichever world was named (SPEC 7.7, 7.9).
		w = run.w
	}
	if _, err := c.endStart(ctx, named, ErrCancelled); err != nil {
		return err
	}
	defer c.pokeMonitor()
	cont, found, err := c.ourContainer(ctx, w.id)
	if err != nil {
		return err
	}
	status := cont.State.Status
	if !found || !containerUp(status) {
		if run != nil {
			run.noteForceStop(&ForcedStopError{World: c.worldName(w.id)})
		}
		if interrupted {
			// Ending what was in progress was what the admin asked for.
			return nil
		}
		return ErrNotRunning
	}
	restore := c.markStopping(w)
	if status == docker.StatusRunning {
		err = c.docker.KillContainer(ctx, cont.ID, "")
		if errors.Is(err, docker.ErrConflict) {
			// It exited meanwhile; make sure Docker does not restart it.
			err = c.docker.StopContainer(ctx, cont.ID, 0)
		}
	} else {
		err = c.docker.StopContainer(ctx, cont.ID, 0)
	}
	if err != nil && !errors.Is(err, docker.ErrNotModified) {
		restore()
		return err
	}
	c.refresh(ctx, w, cont.ID)
	if run != nil {
		run.noteForceStop(&ForcedStopError{World: c.worldName(w.id), Stopped: true})
	}
	return nil
}

// noteForceStop adds to the result of an operation on several worlds which
// one a forced stop acted on. The operation has ended.
func (o *opRun) noteForceStop(err *ForcedStopError) {
	if len(o.ws) < 2 {
		return
	}
	o.lockAll()
	defer o.unlockAll()
	o.op.Error, o.op.Err = err.Error(), err
	o.publishLocked()
}

// ForcedStopError is ErrCancelled for an operation on several worlds, naming
// the world whose game the forced stop acted on, and whether one ran.
type ForcedStopError struct {
	World   string
	Stopped bool
}

func (e *ForcedStopError) Error() string {
	if e.Stopped {
		return ErrCancelled.Error() + ". It stopped the game of " + e.World + "."
	}
	return ErrCancelled.Error() + ". No game of " + e.World + " was running."
}

func (e *ForcedStopError) Is(target error) bool { return target == ErrCancelled }

// markStopping marks the game as stopped on purpose, so its exit is not a
// crash (SPEC 7.6). The returned function puts the earlier marks back, for
// when Docker refused the stop.
func (c *Controller) markStopping(w *worldRun) (restore func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	stopping, expect := w.stopping, w.expectRunning
	w.stopping, w.expectRunning = true, false
	c.changedLocked(w, true)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.stopping, w.expectRunning = stopping, expect
		c.changedLocked(w, true)
	}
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
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return err
	}
	defer unlock()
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
		err = c.startLocked(ctx, o, by, opts)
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
