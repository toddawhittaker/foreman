package game

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/rcon"
	"github.com/toddawhittaker/foreman/internal/secret"
	"github.com/toddawhittaker/foreman/internal/world"
)

// launch is what a start needs to run the container it prepared.
type launch struct {
	cid     string
	save    string // the save chosen to load, or ""
	meta    world.Meta
	image   string
	network gameNet
	rconPW  secret.Secret
	secrets []secret.Secret
	// autoPause is the auto_pause the run starts with (SPEC 24.7).
	autoPause bool
}

// launchLocked starts the world's container, then waits until the game is
// in game and answers over RCON (SPEC 7.3). The caller holds the world's
// lock. Every start goes through here, so an archived world, or one a newer
// Foreman wrote, is refused for a mod change, an update or a restore too
// (SPEC 5.1, 5.9). by is who started it.
func (c *Controller) launchLocked(ctx context.Context, o *opRun, by Actor) error {
	// Every start cancels the world's save reads before its container is
	// made, whichever operation it is part of (SPEC 8.16).
	defer c.beginStartSaveCopies(o.w.id)()
	if err := c.startRefusal(o.w.id); err != nil {
		return err
	}
	p, err := c.prepareContainer(ctx, o, by)
	if err != nil {
		return err
	}
	o.begin(StepStartContainer)
	return c.runContainer(ctx, o, p)
}

// prepareContainer creates a fresh container for the world (ADR 0003).
func (c *Controller) prepareContainer(ctx context.Context, o *opRun, by Actor) (launch, error) {
	id := o.w.id
	o.begin(StepImage)
	meta, ref, err := c.gameImage(ctx, id)
	if err != nil {
		return launch{}, err
	}
	o.done(StepImage)

	o.begin(StepCreate)
	network, err := c.gameNetwork(ctx)
	if err != nil {
		return launch{}, err
	}
	old, found, err := c.ourContainer(ctx, id)
	if err != nil {
		return launch{}, err
	}
	if found {
		if containerUp(old.State.Status) {
			return launch{}, ErrAlreadyRunning
		}
		// A fresh container for every start, so its settings never drift (ADR 0003).
		if err := c.docker.RemoveContainer(ctx, old.ID, false); err != nil && !errors.Is(err, docker.ErrNotFound) {
			return launch{}, err
		}
	}
	rconPW, secrets, err := c.secrets(id)
	if err != nil {
		return launch{}, err
	}
	// The game is stopped and the lock held, so the files stay still.
	c.tidyAutosaves(ctx, o.w, by)
	if err := c.clearStaleLoadSave(o.w); err != nil {
		return launch{}, err
	}
	save, err := c.worlds.PrepareLoad(id)
	if err != nil {
		return launch{}, err
	}
	cid, err := c.docker.CreateContainer(ctx, ContainerName(id), c.containerSpec(id, ref, network, meta))
	if errors.Is(err, docker.ErrConflict) {
		return launch{}, ErrForeign
	}
	if err != nil {
		return launch{}, err
	}
	o.done(StepCreate)
	return launch{cid: cid, save: save, meta: meta, image: ref, network: network, rconPW: rconPW, secrets: secrets,
		autoPause: c.autoPauseOf(id)}, nil
}

// runContainer starts the prepared container and waits for the game.
func (c *Controller) runContainer(ctx context.Context, o *opRun, p launch) error {
	w, id, cid := o.w, o.w.id, p.cid
	w.mu.Lock()
	// A forced stop sets its own marks once this operation has ended, so
	// none may be set here after it asked.
	if err := ctx.Err(); err != nil {
		w.mu.Unlock()
		return err
	}
	stale := c.dropContainerLocked(w)
	// The container is fresh: Docker reports it created, with no restarts.
	w.containerFacts = containerFacts{
		containerID: cid, dockerStatus: docker.StatusCreated, logMark: w.logs.Mark(),
		secrets: p.secrets, gameVersion: p.meta.GameVersion, image: p.image,
		autoPause: p.autoPause, autoPauseKnown: true,
	}
	w.stopping = false
	w.crashFacts = crashFacts{}
	w.run = runState{save: p.save}
	w.joins.Reset()
	// The save count is left alone: the new run's map-loading line ends the
	// last run's saves, and nothing waits on a save before that line.
	w.mu.Unlock()
	retireRCON(stale)
	o.show(StateStarting)
	c.noteStartSubnets(ctx, p.network)
	if err := c.docker.StartContainer(ctx, cid); err != nil {
		if ctx.Err() != nil || docker.OutcomeUnknown(err) {
			// A stop ended the start, or Docker's answer was lost: either
			// way Docker may have started the game.
			return c.stopFailedStart(ctx, w, cid, err)
		}
		return startRefused(err)
	}
	cont, err := c.docker.InspectContainer(ctx, cid)
	if err != nil {
		return c.stopFailedStart(ctx, w, cid, err)
	}
	// Before the next monitor look, so a new game's range is refused at once.
	c.noteGameSubnets(ctx, cont)
	ep, err := c.gameEndpoint(ctx, cont)
	if err != nil {
		return c.stopFailedStart(ctx, w, cid, err)
	}
	w.mu.Lock()
	if err := ctx.Err(); err != nil {
		w.mu.Unlock()
		// A stop ended the start before it took in the run. Left running,
		// the run's start time is unknown here, so a look would take the
		// run for a new one after the stop and the stop's exit for a crash.
		return c.stopFailedStart(ctx, w, cid, err)
	}
	// Only a container Docker started can crash.
	w.expectRunning = true
	w.dockerStatus, w.startedAt, w.seenRestarts = cont.State.Status, cont.State.StartedAt, cont.RestartCount
	w.lanUnpublished = ep.lanUnpublished
	if ep.rcon != "" {
		w.rc = c.rconClient(cont, ep.rcon, p.rconPW)
	}
	c.followLocked(w, cid, time.Time{})
	c.changedLocked(w, true)
	w.mu.Unlock()
	o.done(StepStartContainer)

	deadline := time.NewTimer(c.startTimeout)
	defer deadline.Stop()
	o.begin(StepLoad)
	if err := c.waitInGame(ctx, w, cid, cont.RestartCount, deadline.C); err != nil {
		return err
	}
	// The chosen save applies once (SPEC 7.11). A reset that fails is
	// tried again by the next start, which refuses while it still fails.
	if p.save != "" {
		if err := c.clearLoadSave(id, p.save); err != nil {
			c.log.Warn("could not reset which save loads to the newest; the next start tries again", "world", id, "error", err)
			w.mu.Lock()
			w.uncleared = p.save
			w.mu.Unlock()
		}
	}
	// The map exists now, so the next start loads it (SPEC 4.3, 5.6).
	if p.meta.NewMap != nil {
		if err := c.worlds.ClearNewMapHeld(id); err != nil {
			c.log.Warn("could not clear the new-map mark after the first start", "world", id, "error", err)
		}
	}
	o.done(StepLoad)

	o.begin(StepRCON)
	if err := c.waitRCON(ctx, w, cid, deadline.C); err != nil {
		return err
	}
	c.startLaunched(w)
	o.done(StepRCON)
	return nil
}

// startLaunched marks the start asked of world w, whose game is now in
// game and answers over RCON, as over (see startAsk.launched). Every launch
// runs inside a start asked of its world, which no other start replaces
// while the launch holds the world's lock.
func (c *Controller) startLaunched(w *worldRun) {
	w.mu.Lock()
	s := w.start
	w.mu.Unlock()
	if s != nil && s.game == w.id {
		s.launched()
	}
	if c.afterStartLaunched != nil {
		c.afterStartLaunched()
	}
}

// ErrLoadSaveNotReset refuses a start whose retried reset of the last
// start's chosen save still fails (SPEC 7.11).
var ErrLoadSaveNotReset = errors.New("could not reset which save loads to the newest after the last start")

// clearStaleLoadSave resets a chosen save whose reset failed after the last
// start reached the game. Otherwise this start would load that save again,
// over the play saved since (SPEC 7.11), so a reset that still fails
// refuses the start before its container is made. The caller holds the
// world's lock.
func (c *Controller) clearStaleLoadSave(w *worldRun) error {
	w.mu.Lock()
	name := w.uncleared
	w.mu.Unlock()
	if name == "" {
		return nil
	}
	if err := c.clearLoadSave(w.id, name); err != nil {
		return fmt.Errorf("%w, so this start would load %s again: %w. Fix that cause (usually disk space or permissions), then start again",
			ErrLoadSaveNotReset, name, err)
	}
	w.mu.Lock()
	w.uncleared = ""
	w.mu.Unlock()
	return nil
}

// forgetUncleared drops world id's chosen save whose reset failed, once the
// admin has chosen a save again (world.Manager.SetOnLoadSaveChosen).
func (c *Controller) forgetUncleared(id string) {
	c.mu.Lock()
	w := c.runs[id]
	c.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	w.uncleared = ""
	w.mu.Unlock()
}

// stopFailedStart stops a container Docker started for a start that then
// failed before Foreman took in the run, so the failure it reports matches
// what runs (SPEC 7.3). The stop outlives a cancelled start; StopContainer
// bounds it by its grace. A run this new has nothing to save, so it gets
// the short crash-loop grace. It returns err, the start's failure.
func (c *Controller) stopFailedStart(ctx context.Context, w *worldRun, cid string, err error) error {
	ctx = context.WithoutCancel(ctx)
	restore := c.markStopping(w)
	if stopErr := c.stopAfterFailedStart(ctx, cid); stopErr != nil {
		restore()
		c.log.Warn("could not stop the game after its start failed", "world", w.id, "container", cid, "error", stopErr)
		return err
	}
	c.refresh(ctx, w, cid)
	return err
}

// Bounds on stopAfterFailedStart's second looks at the container.
const (
	failedStartStopTries   = 4
	failedStartStopTimeout = CrashLoopStopGraceSeconds*time.Second + 30*time.Second
)

// stopAfterFailedStart stops container cid. When Docker does not answer
// the stop, the container is inspected again a few times, on a deadline of
// its own, and stopped if it runs: Docker may still be out of reach after
// losing the start's reply, and a game Foreman reports as failed to start
// must not be left running (SPEC 7.3).
func (c *Controller) stopAfterFailedStart(ctx context.Context, cid string) error {
	ctx, cancel := context.WithTimeout(ctx, failedStartStopTimeout)
	defer cancel()
	err := c.stopStarted(ctx, cid)
	for try := 1; err != nil && try < failedStartStopTries; try++ {
		t := time.NewTimer(c.pollInterval)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return err
		}
		cont, ierr := c.docker.InspectContainer(ctx, cid)
		switch {
		case errors.Is(ierr, docker.ErrNotFound):
			return nil
		case ierr != nil:
			err = ierr
		case cont.State.Status == docker.StatusExited || cont.State.Status == docker.StatusCreated || cont.State.Status == docker.StatusDead:
			return nil
		default:
			err = c.stopStarted(ctx, cid)
		}
	}
	return err
}

// stopStarted stops container cid; one already stopped or gone is no error.
func (c *Controller) stopStarted(ctx context.Context, cid string) error {
	err := c.docker.StopContainer(ctx, cid, CrashLoopStopGraceSeconds)
	if errors.Is(err, docker.ErrNotModified) || errors.Is(err, docker.ErrNotFound) {
		return nil
	}
	return err
}

// waitInGame waits for the log to say the game is in game, or that it
// failed to load (SPEC 7.3, 8.7).
// restarts is Docker's restart count when this run began.
func (c *Controller) waitInGame(ctx context.Context, w *worldRun, cid string, restarts int, deadline <-chan time.Time) error {
	poll := time.NewTicker(c.pollInterval)
	defer poll.Stop()
	for {
		w.mu.Lock()
		run, changed := w.run, w.changed
		w.mu.Unlock()
		switch {
		case run.loadFailed:
			return &StartError{Kind: StartLoadFailed, Detail: run.loadError}
		case run.inGame:
			return nil
		}
		select {
		case <-changed:
		case <-poll.C:
			cont, err := c.docker.InspectContainer(ctx, cid)
			if err == nil && (cont.State.Status != docker.StatusRunning || cont.RestartCount > restarts) {
				return c.stoppedWhileLoading(ctx, w, cid)
			}
		case <-deadline:
			return &StartError{Kind: StartLoadTimeout, Timeout: c.startTimeout}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// waitRCON waits until the game answers over RCON: being in game is not
// enough, because the RCON port can fail to open (SPEC 7.3).
func (c *Controller) waitRCON(ctx context.Context, w *worldRun, cid string, deadline <-chan time.Time) error {
	for {
		w.mu.Lock()
		rc := w.rc
		w.mu.Unlock()
		if rc != nil {
			callCtx, cancel := context.WithTimeout(ctx, c.rconCallLimit)
			_, err := rc.Exec(callCtx, "/players online")
			cancel()
			if err == nil {
				return nil
			}
			if errors.Is(err, rcon.ErrLogin) {
				return &StartError{Kind: StartRCONRefused}
			}
		} else if err := c.connectRCON(ctx, w, cid); err != nil {
			return err
		}
		t := time.NewTimer(c.rconRetry)
		select {
		case <-t.C:
		case <-deadline:
			t.Stop()
			return &StartError{Kind: StartRCONTimeout, Timeout: c.startTimeout}
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

// connectRCON makes the RCON client once the container has an address.
func (c *Controller) connectRCON(ctx context.Context, w *worldRun, cid string) error {
	cont, err := c.docker.InspectContainer(ctx, cid)
	if err != nil {
		return err
	}
	ep, err := c.gameEndpoint(ctx, cont)
	if err != nil || ep.rcon == "" {
		return err
	}
	pw, err := c.worlds.RCONPassword(w.id)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.containerID == cid && w.rc == nil {
		w.rc = c.rconClient(cont, ep.rcon, pw)
	}
	return nil
}

// The kinds of StartError.
const (
	// StartLoadFailed: the game said it could not load the save; Detail is
	// its own words, or "".
	StartLoadFailed = "load-failed"
	// StartStopped: the game stopped while loading; Reason is why, from
	// its log, when it said.
	StartStopped = "stopped"
	// StartLoadTimeout and StartRCONTimeout: the game did not finish
	// loading, or answer over RCON, within Timeout.
	StartLoadTimeout = "load-timeout"
	StartRCONTimeout = "rcon-timeout"
	// StartRCONRefused: the game refused Foreman's RCON password.
	StartRCONRefused = "rcon-refused"
	// StartDockerRefused: Docker would not start the container for a reason
	// the catalogue names in Reason.Kind, such as a port in use; Detail is
	// Docker's words (SPEC 8.7).
	StartDockerRefused = "docker-refused"
	// StartArchived: the world is archived, so it cannot start or be
	// switched to (SPEC 5.9).
	StartArchived = "archived"
	// StartStopAsked: a graceful stop asked while the start was in progress
	// ended it; the stop's own result says what it stopped (SPEC 7.6).
	StartStopAsked = "stop-asked"
)

// startRefused names the reason Docker refused to start the container,
// when the catalogue knows it (SPEC 8.7); otherwise err is returned as is.
func startRefused(err error) error {
	kind := crashreasons.DockerStart(err.Error())
	if kind == "" {
		return err
	}
	return &StartError{Kind: StartDockerRefused, Detail: err.Error(), Reason: LoadReason{Kind: kind}}
}

// StartError is ErrStartFailed with the reason, so a page can word it in
// any language (SPEC 22.3). Its text is the log's.
type StartError struct {
	Kind    string
	Detail  string
	Timeout time.Duration
	Reason  LoadReason
}

func (e *StartError) Error() string {
	head := ErrStartFailed.Error()
	switch e.Kind {
	case StartLoadFailed:
		if e.Detail != "" {
			return head + ": it could not load the save (" + e.Detail + ")"
		}
		return head + ": it could not load the save"
	case StartStopped:
		if tail := e.Reason.text(); tail != "" {
			return head + tail
		}
		return head + ": the game stopped while it was loading"
	case StartLoadTimeout:
		return head + ": it did not finish loading within " + durationWords(e.Timeout)
	case StartRCONTimeout:
		return head + ": it is in game but did not answer over RCON within " + durationWords(e.Timeout)
	case StartRCONRefused:
		return head + ": the game is in game, but it refused Foreman's RCON password"
	case StartDockerRefused:
		if e.Reason.Kind == crashreasons.PortInUse {
			return head + ": another program already uses the game's port (" + e.Detail + ")"
		}
		return head + ": Docker refused to start it (" + e.Detail + ")"
	case StartArchived:
		return head + ": the world is archived. Unarchive it first"
	case StartStopAsked:
		return head + ": a stop was asked while it was starting"
	}
	return head
}

func (e *StartError) Is(target error) bool { return target == ErrStartFailed }

// StopEndedStart reports whether err is a start, or an operation's start
// step, that a graceful stop asked while it ran ended (SPEC 7.6). The
// stop is what the admin chose, so it is no failure of the start.
func StopEndedStart(err error) bool {
	se, ok := errors.AsType[*StartError](err)
	return ok && se.Kind == StartStopAsked
}
