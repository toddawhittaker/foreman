package game

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// gameTimeEvery is how often the monitor's /time readings may be written
// into the players record (SPEC 8.15); a reading at a finished save is
// always written. The monitor reads it more often (sampleEvery).
const gameTimeEvery = time.Minute

// recordState is the players records' mutexes, one per world, with what
// tracking knows of each world's run and its last /time reading (SPEC 8.14,
// 8.15).
type recordState struct {
	mu     sync.Mutex
	worlds map[string]*trackedWorld
}

// trackedWorld is one world's tracking. mu is held while the world's
// players.json is read and written, and guards every field. It is never
// held while taking a worldRun's mu.
type trackedWorld struct {
	mu sync.Mutex
	// open is each player online now, by name, with the time of their join
	// line.
	open map[string]time.Time
	// target is the save the running game continues from: the save it
	// loaded, then each save it finished. Zero when that is not known, as
	// for a run Foreman did not see begin; a record is moved to a new save
	// only from its target (SPEC 8.14).
	target saveplayers.Basis
	// resume is the save a run Foreman took on after a restart goes on
	// from, when the record showed it (trackReattach). Only a live line
	// uses it: the log read again from the run's start does not.
	resume saveplayers.Basis
	// endedTarget is the target of the run that ended last, for a save
	// line of it read after its end.
	endedTarget saveplayers.Basis
	// endedAt is the newest run end taken in, so a stopped container seen
	// at every poll reads the record once. lineAt is Docker's time of the
	// newest line taken in.
	endedAt time.Time
	lineAt  time.Time
	// The last /time reading of the running game, true at gameTimeAt;
	// asking is set while an ask at a save runs. recordedAt is the reading
	// last written into the record: the monitor's readings are written at
	// most once a minute after it.
	gameTime   time.Duration
	gameTimeAt time.Time
	asking     bool
	recordedAt time.Time
	// putBacks counts the times a restore began or ended putting the
	// world's files back, the players record among them, so a /time
	// answer asked before is not written over the record put back.
	putBacks uint64
}

// tracked returns the world's tracking, making it on first use.
func (c *Controller) tracked(id string) *trackedWorld {
	c.records.mu.Lock()
	defer c.records.mu.Unlock()
	if c.records.worlds == nil {
		c.records.worlds = map[string]*trackedWorld{}
	}
	t := c.records.worlds[id]
	if t == nil {
		t = &trackedWorld{open: map[string]time.Time{}}
		c.records.worlds[id] = t
	}
	return t
}

// updatePlayersRecord reads the world's players record, calls f on it, and
// writes it back, under one mutex per world (SPEC 8.14). A world without a
// record, or with one that cannot be read, gives f a zero Record. Nothing
// is written when f returns an error, leaves the record without a format
// version, or changes nothing, or in a world a newer Foreman wrote, which
// Foreman does not change (SPEC 5.1). A write tells the world's pages.
func (c *Controller) updatePlayersRecord(id string, f func(*saveplayers.Record) error) error {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	_, err := c.updateRecordLocked(id, f)
	return err
}

// updateRecordLocked is updatePlayersRecord with the world's tracking mu
// held. It reports whether it wrote the record.
func (c *Controller) updateRecordLocked(id string, f func(*saveplayers.Record) error) (bool, error) {
	old, err := c.worlds.ReadPlayersRecord(id)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	var r saveplayers.Record
	if len(old) > 0 {
		if r, err = saveplayers.Parse(old, c.now()); err != nil {
			// The game can write the world folder, so a bad record is
			// read afresh rather than trusted (SPEC 14.6).
			c.log.Warn("cannot read the players record, so it is read from the save again", "world", id, "error", err)
			r = saveplayers.Record{}
		}
	}
	if err := f(&r); err != nil {
		return false, err
	}
	if r.FormatVersion == 0 {
		return false, nil
	}
	b, err := r.Marshal()
	if err != nil {
		return false, err
	}
	if bytes.Equal(b, old) {
		return false, nil
	}
	err = c.worlds.WritePlayersRecord(id, b)
	if errors.Is(err, world.ErrNewerFormat) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.world(id).hub.Publish(Update{Kind: UpdateSavePlayers})
	return true, nil
}

// trackRecord changes the world's record when it has one, and logs a
// failure: tracking never stops the game or its log. It reports whether
// it wrote the record, which tells the world's pages.
func (c *Controller) trackRecord(id string, f func(*saveplayers.Record)) bool {
	written, err := c.updateRecordLocked(id, func(r *saveplayers.Record) error {
		if r.FormatVersion != 0 {
			f(r)
		}
		return nil
	})
	if err != nil {
		c.log.Warn("cannot update the players record", "world", id, "error", err)
	}
	return written
}

// foldOpen counts every open session up to at, all from the same AsOf,
// then makes the totals true at at. A moment no later than AsOf was counted
// already, so a replayed line changes nothing (SPEC 8.14).
func foldOpen(r *saveplayers.Record, open map[string]time.Time, at time.Time) {
	if !at.After(r.AsOf) {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(open)) {
		r.AddSession(name, open[name], at)
	}
	r.AsOf = at
}

// trackLine takes in a join, leave or load line of the world's log, a
// finished save, or the game's quit (SPEC 8.14). live is false for a line
// replayed after a re-attach. loaded is the save a load line names.
func (c *Controller) trackLine(id string, ev Event, loaded string, live bool) {
	at := ev.Time
	if at.IsZero() {
		return
	}
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !at.After(t.lineAt) {
		// A line read again as the log is followed anew.
		return
	}
	if !at.After(t.endedAt) {
		// A line of a run that has ended: its sessions ended with it. A
		// save it finished last, read only after the end was seen, still
		// says which save loads next.
		if ev.Kind == KindSaveFinished || ev.Kind == KindGameExited {
			t.lineAt = at
			c.trackLateSave(id, t, live)
		}
		return
	}
	t.lineAt = at
	switch ev.Kind {
	case KindPlayerJoined:
		c.trackRecord(id, func(r *saveplayers.Record) {
			foldOpen(r, t.open, at)
			r.AddSession(ev.Player, at, at)
		})
		t.open[ev.Player] = at
	case KindPlayerLeft:
		c.trackRecord(id, func(r *saveplayers.Record) { foldOpen(r, t.open, at) })
		delete(t.open, ev.Player)
	case KindLoadStarted:
		// Every run begins here: players of a run before it are gone.
		c.trackRecord(id, func(r *saveplayers.Record) { foldOpen(r, t.open, at) })
		clear(t.open)
		t.target, t.endedTarget = saveplayers.Basis{}, saveplayers.Basis{}
		if live {
			t.resume = saveplayers.Basis{}
			if s, ok := c.loadTarget(id); ok && s.Save == loaded {
				t.target = s
			}
		}
	case KindSaveFinished:
		c.trackSaved(id, t, at, live, true)
	case KindGameExited:
		// The game saves again as it quits and logs no "Saving finished"
		// for that save, only this line once the file is whole; a quitting
		// game is not asked its play time.
		c.trackSaved(id, t, at, live, false)
	}
}

// trackSaved takes in a save the game finished at at. A record that
// matched the save the game went on from is moved to the new one, so it
// still matches the save that loads next (SPEC 8.14). An inexact record
// moves too and stays inexact (Decision 2026-11-29). With ask, the game is
// asked for its play time (SPEC 8.15). t.mu is held.
func (c *Controller) trackSaved(id string, t *trackedWorld, at time.Time, live, ask bool) {
	var from, next saveplayers.Basis
	if live {
		from = cmp.Or(t.target, t.resume)
		t.resume = saveplayers.Basis{}
	}
	if from != (saveplayers.Basis{}) {
		next, _ = c.loadTarget(id)
	}
	c.trackRecord(id, func(r *saveplayers.Record) {
		foldOpen(r, t.open, at)
		if next != (saveplayers.Basis{}) && r.Basis.Same(from) {
			r.Rebase(next, at)
		}
	})
	t.target = next
	if live && ask {
		c.askGameTimeLocked(id, t)
	}
}

// trackLateSave takes in a save finished by a run whose end was seen
// already: the record moves to it as trackSaved would, and nothing else
// changes. t.mu is held.
func (c *Controller) trackLateSave(id string, t *trackedWorld, live bool) {
	if !live || t.endedTarget == (saveplayers.Basis{}) {
		return
	}
	next, _ := c.loadTarget(id)
	if next != (saveplayers.Basis{}) {
		c.trackRecord(id, func(r *saveplayers.Record) {
			if r.Basis.Same(t.endedTarget) {
				r.Rebase(next, time.Time{})
			}
		})
	}
	t.endedTarget = next
}

// loadTarget is the save the world would load now, as a basis.
func (c *Controller) loadTarget(id string) (saveplayers.Basis, bool) {
	s, ok, err := c.worlds.LoadTarget(id)
	if err != nil || !ok {
		return saveplayers.Basis{}, false
	}
	return basisOfSave(s), true
}

// basisOfSave is the basis of a world's save.
func basisOfSave(s world.Save) saveplayers.Basis {
	return saveplayers.Basis{Save: s.Name, Size: s.Size, Modified: s.ModTime}
}

// runEnd is a run of the game that ended, as a look at Docker found it.
type runEnd struct {
	at time.Time // when it ended; zero for no end
	// started is when the ended run began, zero when not known.
	started time.Time
	// unseen marks the record inexact: a crash, or an end Foreman could
	// not time (SPEC 8.14).
	unseen bool
}

// trackRunEnd closes the open sessions when a run ends (SPEC 8.14). A
// crash marks the record inexact, and so does a run that ended with
// nothing tracked since it began: Foreman was down during it.
func (c *Controller) trackRunEnd(id string, e runEnd) {
	if e.at.IsZero() {
		return
	}
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	// A look between a crash and Docker's restart sees the same end as a
	// plain exit, before the restart shows it was a crash.
	if e.at.Before(t.endedAt) || (e.at.Equal(t.endedAt) && !e.unseen) {
		return
	}
	t.endedAt = e.at
	c.trackRecord(id, func(r *saveplayers.Record) {
		missed := !e.started.IsZero() && r.AsOf.Before(e.started)
		foldOpen(r, t.open, e.at)
		if e.unseen || missed {
			r.Inexact = true
		}
	})
	if e.at.Before(t.lineAt) {
		// Docker started the game again and the new run's lines were read
		// before this end was seen: what is open now is the new run's.
		return
	}
	clear(t.open)
	t.target, t.endedTarget = saveplayers.Basis{}, cmp.Or(t.target, t.resume)
	t.resume = saveplayers.Basis{}
	t.gameTime, t.gameTimeAt = 0, time.Time{}
}

// trackReattach marks the record inexact when Foreman takes on a game that
// was running while Foreman was down (SPEC 8.14). A record that still
// matches the save that loads next shows the game saved nothing since, so
// the run goes on from that save, and the record follows the run's next
// saves (Decision 2026-11-29); otherwise the run's save is not known.
func (c *Controller) trackReattach(id string) {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.target, t.resume = saveplayers.Basis{}, saveplayers.Basis{}
	next, _ := c.loadTarget(id)
	c.trackRecord(id, func(r *saveplayers.Record) {
		r.Inexact = true
		if next != (saveplayers.Basis{}) && r.Basis.Same(next) {
			t.resume = next
		}
	})
}

// liveGameTime returns the last /time reading of the world's running game
// and when it was true. It asks the game nothing: the monitor reads it every
// sampleEvery (SPEC 8.15, 24.7).
func (c *Controller) liveGameTime(id string) (time.Duration, time.Time, bool) {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.gameTime, t.gameTimeAt, !t.gameTimeAt.IsZero()
}

// timeAsk is what tracking knew when a /time ask began, for takeGameTime.
type timeAsk struct {
	ended    time.Time // the world's newest run end
	putBacks uint64    // trackedWorld.putBacks
	// atSave is set for an ask at a finished save, whose answer is always
	// written (SPEC 8.15).
	atSave bool
}

// askBegins is what tracking knows now, for an ask of the world's game
// that begins now.
func (c *Controller) askBegins(id string) timeAsk {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	return timeAsk{ended: t.endedAt, putBacks: t.putBacks}
}

// recordPutBack marks the world's files as being put back by a restore,
// before it swaps them and again after: a /time answer asked before either
// mark is not written into the record (SPEC 6.5, 8.15). An answer written
// before the first mark is written before the swap, which replaces it.
func (c *Controller) recordPutBack(id string) {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.putBacks++
}

// askGameTimeLocked asks the game for /time in the background, unless an
// ask runs already. t.mu is held.
func (c *Controller) askGameTimeLocked(id string, t *trackedWorld) {
	if t.asking {
		return
	}
	ask := timeAsk{ended: t.endedAt, putBacks: t.putBacks, atSave: true}
	if c.spawn(func() { c.readGameTime(id, ask) }) {
		t.asking = true
	}
}

// readGameTime asks the running game for its play time with plain /time,
// never Lua, so achievements stay on (SPEC 8.15), and keeps the answer.
func (c *Controller) readGameTime(id string, ask timeAsk) {
	d, at, err := c.askGameTime(id)
	t := c.tracked(id)
	t.mu.Lock()
	t.asking = false
	t.mu.Unlock()
	if err != nil {
		c.log.Debug("cannot read the game's play time", "world", id, "error", err)
		return
	}
	c.takeGameTime(id, d, at, ask)
}

// takeGameTime keeps a /time answer d, true at at, unless the run it was
// asked of has ended since, or a restore has put the world's files back
// since (recordPutBack). The answer reaches the record, and tells the
// pages, at once for an ask at a finished save, so a stop's last save is
// never dropped, and otherwise at most once a minute (SPEC 8.15).
func (c *Controller) takeGameTime(id string, d time.Duration, at time.Time, ask timeAsk) {
	t := c.tracked(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.endedAt.Equal(ask.ended) || t.putBacks != ask.putBacks {
		return
	}
	t.gameTime, t.gameTimeAt = d, at
	if !ask.atSave && !t.recordedAt.IsZero() && at.Sub(t.recordedAt) < gameTimeEvery {
		return
	}
	t.recordedAt = at
	written := c.trackRecord(id, func(r *saveplayers.Record) {
		r.SetGameTicks(int64(d/time.Second)*saveplayers.TicksPerSecond, at)
	})
	if !written {
		c.world(id).hub.Publish(Update{Kind: UpdateSavePlayers})
	}
}

// askGameTime sends /time to the world's running game.
func (c *Controller) askGameTime(id string) (time.Duration, time.Time, error) {
	rc, _, err := c.liveRCON(c.world(id))
	if err != nil {
		return 0, time.Time{}, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	reply, err := c.execReply(ctx, rc, "/time")
	if err != nil {
		return 0, time.Time{}, err
	}
	at := c.now()
	d, err := ParseTimeReply(reply)
	return d, at, err
}
