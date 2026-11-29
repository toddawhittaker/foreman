package game

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// putRecord writes a record for the save the world loads, true at asOf.
func (r *rig) putPlayersRecord(id string, asOf time.Time) saveplayers.Record {
	r.t.Helper()
	b, ok := r.c.loadTarget(id)
	if !ok {
		r.t.Fatal("the world has no save to load")
	}
	rec := saveplayers.Record{FormatVersion: saveplayers.FormatVersion, Basis: b, AsOf: asOf, TrackedSince: asOf,
		Seed: saveplayers.SeedInfo{At: asOf, Save: b.Save, Result: saveplayers.ResultOK}}
	r.writePlayersRecord(id, rec)
	return rec
}

func (r *rig) writePlayersRecord(id string, rec saveplayers.Record) {
	r.t.Helper()
	data, err := rec.Marshal()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.worlds.WritePlayersRecord(id, data); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) playersRecord(id string) saveplayers.Record {
	r.t.Helper()
	b, err := r.worlds.ReadPlayersRecord(id)
	if err != nil {
		r.t.Fatal(err)
	}
	rec, err := saveplayers.Parse(b, time.Now())
	if err != nil {
		r.t.Fatal(err)
	}
	return rec
}

func trackedOf(rec saveplayers.Record, name string) (saveplayers.Player, bool) {
	i := slices.IndexFunc(rec.Players, func(p saveplayers.Player) bool { return p.Name == name })
	if i < 0 {
		return saveplayers.Player{}, false
	}
	return rec.Players[i], true
}

func joinAt(name string, at time.Time) Event {
	return Event{Kind: KindPlayerJoined, Player: name, Time: at}
}

func leaveAt(name string, at time.Time) Event {
	return Event{Kind: KindPlayerLeft, Player: name, Time: at}
}

// trackT0 is a whole hour a day back, so every moment a test uses is past.
var trackT0 = time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Hour)

// SPEC 8.14: two players on at once each get their whole time.
func TestTrackOverlappingSessions(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Overlap")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", true)
	r.c.trackLine(id, joinAt("bob", trackT0.Add(10*time.Minute)), "", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(31*time.Minute)), "", true)
	r.c.trackLine(id, leaveAt("bob", trackT0.Add(40*time.Minute)), "", true)

	rec := r.playersRecord(id)
	for name, want := range map[string]int64{"ann": 30 * 60, "bob": 30 * 60} {
		p, ok := trackedOf(rec, name)
		if !ok || p.PlayedSeconds() != want {
			t.Errorf("%s: %+v (found %v), want %d tracked seconds", name, p, ok, want)
		}
	}
	if p, _ := trackedOf(rec, "bob"); p.LastSeen == nil || !p.LastSeen.Equal(trackT0.Add(40*time.Minute)) {
		t.Errorf("bob last seen %v, want the leave time", p.LastSeen)
	}
	if !rec.AsOf.Equal(trackT0.Add(40 * time.Minute)) {
		t.Errorf("as of %v, want the last leave", rec.AsOf)
	}
}

// SPEC 8.14: replaying the log after a re-attach never counts a session
// twice, and still counts the part Foreman missed.
func TestTrackReplayCountsOnce(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Replay")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(11*time.Minute)), "", true)
	// The same lines again, as a re-attach replays them, then a session
	// whose lines Foreman read only from the replay.
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", false)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(11*time.Minute)), "", false)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(20*time.Minute)), "", false)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(25*time.Minute)), "", false)

	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 15*60 {
		t.Errorf("ann tracked %d seconds, want %d", p.PlayedSeconds(), 15*60)
	}
}

// SPEC 8.14: time before the record's moment was in the save already.
func TestTrackCountsOnlyAfterTheRecord(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("After")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(-time.Hour)), "", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(5*time.Minute)), "", true)
	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 5*60 {
		t.Errorf("ann tracked %d seconds, want %d", p.PlayedSeconds(), 5*60)
	}
}

// SPEC 8.14: without a record nothing is written; the list starts from a
// read of the save.
func TestTrackWithoutRecordWritesNothing(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("None")
	r.c.trackLine(id, joinAt("ann", trackT0), "", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(time.Minute)), "", true)
	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(2 * time.Minute), unseen: true})
	r.c.trackReattach(id)
	if _, err := r.worlds.ReadPlayersRecord(id); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a record appeared: %v", err)
	}
}

// SPEC 8.14: a new run (a load line) ends the sessions of the run before.
func TestTrackLoadEndsOpenSessions(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Load")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0), "", true)
	r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(3 * time.Minute)}, "base.zip", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(time.Hour)), "", true)
	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 3*60 {
		t.Errorf("ann tracked %d seconds, want %d", p.PlayedSeconds(), 3*60)
	}
}

// SPEC 8.14: a stop closes open sessions when the game ended; a crash also
// marks the record inexact (rule D7).
func TestTrackRunEnd(t *testing.T) {
	for _, crash := range []bool{false, true} {
		r := newRig(t, rigOptions{noRun: true})
		id := r.newWorld("End")
		r.putPlayersRecord(id, trackT0)
		r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(time.Second)}, "base.zip", true)
		r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", true)
		r.c.trackRunEnd(id, runEnd{at: trackT0.Add(21 * time.Minute), started: trackT0, unseen: crash})
		// A later poll of the same stopped container changes nothing.
		r.c.trackRunEnd(id, runEnd{at: trackT0.Add(21 * time.Minute), started: trackT0, unseen: crash})
		rec := r.playersRecord(id)
		if p, _ := trackedOf(rec, "ann"); p.PlayedSeconds() != 20*60 {
			t.Errorf("crash %v: ann tracked %d seconds, want %d", crash, p.PlayedSeconds(), 20*60)
		}
		if rec.Inexact != crash {
			t.Errorf("crash %v: inexact %v", crash, rec.Inexact)
		}
		// The sessions are closed: a later leave line adds nothing.
		r.c.trackLine(id, leaveAt("ann", trackT0.Add(time.Hour)), "", false)
		if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 20*60 {
			t.Errorf("crash %v: a leave after the end counted, %d seconds", crash, p.PlayedSeconds())
		}
	}
}

// SPEC 8.14 (rule D7): a run that began after the record's moment and ended
// with nothing tracked ran while Foreman was down.
func TestTrackRunWhileForemanDown(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Down")
	r.putPlayersRecord(id, trackT0)
	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(2 * time.Hour), started: trackT0.Add(time.Hour)})
	if !r.playersRecord(id).Inexact {
		t.Error("a run Foreman never saw left the record exact")
	}

	id2 := r.newWorld("Seen")
	r.putPlayersRecord(id2, trackT0.Add(2*time.Hour))
	r.c.trackRunEnd(id2, runEnd{at: trackT0.Add(2 * time.Hour), started: trackT0.Add(time.Hour)})
	if r.playersRecord(id2).Inexact {
		t.Error("a run that ended before the record was made marked it inexact")
	}
}

// SPEC 8.14: a save the game finished moves the record to it, so the record
// still matches the save that loads next; but only from the save the run
// went on from. An inexact record moves too, and stays inexact (Decision
// 2026-11-29).
func TestTrackSaveRebases(t *testing.T) {
	cases := []struct {
		name       string
		live       bool
		loaded     string
		inexact    bool
		wantRebase bool
	}{
		{"own run", true, "base.zip", false, true},
		{"replayed load", false, "base.zip", false, false},
		{"other save loaded", true, "older.zip", false, false},
		{"inexact", true, "base.zip", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{noRun: true})
			id := r.newWorld("Rebase")
			rec := r.putPlayersRecord(id, trackT0)
			if tc.inexact {
				rec.Inexact = true
				r.writePlayersRecord(id, rec)
			}
			r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(time.Second)}, tc.loaded, tc.live)
			r.putSave(id, "2.1.24-no-space-age.zip", "_autosave1.zip", time.Now())
			r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(5 * time.Minute)}, "", tc.live)
			after := r.playersRecord(id)
			got := after.Basis.Save
			if rebased := got == "_autosave1.zip"; rebased != tc.wantRebase {
				t.Errorf("basis %s, rebased %v, want %v", got, rebased, tc.wantRebase)
			}
			if after.Inexact != tc.inexact {
				t.Errorf("inexact %v, want %v: a move keeps the flag", after.Inexact, tc.inexact)
			}
		})
	}
}

// A crash is seen by the monitor and marks the record inexact (SPEC 8.14).
func TestCrashMarksRecordInexact(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Crash record")
	r.putPlayersRecord(id, trackT0)
	r.start(id)
	if err := r.game.Join(ContainerName(id), "dave"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { _, ok := trackedOf(r.playersRecord(id), "dave"); return ok }, "the join to reach the record")
	if r.playersRecord(id).Inexact {
		t.Fatal("inexact before the crash")
	}
	if err := r.game.Crash(ContainerName(id), 0, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return r.playersRecord(id).Inexact }, "the crash to mark the record inexact")
}

// A stop closes the open sessions, and a game Foreman takes on after a
// restart marks the record inexact (SPEC 8.14).
func TestStopAndReattachTrackRecord(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Stop record")
	r.putPlayersRecord(id, trackT0)
	r.start(id)
	if err := r.game.Join(ContainerName(id), "erin"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { _, ok := trackedOf(r.playersRecord(id), "erin"); return ok }, "the join to reach the record")

	r.stop()
	if r.playersRecord(id).Inexact {
		t.Fatal("inexact before Foreman restarted")
	}
	c2 := r.newController(rigOptions{})
	r.run(c2)
	eventually(t, func() bool { return r.playersRecord(id).Inexact }, "the re-attach to mark the record inexact")

	joined := r.waitTracked(c2, id, "erin")
	if err := c2.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	// The stop's own save also moves erin's last seen, so the wait is for
	// the run's end itself.
	tw := c2.tracked(id)
	var open map[string]time.Time
	var ended time.Time
	eventually(t, func() bool {
		tw.mu.Lock()
		defer tw.mu.Unlock()
		open, ended = maps.Clone(tw.open), tw.endedAt
		return !ended.IsZero()
	}, "the stop's end to be taken in")
	if len(open) != 0 {
		t.Errorf("sessions %v open after the run ended at %v", open, ended)
	}
	p, _ := trackedOf(r.playersRecord(id), "erin")
	if p.LastSeen == nil || !p.LastSeen.After(joined) || !p.LastSeen.Equal(ended) {
		t.Errorf("erin last seen %v, want the stop's end %v (joined %v)", p.LastSeen, ended, joined)
	}
}

// tracked waits until c knows player is on, and returns their join time.
func (r *rig) waitTracked(c *Controller, id, player string) time.Time {
	r.t.Helper()
	var at time.Time
	eventually(r.t, func() bool {
		tw := c.tracked(id)
		tw.mu.Lock()
		defer tw.mu.Unlock()
		var ok bool
		at, ok = tw.open[player]
		return ok
	}, "%s to be tracked as on", player)
	return at
}

// SPEC 8.15: a page makes Foreman ask /time at most once a minute.
func TestGameTimeAskedOnceAMinute(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Time")
	r.start(id)
	asks := func() int {
		return len(slices.DeleteFunc(r.commands(id), func(c string) bool { return c != "/time" }))
	}
	r.c.liveGameTime(id)
	eventually(t, func() bool { return asks() == 1 }, "one /time")
	eventually(t, func() bool {
		tw := r.c.tracked(id)
		tw.mu.Lock()
		defer tw.mu.Unlock()
		return !tw.asking
	}, "the ask to end")
	r.c.liveGameTime(id)
	r.clock.Advance(30 * time.Second)
	r.c.liveGameTime(id)
	time.Sleep(50 * time.Millisecond)
	if n := asks(); n != 1 {
		t.Errorf("%d /time commands within a minute, want 1", n)
	}
	r.clock.Advance(31 * time.Second)
	r.c.liveGameTime(id)
	eventually(t, func() bool { return asks() == 2 }, "a second /time after a minute")
}

// SPEC 8.15: the /time answer becomes the record's game time.
func TestGameTimeReachesRecord(t *testing.T) {
	if _, err := ParseTimeReply("1 minute"); err != nil {
		t.Skipf("the /time parser is not built yet: %v", err)
	}
	r := newRig(t, rigOptions{})
	id := r.newWorld("Time record")
	r.putPlayersRecord(id, trackT0)
	r.start(id)
	var d time.Duration
	eventually(t, func() bool {
		var ok bool
		d, _, ok = r.c.liveGameTime(id)
		return ok
	}, "a /time reading")
	if got, want := r.playersRecord(id).GameTicks, int64(d/time.Second)*saveplayers.TicksPerSecond; got != want {
		t.Errorf("game ticks %d, want %d from %v", got, want, d)
	}
}

// updatePlayersRecord gives a zero record for a missing or bad file, and
// writes only a record with a format version (SPEC 8.14, 14.6).
func TestUpdatePlayersRecord(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Update")
	called := false
	err := r.c.updatePlayersRecord(id, func(rec *saveplayers.Record) error {
		called = true
		if rec.FormatVersion != 0 {
			t.Errorf("a missing record read as %+v", rec)
		}
		return nil
	})
	if err != nil || !called {
		t.Fatalf("err %v, called %v", err, called)
	}
	if _, err := r.worlds.ReadPlayersRecord(id); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a zero record was written: %v", err)
	}
	r.writeFile(id, world.PlayersFile, []byte("not json"))
	want := errors.New("refused")
	if err := r.c.updatePlayersRecord(id, func(rec *saveplayers.Record) error {
		if rec.FormatVersion != 0 {
			t.Errorf("a bad record read as %+v", rec)
		}
		return want
	}); !errors.Is(err, want) {
		t.Errorf("f's error came back as %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.worldDir(id), world.PlayersFile)); string(b) != "not json" { //nolint:gosec // the test's own folder
		t.Errorf("a refused update wrote %q", b)
	}
}

// SPEC 8.14: a join line of an ended run, read again, opens no session that
// the next run would count through the time the game was stopped.
func TestTrackIgnoresLinesOfAnEndedRun(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Ended")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", true)
	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(11 * time.Minute)})
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", false)
	r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(5 * time.Hour)}, "base.zip", true)
	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 10*60 {
		t.Errorf("ann tracked %d seconds, want %d", p.PlayedSeconds(), 10*60)
	}
}

// SPEC 8.14: the log followed anew within a run replays a join after its
// leave; the player stays off.
func TestTrackIgnoresLinesReadAgain(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Again")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", true)
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(11*time.Minute)), "", true)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(time.Minute)), "", false)
	r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(time.Hour)}, "", false)
	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 10*60 {
		t.Errorf("ann played %d seconds, want %d", p.PlayedSeconds(), 10*60)
	}
}

// SPEC 8.14: a stop's last save line, read after the monitor saw the stop,
// still moves the record to that save, so it matches the save that loads
// next. A late join is still dropped.
func TestTrackLateSaveAfterStopRebases(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Late save")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(time.Second)}, "base.zip", true)
	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(10 * time.Minute), started: trackT0})
	r.putSave(id, "2.1.24-no-space-age.zip", "_autosave1.zip", time.Now())
	r.c.trackLine(id, joinAt("ann", trackT0.Add(8*time.Minute)), "", true)
	r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(9 * time.Minute)}, "", true)
	rec := r.playersRecord(id)
	if want, _ := r.c.loadTarget(id); !rec.Basis.Same(want) {
		t.Errorf("basis %+v, want the save that loads next %+v", rec.Basis, want)
	}
	if _, ok := trackedOf(rec, "ann"); ok {
		t.Error("a join read after the stop was taken in")
	}
}

// SPEC 8.14: a crash end the monitor reports after the restarted run's
// lines were read marks the record inexact but keeps the new run's
// sessions open.
func TestTrackLateCrashKeepsNewRun(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Late crash")
	r.putPlayersRecord(id, trackT0)
	r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(4 * time.Minute)}, "base.zip", true)
	r.c.trackLine(id, joinAt("ann", trackT0.Add(5*time.Minute)), "", true)
	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(3 * time.Minute), unseen: true})
	tw := r.c.tracked(id)
	tw.mu.Lock()
	_, open := tw.open["ann"]
	target := tw.target
	tw.mu.Unlock()
	if !open || target == (saveplayers.Basis{}) {
		t.Errorf("the new run's state was cleared: ann open %v, target %+v", open, target)
	}
	if !r.playersRecord(id).Inexact {
		t.Error("the crash did not mark the record inexact")
	}
	r.c.trackLine(id, leaveAt("ann", trackT0.Add(15*time.Minute)), "", true)
	if p, _ := trackedOf(r.playersRecord(id), "ann"); p.PlayedSeconds() != 10*60 {
		t.Errorf("ann played %d seconds, want %d", p.PlayedSeconds(), 10*60)
	}
}

// SPEC 8.15: a /time answer that comes back after its run ended is dropped,
// and a kept one tells the pages once.
func TestGameTimeAnswerKeptOnlyForItsRun(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Late time")
	r.putPlayersRecord(id, trackT0)
	updates, stop := r.c.world(id).hub.Subscribe()
	defer stop()

	r.c.takeGameTime(id, time.Hour, trackT0.Add(time.Minute), time.Time{})
	if got := r.playersRecord(id).GameTicks; got != 3600*saveplayers.TicksPerSecond {
		t.Errorf("game ticks %d after a kept answer", got)
	}
	if n := countUpdates(updates, UpdateSavePlayers); n != 1 {
		t.Errorf("%d updates for one answer, want 1", n)
	}

	r.c.trackRunEnd(id, runEnd{at: trackT0.Add(2 * time.Minute), started: trackT0})
	countUpdates(updates, UpdateSavePlayers)
	r.c.takeGameTime(id, 2*time.Hour, trackT0.Add(3*time.Minute), time.Time{})
	if got := r.playersRecord(id).GameTicks; got != 3600*saveplayers.TicksPerSecond {
		t.Errorf("game ticks %d: an answer from an ended run was kept", got)
	}
	tw := r.c.tracked(id)
	tw.mu.Lock()
	kept := tw.gameTimeAt
	tw.mu.Unlock()
	if !kept.IsZero() {
		t.Error("an answer from an ended run is shown")
	}
}

// countUpdates drains ch and counts the updates of kind k.
func countUpdates(ch <-chan Update, k UpdateKind) int {
	n := 0
	for {
		select {
		case u := <-ch:
			if u.Kind == k {
				n++
			}
		default:
			return n
		}
	}
}

// SPEC 8.14: the game writes its save again as it quits, and logs no
// "Saving finished" for it, only "Goodbye" once the file is whole
// (testdata/README.md, section 3). The record moves to that save, so after
// a stop or a restart it still matches the save that loads and the page
// still shows each player's play time; also when the monitor saw the stop
// before the line was read.
func TestTrackExitSaveRebases(t *testing.T) {
	for _, tc := range []struct{ endFirst, inexact bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		endFirst := tc.endFirst
		name := "line first"
		if endFirst {
			name = "end first"
		}
		if tc.inexact {
			// An inexact record follows the quit save too (Decision
			// 2026-11-29).
			name += " inexact"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{noRun: true})
			id := r.newWorld("Exit save")
			rec0 := r.putPlayersRecord(id, trackT0)
			if tc.inexact {
				rec0.Inexact = true
				r.writePlayersRecord(id, rec0)
			}
			r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(time.Second)}, "base.zip", true)
			// The stop's /server-save, then the save as the game quits,
			// which rewrites the same file.
			r.putSave(id, "2.1.24-no-space-age.zip", "base.zip", time.Now().Add(-time.Minute))
			r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(5 * time.Minute)}, "", true)
			r.putSave(id, "2.1.24-space-age.zip", "base.zip", time.Now())
			if endFirst {
				r.c.trackRunEnd(id, runEnd{at: trackT0.Add(6 * time.Minute), started: trackT0})
			}
			r.c.trackLine(id, ParseLine(trackT0.Add(5*time.Minute+time.Second).Format(time.RFC3339Nano)+"   65.272 Goodbye"), "", true)
			rec := r.playersRecord(id)
			want, _ := r.c.loadTarget(id)
			if !rec.Basis.Same(want) {
				t.Errorf("basis %+v, want the save that loads next %+v", rec.Basis, want)
			}
			if rec.Inexact != tc.inexact {
				t.Errorf("inexact %v, want %v", rec.Inexact, tc.inexact)
			}
		})
	}
}

// Decision 2026-11-29: a game Foreman takes on after its own restart marks
// the record inexact, and when the record still matches the save that loads
// next, the run's saves move it on: the log read again from the run's start
// does not stop that, and the record keeps its players and stays inexact.
// A record for another save does not move: the run's save is not known.
func TestTrackReattachedRunRebases(t *testing.T) {
	for _, matched := range []bool{true, false} {
		t.Run(map[bool]string{true: "record matched", false: "record for another save"}[matched], func(t *testing.T) {
			r := newRig(t, rigOptions{noRun: true})
			id := r.newWorld("Reattach")
			rec := r.putPlayersRecord(id, trackT0)
			rec.Players = []saveplayers.Player{{Name: "ann", SeededTicks: 216000}}
			r.writePlayersRecord(id, rec)
			if !matched {
				r.putSave(id, "2.1.24-no-space-age.zip", "_autosave2.zip", time.Now().Add(-30*time.Minute))
			}
			r.c.trackReattach(id)
			// The run's log, read again from its start.
			r.c.trackLine(id, Event{Kind: KindLoadStarted, Time: trackT0.Add(time.Second)}, "base.zip", false)
			r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(2 * time.Minute)}, "", false)
			// The run's next save, live.
			r.putSave(id, "2.1.24-no-space-age.zip", "_autosave1.zip", time.Now())
			r.c.trackLine(id, Event{Kind: KindSaveFinished, Time: trackT0.Add(5 * time.Minute)}, "", true)
			after := r.playersRecord(id)
			want, _ := r.c.loadTarget(id)
			if after.Basis.Same(want) != matched {
				t.Errorf("basis %+v, load target %+v: moved %v, want %v", after.Basis, want, !matched, matched)
			}
			if !after.Inexact {
				t.Error("the re-attach did not mark the record inexact")
			}
			if p, ok := trackedOf(after, "ann"); !ok || p.SeededTicks != 216000 {
				t.Errorf("ann %+v (present %v), want kept", p, ok)
			}
		})
	}
}
