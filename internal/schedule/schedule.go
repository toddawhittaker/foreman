// Package schedule restarts the active world at a set time (SPEC 7.12). It
// is a leaf package that uses only the game controller's public methods.
package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// Limits of a schedule (SPEC 7.12).
const (
	// Warning is the fixed countdown before a scheduled restart.
	Warning           = 60 * time.Second
	DefaultLimitHours = 1
	MaxLimitHours     = 12
	// DefaultMinute is 04:00, the time a new schedule offers.
	DefaultMinute = 4 * 60
)

// How often the loop looks again.
const (
	pollIdle      = time.Minute
	pollWaiting   = 30 * time.Second
	pollCountdown = 5 * time.Second
	// askTimeout bounds one /players online.
	askTimeout = 10 * time.Second
	// missedAfter: a scheduled time the loop reaches later than this was
	// missed (Foreman or its host was not running) and is not made up.
	missedAfter = 10 * time.Minute
)

// Actor is who the audit log names for the schedule's restarts and cancels.
var Actor = game.Actor{Username: "restart schedule"}

// Errors Set returns for a schedule it refuses.
var (
	ErrMinute = errors.New("the time must be between 00:00 and 23:59")
	ErrZone   = errors.New("the time zone is not one Foreman knows")
	ErrLimit  = fmt.Errorf("the wait limit must be a whole number of hours from 0 to %d", MaxLimitHours)
	ErrDays   = errors.New("the schedule must run on at least one day of the week")
)

// Errors SkipNext and UndoSkip return.
var (
	// ErrNoRestart: the schedule is off, so there is no restart to skip.
	ErrNoRestart = errors.New("no restart is scheduled")
	// ErrTooLate: the restart is already due, so its skip can no longer be
	// set or undone.
	ErrTooLate = errors.New("the restart is already due")
)

// Game is the part of the game controller the schedule uses.
type Game interface {
	Status(id string) game.Status
	Players(ctx context.Context, id string) ([]game.Player, error)
	Restart(ctx context.Context, id string, by game.Actor, stop game.StopOptions, opts game.StartOptions) error
	CancelStop(ctx context.Context, id string, by game.Actor) error
}

// Store keeps the schedule. *store.Store satisfies it.
type Store interface {
	RestartSchedule(ctx context.Context) (store.RestartSchedule, bool, error)
	SetRestartSchedule(ctx context.Context, r store.RestartSchedule, now time.Time) error
	SetRestartSkip(ctx context.Context, at time.Time) error
	ClearRestartSkip(ctx context.Context, at time.Time) error
}

// Emitter sends events. A nil *notify.Notifier is a valid one.
type Emitter interface{ Emit(notify.Message) }

// ActiveWorld names the active world; ok is false when no world is active.
type ActiveWorld func(ctx context.Context) (id, name string, ok bool, err error)

// Config is what a Scheduler needs. Now defaults to time.Now.
type Config struct {
	Game     Game
	Store    Store
	Active   ActiveWorld
	Notifier Emitter
	Log      *slog.Logger
	Now      func() time.Time
}

// Phase is where today's scheduled restart stands.
type Phase string

const (
	// PhaseNone: no scheduled restart is under way and none was skipped.
	PhaseNone Phase = ""
	// PhaseWaiting: the set time has passed and the schedule waits for
	// nobody to be online.
	PhaseWaiting Phase = "waiting"
	// PhaseCountdown: nobody was online, so the restart's warning runs.
	PhaseCountdown Phase = "countdown"
	// PhaseSkipped: today's restart was skipped.
	PhaseSkipped Phase = "skipped"
	// PhaseRestarted: today's restart ran, for the Server page's Done
	// message.
	PhaseRestarted Phase = "restarted"
)

// SkipReason says why a restart was skipped.
type SkipReason string

const (
	SkipPlayers SkipReason = "players"
	SkipAdmin   SkipReason = "admin"
	// SkipMissed: the loop woke long after the wait limit, as after the
	// host slept, so the restart is not made up.
	SkipMissed SkipReason = "missed"
)

// State is what the Server page shows about the schedule (DESIGN 8.15).
type State struct {
	// Next is the next scheduled restart that will run; zero when the
	// schedule is off.
	Next time.Time
	// SkipNext is the set time before Next that an admin chose to skip,
	// zero when none is skipped.
	SkipNext time.Time
	Phase    Phase
	// WorldID is the world the wait, countdown or skip is about.
	WorldID string
	// Since is the set time the wait began at; Until is when it is skipped
	// if players are still online. Both are kept through the countdown.
	Since, Until time.Time
	// Unasked: the game could not be asked who is online, so the wait
	// counts someone as online.
	Unasked bool
	// Joined is a player who joined during the warning, so the wait began
	// again; "" when the warning was cut short for another reason.
	Joined string
	// CountdownEnds is when the warning ends, in PhaseCountdown.
	CountdownEnds time.Time
	// SkippedAt and Reason are set in PhaseSkipped.
	SkippedAt time.Time
	Reason    SkipReason
	// RestartedAt is when the restart ended, in PhaseRestarted.
	RestartedAt time.Time
}

// UnderWay reports whether a scheduled restart is waiting or counting down,
// when a skip would reach the restart after it, so none is offered
// (SPEC 7.12).
func (st State) UnderWay() bool { return st.Phase == PhaseWaiting || st.Phase == PhaseCountdown }

// Scheduler runs the restart schedule.
type Scheduler struct {
	cfg  Config
	wake chan struct{}
	// saveMu makes each Set's write and its taking effect one step, so the
	// schedule that runs is the one saved last.
	saveMu sync.Mutex

	mu       sync.Mutex
	settings store.RestartSchedule
	found    bool
	loc      *time.Location
	next     time.Time
	// skip is the set time an admin chose to skip: next, or zero.
	skip    time.Time
	st      State
	changed chan struct{}
	// The world under way, its name for events, and when its current run
	// began, so a restart by hand ends the wait.
	worldName string
	startedAt time.Time
	// cancelled is set when the schedule itself pressed Cancel stop, so a
	// cancel it did not make is known to be an admin's.
	cancelled bool
	// occurrence counts the set times reached and the schedule turned
	// off. A look begun under one occurrence changes nothing once another
	// has begun, so an answer that arrives late acts on nothing.
	occurrence uint64
	restarts   sync.WaitGroup
}

// New loads the schedule. It restarts nothing until Run.
func New(ctx context.Context, cfg Config) (*Scheduler, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s := &Scheduler{cfg: cfg, wake: make(chan struct{}, 1), changed: make(chan struct{})}
	r, found, err := cfg.Store.RestartSchedule(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		r = store.RestartSchedule{Minute: DefaultMinute, Zone: UTC, Days: store.AllDays, LimitHours: DefaultLimitHours}
	}
	s.mu.Lock()
	s.applyLocked(r, found, cfg.Now())
	// A skip outlives a restart of Foreman while its time is still the next
	// one; a skip whose time passed meanwhile is cleared.
	stale := !r.SkipAt.IsZero() && !r.SkipAt.Equal(s.next)
	if !stale {
		s.skip = r.SkipAt
	}
	s.mu.Unlock()
	if stale {
		if err := cfg.Store.ClearRestartSkip(ctx, r.SkipAt); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Settings returns the schedule; found is false when none was ever saved,
// and the defaults are returned.
func (s *Scheduler) Settings() (r store.RestartSchedule, found bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings, s.found
}

// State returns where the schedule stands now.
func (s *Scheduler) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.Next = s.next
	if !s.skip.IsZero() {
		st.SkipNext = s.skip
		st.Next = nextAfter(s.skip, s.settings.Minute, s.settings.Days, s.loc)
	}
	return st
}

// Changed returns a channel closed at the next change of State.
func (s *Scheduler) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// Set checks and saves the schedule, and clears a skipped restart. A wait
// under way ends when the schedule is turned off; a countdown already
// running carries on, and if it is cancelled the wait does not begin again.
func (s *Scheduler) Set(ctx context.Context, r store.RestartSchedule) error {
	if r.Minute < 0 || r.Minute >= 24*60 {
		return ErrMinute
	}
	if !ValidZone(r.Zone) {
		return ErrZone
	}
	if r.LimitHours < 0 || r.LimitHours > MaxLimitHours {
		return ErrLimit
	}
	if r.Days <= 0 || r.Days > store.AllDays {
		return ErrDays
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	now := s.cfg.Now()
	if err := s.cfg.Store.SetRestartSchedule(ctx, r, now); err != nil {
		return err
	}
	r.UpdatedAt, r.SkipAt = now.UTC().Truncate(time.Second), time.Time{}
	s.mu.Lock()
	s.applyLocked(r, true, now)
	if !r.Enabled {
		s.occurrence++
		if s.st.Phase == PhaseWaiting {
			s.st = State{}
		}
	}
	s.st.Next = s.next
	s.changedLocked()
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

func (s *Scheduler) applyLocked(r store.RestartSchedule, found bool, now time.Time) {
	s.settings, s.found = r, found
	s.next, s.skip = time.Time{}, time.Time{}
	loc, err := time.LoadLocation(r.Zone)
	if err != nil {
		// A zone that went away from the system's list: nothing runs
		// until the schedule is saved again.
		s.cfg.Log.Error("the restart schedule's time zone cannot be read, so no restart is scheduled", "zone", r.Zone, "error", err)
		s.loc = nil
	} else {
		s.loc = loc
	}
	if r.Enabled && s.loc != nil {
		s.next = nextAfter(now, r.Minute, r.Days, s.loc)
	}
	s.st.Next = s.next
}

// SkipNext skips the next scheduled restart, and only that one. It returns
// its set time, and changed is false when it was skipped already.
func (s *Scheduler) SkipNext(ctx context.Context) (at time.Time, changed bool, err error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	at, already := s.next, !s.skip.IsZero()
	s.mu.Unlock()
	switch {
	case at.IsZero():
		return time.Time{}, false, ErrNoRestart
	case already:
		return at, false, nil
	case !s.cfg.Now().Before(at):
		return time.Time{}, false, ErrTooLate
	}
	// Stored first, so a skip shown is one that outlives a restart of Foreman.
	if err := s.cfg.Store.SetRestartSkip(ctx, at); err != nil {
		return time.Time{}, false, err
	}
	s.mu.Lock()
	if !s.next.Equal(at) {
		// The set time came while the skip was saved, and the restart began.
		s.mu.Unlock()
		return time.Time{}, false, errors.Join(ErrTooLate, s.cfg.Store.ClearRestartSkip(ctx, at))
	}
	s.skip = at
	s.changedLocked()
	s.mu.Unlock()
	return at, true, nil
}

// UndoSkip runs the skipped restart after all, until its set time. It
// returns that time, and changed is false when nothing was skipped.
func (s *Scheduler) UndoSkip(ctx context.Context) (at time.Time, changed bool, err error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	at = s.skip
	s.mu.Unlock()
	if at.IsZero() {
		return time.Time{}, false, nil
	}
	if !s.cfg.Now().Before(at) {
		return time.Time{}, false, ErrTooLate
	}
	// Stored first, so an undo shown is one that outlives a restart of Foreman.
	if err := s.cfg.Store.ClearRestartSkip(ctx, at); err != nil {
		return time.Time{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.skip.Equal(at) {
		// The set time came while the undo was saved, and the skip did its work.
		return time.Time{}, false, ErrTooLate
	}
	s.skip = time.Time{}
	s.changedLocked()
	return at, true, nil
}

// changedLocked wakes everyone watching State.
func (s *Scheduler) changedLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// Run follows the schedule until ctx ends, then waits for a restart it
// began to end.
func (s *Scheduler) Run(ctx context.Context) {
	defer s.restarts.Wait()
	for {
		t := time.NewTimer(s.step(ctx))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// step does what the schedule needs now and returns how long to wait
// before the next step.
func (s *Scheduler) step(ctx context.Context) time.Duration {
	s.mu.Lock()
	switch s.st.Phase {
	case PhaseWaiting:
		s.mu.Unlock()
		return s.wait(ctx, false)
	case PhaseCountdown:
		s.mu.Unlock()
		return s.watchCountdown(ctx)
	}
	now := s.cfg.Now()
	if s.next.IsZero() {
		s.mu.Unlock()
		return pollIdle
	}
	if now.Before(s.next) {
		s.mu.Unlock()
		return min(s.next.Sub(now), pollIdle)
	}
	due := s.next
	missed := now.Sub(due) > missedAfter
	s.next = nextAfter(due, s.settings.Minute, s.settings.Days, s.loc)
	if missed {
		// After a long sleep the next is the next after now, never a past one.
		s.next = nextAfter(now, s.settings.Minute, s.settings.Days, s.loc)
	}
	skipped := s.skip.Equal(due) && !due.IsZero()
	s.skip = time.Time{}
	limit := time.Duration(s.settings.LimitHours) * time.Hour
	// A new set time ends yesterday's skipped note.
	s.st = State{Next: s.next}
	s.occurrence++
	occ := s.occurrence
	s.changedLocked()
	s.mu.Unlock()
	if skipped {
		// An admin skipped this one; the skip has done its work and goes.
		s.cfg.Log.Info("a scheduled restart was skipped, as an admin asked", "time", due)
		if err := s.cfg.Store.ClearRestartSkip(ctx, due); err != nil && ctx.Err() == nil {
			s.cfg.Log.Error("the skipped restart could not be cleared", "error", err)
		}
		return pollIdle
	}
	if missed {
		// The loop ran, but was paused or stalled past the set time, as on a
		// suspended host; a time that passed while Foreman was down is never
		// reached, since New starts from the next time after now (SPEC 7.12).
		telemetry.ScheduledRestart(telemetry.RestartMissed)
		s.cfg.Log.Info("a scheduled restart was missed while Foreman was paused, and is not made up", "time", due)
		s.emitMissed(ctx)
		return pollIdle
	}
	return s.begin(ctx, occ, due, limit)
}

// begin starts the wait for nobody to be online, if the active world's game
// is running. A game that is stopped, starting, crashed or crash-looping is
// left alone (SPEC 7.12).
func (s *Scheduler) begin(ctx context.Context, occ uint64, due time.Time, limit time.Duration) time.Duration {
	id, name, ok, err := s.cfg.Active(ctx)
	if err != nil {
		// Foreman stopping cancels ctx mid-query; that is not a fault.
		if ctx.Err() == nil {
			s.cfg.Log.Error("the scheduled restart could not find the active world, so it did not run", "error", err)
		}
		return pollIdle
	}
	if !ok {
		return pollIdle
	}
	st := s.cfg.Game.Status(id)
	if st.State != game.StateRunning {
		s.cfg.Log.Info("the scheduled restart did not run because the game is not running", "world", id, "state", string(st.State))
		return pollIdle
	}
	s.mu.Lock()
	if !s.currentLocked(occ) {
		s.mu.Unlock()
		return pollIdle
	}
	s.st = State{Next: s.next, Phase: PhaseWaiting, WorldID: id, Since: due, Until: due.Add(limit)}
	s.worldName, s.startedAt = name, st.StartedAt
	s.changedLocked()
	s.mu.Unlock()
	return s.wait(ctx, true)
}

// currentLocked reports whether occurrence occ is still the one under way
// and the schedule is on: a look begun before the schedule was turned off,
// or before the wait ended, changes nothing.
func (s *Scheduler) currentLocked(occ uint64) bool {
	return s.occurrence == occ && s.settings.Enabled
}

// wait looks whether anyone is online. Nobody: the countdown begins.
// Someone, or no answer: the wait goes on until its limit, then today's
// restart is skipped. first is the look at the set time itself, which
// with a limit of 0 may still restart an empty server a moment late; any
// later answer counts only before the limit.
func (s *Scheduler) wait(ctx context.Context, first bool) time.Duration {
	s.mu.Lock()
	id, until, startedAt, occ := s.st.WorldID, s.st.Until, s.startedAt, s.occurrence
	s.mu.Unlock()

	st := s.cfg.Game.Status(id)
	// Stopped, crashed, or restarted by hand: there is nothing left to do today.
	if st.State != game.StateRunning || !st.StartedAt.Equal(startedAt) {
		s.endToday()
		return pollIdle
	}
	// Woken long after the limit, as after the host slept or a long
	// operation: a restart then would be a catch-up (SPEC 7.12).
	if now := s.cfg.Now(); now.Sub(until) > missedAfter {
		s.mu.Lock()
		if s.waitingLocked(occ) {
			s.skipLocked(SkipMissed, now)
		}
		s.mu.Unlock()
		return pollIdle
	}
	busy := st.Operation.Running()
	names, err := s.online(ctx, id)
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Turned off, or the wait ended, while the game was asked.
	if !s.waitingLocked(occ) {
		return pollIdle
	}
	if err == nil && len(names) == 0 && !busy && (first || now.Before(until)) {
		s.startCountdownLocked(ctx, id, now)
		return pollCountdown
	}
	if !now.Before(until) {
		s.skipLocked(SkipPlayers, now)
		return pollIdle
	}
	if unasked := err != nil; unasked != s.st.Unasked {
		s.st.Unasked = unasked
		s.changedLocked()
	}
	return min(pollWaiting, until.Sub(now))
}

// waitingLocked reports whether the wait of occurrence occ is still under
// way.
func (s *Scheduler) waitingLocked(occ uint64) bool {
	return s.currentLocked(occ) && s.st.Phase == PhaseWaiting
}

// online asks the game who is online. An error counts as someone online.
func (s *Scheduler) online(ctx context.Context, id string) ([]game.Player, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	return s.cfg.Game.Players(ctx, id)
}

// startCountdown restarts the game with the fixed warning, given even
// with nobody online so a player who joins can be waited for. The restart
// never asks to start anyway, and refuses when the game stopped or crashed
// since it was looked at, so the schedule never starts a game. The stop
// looks once more as the warning ends, after the schedule's last look, and
// calls itself off when someone is online.
func (s *Scheduler) startCountdownLocked(ctx context.Context, id string, now time.Time) {
	s.st.Phase, s.st.CountdownEnds, s.st.Unasked, s.st.Joined = PhaseCountdown, now.Add(Warning), false, ""
	s.cancelled = false
	s.changedLocked()
	s.restarts.Go(func() {
		stop := game.StopOptions{Countdown: Warning, WarnEmpty: true, OnlyRunning: true, CancelIfOnline: true}
		err := s.cfg.Game.Restart(ctx, id, Actor, stop, game.StartOptions{})
		s.restartEnded(ctx, err)
	})
}

// watchCountdown presses Cancel stop when someone is online during the
// warning; the game tells them in chat, and the wait begins again.
func (s *Scheduler) watchCountdown(ctx context.Context) time.Duration {
	s.mu.Lock()
	id := s.st.WorldID
	s.mu.Unlock()
	names, err := s.online(ctx, id)
	if err == nil && len(names) == 0 {
		return pollCountdown
	}
	s.mu.Lock()
	if s.st.Phase != PhaseCountdown {
		s.mu.Unlock()
		return pollCountdown
	}
	s.cancelled = true
	if len(names) > 0 {
		s.st.Joined = names[0].Name
	}
	s.mu.Unlock()
	err = s.cfg.Game.CancelStop(ctx, id, Actor)
	if err != nil {
		// No countdown to cancel: it has not begun or has just ended. A
		// later look cancels one that begins.
		s.mu.Lock()
		s.cancelled = false
		s.mu.Unlock()
		if !errors.Is(err, game.ErrNoCountdown) && ctx.Err() == nil {
			s.cfg.Log.Error("the scheduled restart could not cancel its countdown", "world", id, "error", err)
		}
	}
	return pollCountdown
}

// restartEnded settles the day when the restart ends.
func (s *Scheduler) restartEnded(ctx context.Context, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Phase != PhaseCountdown {
		return
	}
	joined, calledOff := errors.AsType[*game.StopJoinedError](err)
	switch {
	case err == nil:
		telemetry.ScheduledRestart(telemetry.RestartDone)
		s.emitLocked(notify.RestartRan)
		s.st = State{Next: s.next, Phase: PhaseRestarted, WorldID: s.st.WorldID, RestartedAt: s.cfg.Now()}
	case !s.settings.Enabled && errors.Is(err, game.ErrStopCancelled):
		// Turned off during the countdown: the wait does not begin again.
		s.st = State{Next: s.next}
	case errors.Is(err, game.ErrStopCancelled) && s.cancelled:
		s.st.Phase, s.st.CountdownEnds = PhaseWaiting, time.Time{}
	case calledOff:
		// The stop found someone online as its warning ended, after the
		// schedule's last look: the wait begins again, as for a join seen.
		s.st.Phase, s.st.CountdownEnds, s.st.Joined = PhaseWaiting, time.Time{}, joined.Player
	case errors.Is(err, game.ErrStopCancelled):
		// An admin pressed Cancel stop, which skips today's restart (DESIGN 8.15).
		s.skipLocked(SkipAdmin, s.cfg.Now())
		return
	case errors.Is(err, game.ErrNotRunning):
		// The game stopped or crashed after the last look, so the restart
		// refused and did nothing; a stop or a crash ends the day (SPEC 7.12).
		s.st = State{Next: s.next}
	case game.StopEndedStart(err), errors.Is(err, game.ErrCancelled):
		// An admin's stop ended the restart's start step (SPEC 7.6), or an
		// admin's forced stop ended its countdown or start step (SPEC
		// 7.7): the stop ends the day, as any stop does, and is no failure
		// (SPEC 7.12). No outcome of foreman_scheduled_restarts_total names
		// it, so nothing is counted, as for a game that stopped first.
		// Foreman stopping cuts the restart short with ErrCancelled too;
		// ctx has ended then, so nothing is logged, as in the default case.
		if ctx.Err() == nil {
			s.cfg.Log.Info("a stop ended the scheduled restart", "world", s.st.WorldID)
		}
		s.st = State{Next: s.next}
	case game.RefusedBeforeOp(err):
		// A check refused the restart before it touched the game, which
		// kept running: no fault, so no urgent message (SPEC 7.12, 8.11).
		// A busy world or one no longer active is such a check too, as the
		// operation metrics count it (SPEC 24.6).
		if ctx.Err() == nil {
			s.cfg.Log.Info("the scheduled restart was refused, and the game kept running", "world", s.st.WorldID, "error", err)
			telemetry.ScheduledRestart(telemetry.RestartRefused)
			s.emitRefused(refusalReason(err))
		}
		s.st = State{Next: s.next}
	default:
		// The restart's own result shows on the Server page. A restart cut
		// short because Foreman is stopping is not a fault.
		if ctx.Err() == nil {
			s.cfg.Log.Error("the scheduled restart failed", "world", s.st.WorldID, "error", err)
			telemetry.ScheduledRestart(telemetry.RestartFailed)
			s.emitLocked(notify.RestartFailed)
		}
		s.st = State{Next: s.next}
	}
	s.changedLocked()
}

// skipOutcomes names each skip in foreman_scheduled_restarts_total
// (SPEC 24.6) and in the scheduled-restart event (SPEC 8.10).
var skipOutcomes = map[SkipReason]struct {
	count telemetry.RestartOutcome
	event notify.RestartOutcome
}{
	SkipPlayers: {telemetry.RestartSkipped, notify.RestartSkipped},
	SkipAdmin:   {telemetry.RestartCancelled, notify.RestartCancelled},
	SkipMissed:  {telemetry.RestartMissed, notify.RestartMissed},
}

// skipLocked ends today's restart without running it, and says so.
func (s *Scheduler) skipLocked(why SkipReason, now time.Time) {
	s.cfg.Log.Info("today's scheduled restart was skipped", "world", s.st.WorldID, "reason", string(why))
	telemetry.ScheduledRestart(skipOutcomes[why].count)
	s.emitLocked(skipOutcomes[why].event)
	s.st = State{Next: s.next, Phase: PhaseSkipped, WorldID: s.st.WorldID, SkippedAt: now, Reason: why}
	s.changedLocked()
}

// endToday ends a wait the game no longer needs, without an event.
func (s *Scheduler) endToday() {
	s.mu.Lock()
	s.st = State{Next: s.next}
	s.changedLocked()
	s.mu.Unlock()
}

// emitLocked sends the scheduled-restart event for the world under way.
// Emit never blocks (SPEC 8.12), so it is safe under the lock.
func (s *Scheduler) emitLocked(o notify.RestartOutcome) {
	s.emit(notify.World{ID: s.st.WorldID, Name: s.worldName}, o)
}

func (s *Scheduler) emit(w notify.World, o notify.RestartOutcome) {
	if s.cfg.Notifier == nil {
		return
	}
	s.cfg.Notifier.Emit(notify.Message{Event: notify.ScheduledRestart, World: w, Outcome: o})
}

// emitRefused sends the refused event with the refusal's stable reason id,
// never its text.
func (s *Scheduler) emitRefused(reason string) {
	if s.cfg.Notifier == nil {
		return
	}
	s.cfg.Notifier.Emit(notify.Message{Event: notify.ScheduledRestart, World: notify.World{ID: s.st.WorldID, Name: s.worldName},
		Outcome: notify.RestartRefused, Reason: reason})
}

// refusalReason is the stable id of why a check refused the restart: the
// pre-start check's first problem, or "" when there is no id.
func refusalReason(err error) string {
	if pe, ok := errors.AsType[*game.PrecheckError](err); ok && len(pe.Check.Problems) > 0 {
		return string(pe.Check.Problems[0].Kind)
	}
	return ""
}

// emitMissed sends the missed event once, on waking, for the active world
// whatever its game's state now, as the wait's own missed skip does. With
// no active world there was nothing to restart.
func (s *Scheduler) emitMissed(ctx context.Context) {
	id, name, ok, err := s.cfg.Active(ctx)
	if err != nil || !ok {
		return
	}
	s.emit(notify.World{ID: id, Name: name}, notify.RestartMissed)
}
