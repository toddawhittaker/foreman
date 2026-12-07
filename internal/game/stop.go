package game

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/rcon"
	"github.com/toddawhittaker/foreman/internal/world"
)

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
// succeeds. A stop naming either world of a switch ends the switch's start
// step, and goes on as a stop of the new world, whose game that step
// starts (SPEC 7.6, 7.9).
func (c *Controller) Stop(ctx context.Context, id string, by Actor, stop StopOptions) (err error) {
	pre := preOp{action: AuditStop}
	defer pre.count(&err)
	countdown, err := stopCountdown(stop)
	if err != nil {
		return err
	}
	unlock, id, ended, err := c.lockForStop(ctx, id, by)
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

// lockForStop takes the lock for a graceful stop of world id, ending a
// start in progress first, and returns the world the stop goes on with:
// the one whose game the start it ended starts, else id. The stop is
// audited before it ends anything, so nothing is done that the audit log
// does not show (SPEC 12.9); ended reports that it was.
//
// The stop wins over a start that holds the lock, or that has not taken it
// while the stop holds it. A Start waiting on a lock some other operation
// holds is not ended: that operation, not a start, keeps the stop out, so
// the stop is refused as busy having done nothing, and audits nothing. Nor
// is a start that is over: it has let go of the lock, or was refused it,
// so the stop waits for it to return and stops what it left, as any stop.
func (c *Controller) lockForStop(ctx context.Context, id string, by Actor) (unlock func(), target string, ended bool, err error) {
	cause := &StartError{Kind: StartStopAsked}
	// askEnd audits the stop, once, and ends start s without waiting for it.
	askEnd := func(s *startAsk) error {
		if !ended {
			if err := c.audit(ctx, by, AuditStop, s.game, ""); err != nil {
				return err
			}
		}
		ended = true
		s.cancel(cause)
		return nil
	}
	for {
		w := c.world(id)
		// The lock is tried as Lock tries it, save reads ended first (SPEC
		// 8.16), but under w.mu: a start takes and lets go of it under w.mu
		// too, marking whether it holds it, so what is read here is true of
		// the lock as tried.
		endReads := c.beginStartSaveCopies(id)
		w.mu.Lock()
		unlock, err := c.worlds.LockBackground(id)
		s := w.start
		holds := s != nil && s.locked
		over := s != nil && s.over
		var endErr error
		if err == nil && s != nil && !over {
			// A start that has not taken the lock, and now cannot. It is
			// ended in the same step as the lock is taken, so a start
			// refused the lock by this stop finds itself ended by it and
			// reports the stop, never busy (SPEC 7.6).
			endErr = askEnd(s)
		}
		w.mu.Unlock()
		endReads()
		switch {
		case err == nil && over:
			// A start that has let go of the lock, or was refused it, and
			// not yet returned: it is finished, so the stop ends nothing
			// and audits nothing for it. It goes on once the start has
			// returned, with the world whose game it started.
			if c.stopWaitsOnStart != nil {
				c.stopWaitsOnStart()
			}
			select {
			case <-s.done:
			case <-ctx.Done():
				unlock()
				return nil, id, ended, ctx.Err()
			}
			if s.game != id {
				unlock()
				id = s.game
				continue
			}
			return unlock, id, ended, nil
		case err == nil && s != nil:
			// The start ended above: wait for it to return.
			if c.stopEndsStart != nil {
				c.stopEndsStart()
			}
			if endErr == nil {
				endErr = s.end(ctx, cause)
			}
			if endErr != nil {
				unlock()
				return nil, id, ended, endErr
			}
			if s.game != id {
				// A switch's start step, asked of both its worlds: the stop
				// goes on with the world whose game it started.
				unlock()
				id = s.game
				continue
			}
			return unlock, id, ended, nil
		case err == nil:
			return unlock, id, ended, nil
		case !errors.Is(err, world.ErrBusy) || !holds:
			// Something other than a start holds the lock.
			return nil, id, ended, err
		}
		// A start holds the lock: end it, then take the lock it lets go of,
		// of the world whose game it starts.
		if err := askEnd(s); err != nil {
			return nil, id, ended, err
		}
		if err := s.end(ctx, cause); err != nil {
			return nil, id, ended, err
		}
		id = s.game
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
