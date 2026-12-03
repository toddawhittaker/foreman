package game

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync"
	"time"

	saveplayersmod "github.com/toddawhittaker/foreman/internal/game/saveplayers"
	"github.com/toddawhittaker/foreman/internal/gameenv"
	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The "players in this save" the world page shows (SPEC 8.14), and the read
// of a copy of the save that seeds them (SPEC 8.16).

// The states of a SavePlayersView.
const (
	SavePlayersReady        = "ready"         // a record matches the save that loads
	SavePlayersReading      = "reading"       // a read is running; Players is the record's list so far
	SavePlayersTrackedOnly  = "tracked-only"  // a read failed; see Failure
	SavePlayersNone         = "none"          // no save to read, or no record yet
	SavePlayersNotSupported = "not-supported" // the world's game cannot be read
)

// SavePlayersMemory is the memory limit of a players read: a read takes
// about as much as running the save (SPEC 8.16).
const SavePlayersMemory = 12 << 30

// savePlayersControl is the helper mod a players read runs with.
var savePlayersControl = controlMod{
	kind:      gameenv.KindSavePlayers,
	what:      "save players",
	name:      saveplayersmod.ModName,
	dir:       saveplayersmod.ModDir,
	control:   saveplayersmod.Control,
	params:    ":",
	output:    gameenv.SavePlayersFile,
	maxOutput: saveplayers.MaxOutputBytes,
	memory:    SavePlayersMemory,
}

// savePlayersMod is the players read: its one small output file is read from
// the tmpfs, and lists the mods the game loaded for the check after the run.
var savePlayersMod = saveCopyMod{controlMod: savePlayersControl, activeMods: savePlayersActiveMods}

// savePlayersActiveMods reads the mods the game loaded from the helper's
// output in the work folder dir.
func savePlayersActiveMods(base *os.Root, dir string) ([]saveplayers.Mod, error) {
	b, err := readControlModOutput(base, dir, savePlayersControl)
	if err != nil {
		return nil, err
	}
	seed, err := saveplayers.ParseSeed(b)
	if err != nil {
		return nil, err
	}
	return seed.Mods, nil
}

// seedState is the reads of players records in flight, by world id. A read
// that failed is remembered in the record itself, so it is not tried again
// until the save changes or an admin asks.
type seedState struct {
	mu sync.Mutex
	// running counts the reads of each world: one a view started, and the
	// one a start runs before its container (readPlayersBeforeStart).
	running map[string]int
	// read runs the save and returns the save it read and the helper's
	// output. Nil means readSavePlayers; tests replace it.
	read func(ctx context.Context, id string) (saveplayers.Basis, []byte, error)
	// gameTime is the running world's last /time reading (SPEC 8.15). Nil
	// means liveGameTime; tests replace it.
	gameTime func(id string) (d time.Duration, at time.Time, ok bool)
	// noAuto is Config.NoAutoPlayersRead: only a click starts a read.
	noAuto bool
	// unkept is, by world id, the save a read ran on whose result could not
	// be kept, as the world is a newer Foreman's (SPEC 5.1). No read starts
	// by itself again for that save while the world stays newer.
	unkept map[string]saveplayers.Basis
	// beforeKeep is a test seam, called after a read's result is checked
	// and before it is written. Nil in production.
	beforeKeep func(id string)
}

// SavePlayersView is what the web layer shows of a world's players record.
type SavePlayersView struct {
	// State is one of the SavePlayers* constants.
	State string
	// Failure is the failure id when State is "tracked-only".
	Failure      string
	Save         string
	TrackedSince time.Time
	// GameTime is the save's total play time, true when GameTimeKnown.
	GameTime      time.Duration
	GameTimeKnown bool
	// Inexact is true when Foreman may have missed play time (a crash, or
	// Foreman down during a run) since the record was read.
	Inexact bool
	// Stale is true when the record was made for an older save than the
	// one that loads next: its players and totals are those of AsOf, the
	// moment the record's totals are true for (Decision 2026-11-29).
	Stale   bool
	AsOf    time.Time
	Players []SavePlayer
}

// SavePlayer is one player of the save.
type SavePlayer struct {
	Name     string
	PlayTime time.Duration
	Online   bool
	LastSeen time.Time
	// BeforeForeman is true when the play time is from before Foreman
	// tracked this world.
	BeforeForeman bool
}

// SavePlayers returns the view and starts a read if one is due and allowed
// (SPEC 8.16). It never waits for a run: a read's result arrives as an
// UpdateSavePlayers.
//
// A read is due when the record is missing, unreadable, made for another
// save than the one that loads next, or inexact. It starts by itself only
// while no game runs on this Foreman, and before a start (SPEC 8.14).
//
// A record made for another save still gives its players and totals, marked
// Stale, and a read that runs keeps showing them (Decision 2026-11-29).
func (c *Controller) SavePlayers(ctx context.Context, id string) (SavePlayersView, error) {
	target, found, err := c.worlds.LoadTarget(id)
	if err != nil {
		return SavePlayersView{}, err
	}
	if !found {
		return SavePlayersView{State: SavePlayersNone}, nil
	}
	rec, have, newer := c.readPlayersRecord(id)
	matches := have && sameSave(rec.Basis, target)
	due := !matches || rec.Inexact
	reading := c.seedRunning(id)
	// A record from a newer Foreman is replaced only on a click, so a
	// downgrade does not lose it.
	if !reading && due && !newer && !c.seeds.noAuto && !c.seedUnkept(id, target) && c.noGameRuns() {
		reading = c.startSeed(id)
	}
	v := SavePlayersView{State: SavePlayersNone, Save: target.Name}
	if have {
		v = c.savePlayersView(id, rec)
		v.Stale = !matches
		// A player chooses their own name, so the world's secrets are
		// masked in it, as for the players online (SPEC 14.8). The record
		// keeps the names as the save has them. The settings are read
		// too, since a stopped world's run may hold no secrets.
		fromSettings, err := c.settingsSecrets(id)
		if err != nil {
			return SavePlayersView{}, err
		}
		secrets := append(slices.Clone(c.world(id).runSecrets()), fromSettings...)
		for i := range v.Players {
			v.Players[i].Name = SafePlayerName(v.Players[i].Name, secrets...)
		}
	}
	if reading {
		v.State = SavePlayersReading
	}
	// While the world runs, total play time is the game's own /time
	// reading (SPEC 8.15).
	if c.Status(id).State == StateRunning {
		gameTime := c.seeds.gameTime
		if gameTime == nil {
			gameTime = c.liveGameTime
		}
		if d, _, ok := gameTime(id); ok {
			v.GameTime, v.GameTimeKnown = d, true
		}
	}
	return v, nil
}

// ReadSavePlayersAgain reads the newest save again, on an admin's click. It
// is allowed beside a running game (SPEC 8.16). A read already running is
// the read asked for. A read changes no file the game uses, so it is not
// audited (SPEC 8.14).
func (c *Controller) ReadSavePlayersAgain(ctx context.Context, id string, by Actor) error {
	if _, err := c.worlds.Get(ctx, id); err != nil {
		return err
	}
	if !c.seedRunning(id) && !c.startSeed(id) {
		return context.Canceled
	}
	return nil
}

// readPlayersRecord returns the world's record, and false when there is none
// or it is refused; a read by itself may then replace it. newer is true when
// the record is from a newer Foreman, which only a click replaces.
func (c *Controller) readPlayersRecord(id string) (rec saveplayers.Record, ok, newer bool) {
	b, err := c.worlds.ReadPlayersRecord(id)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.log.Warn("cannot read the players record", "world", id, "error", err)
		}
		return saveplayers.Record{}, false, false
	}
	rec, err = saveplayers.Parse(b, c.now())
	if err != nil {
		newer = errors.Is(err, saveplayers.ErrNewerFormat)
		c.log.Warn("the players record is refused", "world", id, "newer", newer, "error", err)
		return saveplayers.Record{}, false, newer
	}
	return rec, true, false
}

// savePlayersView turns a record into the page's view.
func (c *Controller) savePlayersView(id string, rec saveplayers.Record) SavePlayersView {
	v := SavePlayersView{
		State: SavePlayersReady, Save: rec.Basis.Save, TrackedSince: rec.TrackedSince,
		GameTime: time.Duration(rec.GameSeconds()) * time.Second,
		// A good read of a save at tick 0 is a known zero (SPEC 8.15).
		GameTimeKnown: rec.GameTicks > 0 || rec.Seeded(),
		Inexact:       rec.Inexact,
		AsOf:          rec.AsOf,
	}
	if rec.Seed.Result != saveplayers.ResultOK {
		v.State, v.Failure = SavePlayersTrackedOnly, rec.Seed.Result
	}
	online := map[string]bool{}
	if c.Status(id).State == StateRunning {
		names := make([]string, len(rec.Players))
		for i, p := range rec.Players {
			names[i] = p.Name
		}
		for _, p := range c.world(id).joins.Online(names, c.now()) {
			online[p.Name] = !p.Joined.IsZero()
		}
	}
	for _, p := range rec.Players {
		sp := SavePlayer{
			Name:          p.Name,
			PlayTime:      time.Duration(p.PlayedSeconds()) * time.Second,
			Online:        online[p.Name],
			BeforeForeman: p.SeededTicks > 0,
		}
		if p.LastSeen != nil {
			sp.LastSeen = *p.LastSeen
		}
		v.Players = append(v.Players, sp)
	}
	return v
}

// noGameRuns reports whether no world's game runs on this Foreman, so a read
// may start by itself. A world whose state is not known counts as running.
func (c *Controller) noGameRuns() bool {
	for _, w := range c.allRuns() {
		if c.Status(w.id).State != StateStopped {
			return false
		}
	}
	return true
}

func (c *Controller) seedRunning(id string) bool {
	c.seeds.mu.Lock()
	defer c.seeds.mu.Unlock()
	return c.seeds.running[id] > 0
}

// beginSeed counts a read of the world as running and tells the world's
// pages, unless alone is set and a read of the world runs already. It
// reports whether it counted one; seedEnded ends it.
func (c *Controller) beginSeed(id string, alone bool) bool {
	s := &c.seeds
	s.mu.Lock()
	if alone && s.running[id] > 0 {
		s.mu.Unlock()
		return false
	}
	if s.running == nil {
		s.running = map[string]int{}
	}
	s.running[id]++
	s.mu.Unlock()
	c.world(id).hub.Publish(Update{Kind: UpdateSavePlayers})
	return true
}

// seedEnded ends a read beginSeed counted and tells the world's pages.
func (c *Controller) seedEnded(id string) {
	c.seeds.mu.Lock()
	if c.seeds.running[id]--; c.seeds.running[id] <= 0 {
		delete(c.seeds.running, id)
	}
	c.seeds.mu.Unlock()
	c.world(id).hub.Publish(Update{Kind: UpdateSavePlayers})
}

// playersReadDue reports whether the world's record is missing, unreadable,
// made for another save than the one that loads next, or inexact. A record
// from a newer Foreman is replaced only on a click, so it is never due.
func (c *Controller) playersReadDue(id string) bool {
	target, found, err := c.worlds.LoadTarget(id)
	if err != nil || !found {
		return false
	}
	rec, have, newer := c.readPlayersRecord(id)
	return !newer && (!have || !sameSave(rec.Basis, target) || rec.Inexact)
}

// readPlayersBeforeStart reads the world's players before its game starts,
// when the record is due and no game runs on this Foreman, so a world that
// always runs is still read: at a start, a switch that starts, and a restart
// or a restore that starts once its stop is done (SPEC 8.14, Decision
// 2026-11-29). The caller holds the world's lock,
// and its start has not made the container yet, so the read neither takes
// the lock nor is refused as the world is starting. The read has its usual
// memory limit and time (SPEC 8.16), and its result reaches the pages as it
// lands. A read that fails is recorded as any other; one that fails or is
// cancelled never stops the start.
func (c *Controller) readPlayersBeforeStart(ctx context.Context, id string) {
	if c.seeds.noAuto || !c.playersReadDue(id) || !c.noGameRunsNow() {
		return
	}
	c.beginSeed(id, false)
	defer c.seedEnded(id)
	c.log.Info("reading the players of the save before the game starts", "world", id)
	c.keepSeed(withWorldLockHeld(ctx, id), id)
}

// noGameRunsNow is noGameRuns for a start under way: a world in an
// operation counts by its game, not by what the operation shows, so a
// restart whose stop is done counts as stopped.
func (c *Controller) noGameRunsNow() bool {
	for _, w := range c.allRuns() {
		w.mu.Lock()
		s, _ := c.gameStateLocked(w, w.opDone == nil)
		w.mu.Unlock()
		if s != StateStopped {
			return false
		}
	}
	return true
}

// startSeed starts a read of the world's save unless one runs. It reports
// whether a read is running; false only after shutdown.
func (c *Controller) startSeed(id string) bool {
	if !c.beginSeed(id, true) {
		return true
	}
	if !c.spawn(func() { c.runSeed(id) }) {
		c.seedEnded(id)
		return false
	}
	return true
}

// runSeed reads the save, writes the record when the save that loads next is
// still the one read, and tells the world's pages. It runs in the
// controller's context, so a page that goes away does not stop it; a start
// of the world does (cancelSaveCopies).
func (c *Controller) runSeed(id string) {
	defer c.seedEnded(id)
	c.keepSeed(c.ctx, id)
}

// keepSeed reads the save in ctx and writes the record when the save that
// loads next is still the one read. On a newer Foreman's world nothing is
// kept, and the read is remembered so page loads do not run it again for
// the same save (SPEC 5.1, 8.16): one that failed before it finished, one
// whose world was newer when it ended, and one whose world turned newer
// before the write.
func (c *Controller) keepSeed(ctx context.Context, id string) {
	rec, ok := c.seedRecord(ctx, id)
	if !ok {
		// A cancelled read is tried again: a start or an operation ended it.
		if ctx.Err() == nil {
			if target, found, err := c.worlds.LoadTarget(id); err == nil && found {
				c.unkeptIfNewer(id, basisOfSave(target))
			}
		}
		return
	}
	after, found, err := c.worlds.LoadTarget(id)
	if err != nil || !found || !sameSave(rec.Basis, after) {
		c.log.Info("the save changed during the players read, so the result is not kept", "world", id)
		return
	}
	if c.unkeptIfNewer(id, rec.Basis) {
		return
	}
	if c.seeds.beforeKeep != nil {
		c.seeds.beforeKeep(id)
	}
	err = c.updatePlayersRecord(id, func(r *saveplayers.Record) error {
		keepLastSeen(&rec, *r)
		*r = rec
		return nil
	})
	if err != nil {
		c.log.Warn("cannot write the players record", "world", id, "error", err)
	}
	// The write refuses a world made newer since the check above.
	c.unkeptIfNewer(id, rec.Basis)
}

// unkeptIfNewer remembers basis as a read whose result could not be kept,
// and reports true, when the world is a newer Foreman's. The memory's lock
// is held across the read of world.json, so seedUnkept cannot forget the
// entry between that read and the write.
func (c *Controller) unkeptIfNewer(id string, basis saveplayers.Basis) bool {
	c.seeds.mu.Lock()
	defer c.seeds.mu.Unlock()
	if meta, err := c.readMeta(id); err != nil || !meta.Newer() {
		return false
	}
	c.log.Info("a newer Foreman wrote this world, so the players read is not kept", "world", id)
	if c.seeds.unkept == nil {
		c.seeds.unkept = map[string]saveplayers.Basis{}
	}
	c.seeds.unkept[id] = basis
	return true
}

// seedRecord makes the record a read gives: from the save's figures, or a
// failed seed. It reports false when nothing should be written: no save, or
// a run that did not finish for a reason that is not the save's (the slot
// was busy, a start cancelled it), so the next view tries again.
func (c *Controller) seedRecord(ctx context.Context, id string) (saveplayers.Record, bool) {
	target, found, err := c.worlds.LoadTarget(id)
	if err != nil || !found {
		return saveplayers.Record{}, false
	}
	basis := basisOfSave(target)
	read := c.seeds.read
	if read == nil {
		read = c.readSavePlayers
	}
	readBasis, out, err := read(ctx, id)
	if readBasis.Save != "" {
		basis = readBasis
	}
	if err != nil {
		result := seedFailure(err)
		if result == "" {
			c.log.Info("the players read did not finish", "world", id, "error", err)
			return saveplayers.Record{}, false
		}
		c.log.Info("the players read failed", "world", id, "result", result, "error", err)
		return saveplayers.Failed(result, basis, c.now()), true
	}
	seed, err := saveplayers.ParseSeed(out)
	if err != nil {
		c.log.Info("the players read made no usable output", "world", id, "error", err)
		return saveplayers.Failed(saveplayers.ResultBadOutput, basis, c.now()), true
	}
	return saveplayers.FromSeed(seed, basis, c.now()), true
}

// readSavePlayers runs the save with the players helper and returns its
// output.
func (c *Controller) readSavePlayers(ctx context.Context, id string) (saveplayers.Basis, []byte, error) {
	var out []byte
	basis, err := c.runSaveCopy(ctx, id, savePlayersMod, func(base *os.Root, dir string) error {
		b, err := readControlModOutput(base, dir, savePlayersControl)
		out = b
		return err
	})
	return basis, out, err
}

// seedUnkept reports whether a read of target already finished and could
// not be kept, and the world is still a newer Foreman's. A world no longer
// newer forgets it, so its next view reads again. The check and the
// forgetting are one step under the memory's lock, so an entry another read
// writes meanwhile is not lost.
func (c *Controller) seedUnkept(id string, target world.Save) bool {
	c.seeds.mu.Lock()
	defer c.seeds.mu.Unlock()
	b, ok := c.seeds.unkept[id]
	if !ok || !sameSave(b, target) {
		return false
	}
	if meta, err := c.readMeta(id); err == nil && meta.Newer() {
		return true
	}
	delete(c.seeds.unkept, id)
	return false
}

// seedFailure maps a run's error to its failure id, or "" for an error that
// is not the save's.
func seedFailure(err error) string {
	switch {
	case errors.Is(err, ErrSaveCopyImageMissing):
		return saveplayers.ResultImageMissing
	case errors.Is(err, ErrSaveCopyOutOfMemory):
		return saveplayers.ResultOutOfMemory
	case errors.Is(err, ErrSaveCopyTimeout):
		return saveplayers.ResultTimeout
	case errors.Is(err, ErrSaveCopyModsDiffer):
		return saveplayers.ResultModsDiffer
	case errors.Is(err, ErrSaveCopySaveNewer):
		return saveplayers.ResultSaveNewer
	case errors.Is(err, ErrSaveCopyBadOutput):
		return saveplayers.ResultBadOutput
	}
	return ""
}

// keepLastSeen copies the last seen dates of the old record into the new
// one, by name, since a read of the save cannot know them (SPEC 8.14).
func keepLastSeen(rec *saveplayers.Record, old saveplayers.Record) {
	seen := map[string]*time.Time{}
	for _, p := range old.Players {
		if p.LastSeen != nil && !p.LastSeen.After(rec.AsOf) {
			seen[asciiLower(p.Name)] = p.LastSeen
		}
	}
	for i := range rec.Players {
		if rec.Players[i].LastSeen == nil {
			rec.Players[i].LastSeen = seen[asciiLower(rec.Players[i].Name)]
		}
	}
}

// asciiLower lowers ASCII letters only, as player names compare.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// sameSave reports whether a record's basis is the save s.
func sameSave(b saveplayers.Basis, s world.Save) bool {
	return b.Save == s.Name && b.Size == s.Size && b.Modified.Equal(s.ModTime)
}
