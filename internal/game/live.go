package game

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/rcon"
	"github.com/toddawhittaker/foreman/internal/secret"
	"github.com/toddawhittaker/foreman/internal/world"
)

// exec runs one RCON command within the per-call limit. A failure is
// ErrRCONUnreachable, with RCON's own reason, which never holds the
// command or the password.
func (c *Controller) exec(ctx context.Context, rc *rcon.Client, command string) error {
	_, err := c.execReply(ctx, rc, command)
	return err
}

func (c *Controller) execReply(ctx context.Context, rc *rcon.Client, command string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.rconCallLimit)
	defer cancel()
	reply, err := rc.Exec(callCtx, command)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w (%w)", ErrRCONUnreachable, err)
	}
	return reply, nil
}

// retireRCON retires the RCON client of a container that is gone or
// replaced, if there is one, so it never logs in again wherever its game
// was (rcon.Client.Retire). Like closeRCON it waits for a command in
// flight, so it is never done while holding a world's mu.
func retireRCON(rc *rcon.Client) {
	if rc != nil {
		_ = rc.Retire()
	}
}

// online asks the game who is on (SPEC 8.1).
func (c *Controller) online(ctx context.Context, rc *rcon.Client) ([]string, error) {
	reply, err := c.execReply(ctx, rc, "/players online")
	if err != nil {
		return nil, err
	}
	return ParseOnline(reply)
}

// liveRCON returns the RCON client of a game that is in game. A game that
// is not running, or not yet in game, is ErrNotRunning. A game that is in
// game but has no RCON client, such as after Foreman restarted and the
// sidecar's network is gone (SPEC 4.13), is ErrRCONUnreachable: it runs, so
// "not running" would be wrong (SPEC 8.4).
func (c *Controller) liveRCON(w *worldRun) (*rcon.Client, []secret.Secret, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dockerStatus != docker.StatusRunning || !w.run.inGame {
		return nil, nil, ErrNotRunning
	}
	if w.rc == nil {
		return nil, nil, ErrRCONUnreachable
	}
	return w.rc, w.secrets, nil
}

// Players lists who is online now and for how long (SPEC 8.1). RCON
// decides who is on; the log's join lines only say since when (SPEC 8.1).
// A player chooses their own name, so the world's secrets are masked in
// it, as in the log (SPEC 14.8).
func (c *Controller) Players(ctx context.Context, id string) ([]Player, error) {
	w := c.world(id)
	rc, secrets, err := c.liveRCON(w)
	if err != nil {
		return nil, err
	}
	names, err := c.online(ctx, rc)
	if err != nil {
		return nil, err
	}
	return safePlayers(w.joins.Online(names, c.now()), secrets), nil
}

// safePlayers is ps with each name passed through SafePlayerName.
func safePlayers(ps []Player, secrets []secret.Secret) []Player {
	for i := range ps {
		ps[i].Name = SafePlayerName(ps[i].Name, secrets...)
	}
	return ps
}

// runSecrets are the secrets of the world's current run, for masking
// what a player chose, such as their name (SPEC 14.8).
func (w *worldRun) runSecrets() []secret.Secret {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.secrets
}

// Console sends one command the admin typed and returns the game's reply
// (SPEC 8.4). The command is recorded in the audit log before it is sent,
// and is not sent if it cannot be recorded (SPEC 12.9). auditText is the
// command with any secret argument already replaced with Mask by the
// caller (SPEC 8.4, 14.8). The world's known passwords are also removed
// from it here, and from the reply. shown is auditText as recorded, for
// the page's history.
func (c *Controller) Console(ctx context.Context, id string, by Actor, command, auditText string) (shown, reply string, err error) {
	w := c.world(id)
	rc, secrets, err := c.liveRCON(w)
	if err != nil {
		return "", "", err
	}
	shown = Redact(auditText, secrets...)
	if err := c.audit(ctx, by, AuditConsole, id, shown); err != nil {
		return "", "", err
	}
	reply, err = c.execReply(ctx, rc, command)
	if err != nil {
		return "", "", err
	}
	return shown, Redact(maskSecretCommands(reply), secrets...), nil
}

// maskSecretCommands masks, on each line of a console reply, a command
// that sets a secret, which a Lua command can print, as the log masks it
// (SPEC 8.4, 8.6, 14.8).
func maskSecretCommands(reply string) string {
	lines := strings.Split(reply, "\n")
	for i, l := range lines {
		lines[i] = maskSecretCommand(l)
	}
	return strings.Join(lines, "\n")
}

// saveCount follows the saves the game logs. The game writes one save at
// a time, autosaves and /server-save alike, so the nth save to end is the
// nth to begin. With fork saving a /server-save asked while another save is
// still being written waits behind it, and the first "Saving finished"
// after the command ends that earlier save.
type saveCount struct {
	starts, ends int // saves begun, and ended by a finish or a failure
	server       int // /server-save starts
	lastServer   int // which start, counted in starts, was the newest /server-save
	// lastServerAt is Docker's time of the newest /server-save start, zero
	// when the line came without one.
	lastServerAt time.Time
	failed       int // saves whose writing process died or failed
}

func (s *saveCount) observe(ev Event) {
	k := ev.Kind
	switch k {
	case KindSaveStarted:
		s.starts++
	case KindServerSaveStarted:
		s.starts++
		s.server++
		s.lastServer = s.starts
		s.lastServerAt = ev.Time
	case KindSaveFinished, KindSaveFailed:
		s.ends++
		if k == KindSaveFailed {
			s.failed++
		}
		// A save begun before the log was followed was never counted.
		s.starts = max(s.starts, s.ends)
	}
}

// runEnded ends, as failed, the saves the game was writing when its run
// ended: the game logs nothing more for them.
func (s *saveCount) runEnded() {
	if s.starts > s.ends {
		s.failed += s.starts - s.ends
		s.ends = s.starts
	}
}

// saveMark is what a save waits from: the /server-save starts and failed
// saves seen before the command was sent, and when it was sent. A start
// the follower reads late, from a /server-save sent just before, counts
// as read only when Docker stamped it at or after sent.
type saveMark struct {
	server, failed int
	sent           time.Time
}

func (w *worldRun) saveMarkLocked(sent time.Time) saveMark {
	return saveMark{server: w.save.server, failed: w.save.failed, sent: sent}
}

// saveGame sends /server-save and waits for the log to say the save
// finished (SPEC 6.10, 7.6).
func (c *Controller) saveGame(ctx context.Context, w *worldRun) error {
	w.mu.Lock()
	// Docker stamps lines with the host's wall clock, so the send time is
	// read from that clock, not the controller's, with no margin: a daemon
	// clock behind this one can only make the save time out, never end the
	// wait on an earlier save.
	rc, mark := w.rc, w.saveMarkLocked(time.Now())
	w.mu.Unlock()
	if rc == nil {
		return ErrRCONUnreachable
	}
	if err := c.exec(ctx, rc, "/server-save"); err != nil {
		return err
	}
	return c.waitSaved(ctx, w, mark)
}

// waitSaved waits until a /server-save begun after mark has finished. A
// save that fails meanwhile ends the wait with ErrSaveFailed: the game
// quits when its save process dies.
func (c *Controller) waitSaved(ctx context.Context, w *worldRun, mark saveMark) error {
	deadline := time.NewTimer(c.saveTimeout)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		s, changed := w.save, w.changed
		w.mu.Unlock()
		switch {
		case s.failed > mark.failed:
			return ErrSaveFailed
		case s.server > mark.server && s.ends >= s.lastServer &&
			(s.lastServerAt.IsZero() || !s.lastServerAt.Before(mark.sent)):
			return nil
		}
		select {
		case <-changed:
		case <-deadline.C:
			return ErrSaveTimeout
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// saveRunning saves the world's game when it runs, so the files on disk hold
// the current game (SPEC 6.10), and reports whether it ran. A game that is
// starting or restarting is ErrNotReady. The caller holds the world's lock.
func (c *Controller) saveRunning(ctx context.Context, id string) (running bool, err error) {
	cont, found, err := c.ourContainer(ctx, id)
	if err != nil || !found {
		return false, err
	}
	switch cont.State.Status {
	case docker.StatusRunning:
		w := c.world(id)
		w.mu.Lock()
		ready := w.containerID == cont.ID && w.run.inGame
		w.mu.Unlock()
		if !ready {
			return false, ErrNotReady
		}
		return true, c.saveGame(ctx, w)
	case docker.StatusRestarting:
		return false, ErrNotReady
	}
	return false, nil
}

// Snapshot takes a manual snapshot of the world (SPEC 6.3). When the game
// is running it saves first, so the snapshot holds the current game
// (SPEC 6.10). It is recorded in the audit log first, and not taken when
// the entry cannot be written (SPEC 12.9).
func (c *Controller) Snapshot(ctx context.Context, id string, by Actor, label string) (world.Snapshot, error) {
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return world.Snapshot{}, err
	}
	defer unlock()
	if err := c.audit(ctx, by, AuditSnapshot, id, label); err != nil {
		return world.Snapshot{}, err
	}
	if _, err := c.saveRunning(ctx, id); err != nil {
		return world.Snapshot{}, err
	}
	return c.worlds.TakeSnapshotHeld(id, label, by.Username, by.Token != "")
}

// Restore puts the world back as a snapshot recorded it (SPEC 6.5). A
// running game is stopped gracefully first and started again after; the
// world package takes the "Before restore" snapshot, which is returned as
// the undo, with any error. It is recorded in the audit log first, and not
// done when the entry cannot be written (SPEC 12.9).
func (c *Controller) Restore(ctx context.Context, id string, by Actor, name string, stop StopOptions) (world.Snapshot, error) {
	return c.restore(ctx, id, by, name, stop, false)
}

// RestoreDeleted is Restore for a world confirmed as deleted, such as from
// Deleted worlds (SPEC 6.5, 6.6). It refuses with world.ErrNotDeleted a
// world that is not deleted once its lock is held, so a world restored or
// made live since the confirmation is left alone.
func (c *Controller) RestoreDeleted(ctx context.Context, id string, by Actor, name string, stop StopOptions) (world.Snapshot, error) {
	return c.restore(ctx, id, by, name, stop, true)
}

func (c *Controller) restore(ctx context.Context, id string, by Actor, name string, stop StopOptions, deletedOnly bool) (_ world.Snapshot, err error) {
	pre := preOp{action: AuditRestore}
	defer pre.count(&err)
	countdown, err := stopCountdown(stop)
	if err != nil {
		return world.Snapshot{}, err
	}
	var step startStep
	defer step.release(c)
	unlock, err := c.worlds.Lock(id)
	if err != nil {
		return world.Snapshot{}, err
	}
	defer step.letGo(unlock)
	// A world confirmed as deleted is checked again under the lock: another
	// request may have restored it since.
	if deletedOnly {
		if err := c.worlds.FolderThere(id); err == nil {
			return world.Snapshot{}, world.ErrNotDeleted
		} else if !errors.Is(err, fs.ErrNotExist) {
			return world.Snapshot{}, err
		}
	}
	// A missing snapshot is refused before the game is stopped.
	snap, err := c.worlds.Snapshot(id, name)
	if err != nil {
		return world.Snapshot{}, err
	}
	// So is a world a newer Foreman wrote, which a restore may not change,
	// and a snapshot one wrote, which a restore may not put back (SPEC 5.1):
	// stopping the game first would kick its players for nothing. A
	// world.json that cannot be read cannot be shown safe to change, so it
	// is refused too, as Rollback does. A deleted world has no folder; the
	// restore makes it again (SPEC 6.6). An archived world is left to the
	// world package's own checks.
	if err := c.restoreRefusal(id); err != nil {
		return world.Snapshot{}, err
	}
	detail := snap.Name
	if snap.Label != "" {
		detail += " (" + snap.Label + ")"
	}
	return c.restoreOp(ctx, &pre, &step, by, AuditRestore, id, name, detail, countdown)
}

// restoreOp is the tail a restore and a rollback share once their own
// checks pass: it puts snapshot name back as action, audited with detail.
// The snapshot's format and the stop are checked before the audit entry
// and any stop, so their refusals are refusals, not failures (ADR 0039).
// It sets pre.began as the operation begins; step is its start step (see
// startStepLocked).
func (c *Controller) restoreOp(ctx context.Context, pre *preOp, step *startStep, by Actor, action, id, name, detail string, countdown time.Duration) (world.Snapshot, error) {
	if err := c.worlds.CheckSnapshotFormat(id, name); err != nil {
		return world.Snapshot{}, Refusal(err)
	}
	if err := c.refuseIfStopWould(ctx, by, action, id, detail); err != nil {
		return world.Snapshot{}, err
	}
	if err := c.audit(ctx, by, action, id, detail); err != nil {
		return world.Snapshot{}, err
	}
	pre.began = true
	ctx, o := c.beginOp(ctx, c.world(id), action, stopSteps, []string{StepRestore}, startSteps(StartOptions{}))
	before, err := c.restoreLocked(ctx, o, step, by, name, countdown)
	return before, o.end(err)
}

// ErrFolderMissing refuses a restore of a world whose folder is missing
// while its game may be up: the folder was moved aside, not deleted, so it
// is not restored as a deleted world (SPEC 6.5, 6.6).
var ErrFolderMissing = errors.New("this world's folder is missing while its game may be running, so Foreman will not restore it as a deleted world. Stop the game, put the folder back, then try again")

// restoreRefusal is why Restore may not change the world, or nil: its
// world.json cannot be read, or a newer Foreman wrote it, or its folder is
// missing while its game is not known to be stopped. A deleted world is
// never the active one (SPEC 5.10), so a missing folder with a game that
// may be up was moved aside outside Foreman.
func (c *Controller) restoreRefusal(id string) error {
	err := c.worlds.FolderThere(id)
	if errors.Is(err, fs.ErrNotExist) {
		if c.Status(id).State != StateStopped {
			return Refusal(ErrFolderMissing)
		}
		return nil
	}
	if err != nil {
		return err
	}
	meta, err := c.worlds.Meta(id)
	if err != nil {
		return err
	}
	if meta.Newer() {
		return Refusal(world.ErrNewerFormat)
	}
	return nil
}

func (c *Controller) restoreLocked(ctx context.Context, o *opRun, step *startStep, by Actor, name string, countdown time.Duration) (world.Snapshot, error) {
	// The active world the crash-loop guard stopped was not stopped by
	// anyone's choice, so the restore that undoes the change that broke it
	// starts it again, as it would a running world: Undo of a bad mod
	// update ends in game in one click (SPEC 6.5, 8.9, 19.3). A world an
	// admin stopped stays stopped, and so does one a switch left behind,
	// which may not run beside the active world (SPEC 5.3).
	o.w.mu.Lock()
	crashLooped := o.w.crashLoop
	o.w.mu.Unlock()
	wasRunning, err := c.stopIfRunning(ctx, o, countdown)
	if err != nil {
		return world.Snapshot{}, err
	}
	o.begin(StepRestore)
	// Once the files are being swapped the restore runs to its end, even if
	// a forced stop arrives.
	c.recordPutBack(o.w.id)
	before, err := c.worlds.RestoreHeld(context.WithoutCancel(ctx), o.w.id, name, by.Username)
	c.recordPutBack(o.w.id)
	if err != nil {
		return before, err
	}
	o.done(StepRestore)
	if !wasRunning && crashLooped && c.checkActive(ctx, o.w.id) != nil {
		// Not the active world, or that cannot be read: left stopped.
		crashLooped = false
	}
	if !wasRunning && !crashLooped {
		o.skip(startSteps(StartOptions{})...)
		return before, nil
	}
	return before, c.startStepLocked(ctx, o, by, StartOptions{}, step)
}
