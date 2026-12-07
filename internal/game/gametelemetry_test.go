package game

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The metric names this package writes (SPEC 24.6).
const (
	metricStarts    = "foreman_game_starts_total"
	metricCrashes   = "foreman_game_crashes_total"
	metricOOMKills  = "foreman_game_oom_kills_total"
	metricOperation = "foreman_operation_duration_seconds"
)

func startsOf(world string, result telemetry.Result) float64 {
	return telemetry.Read(metricStarts, map[string]string{"world": world, "result": string(result)})
}

func opsOf(op telemetry.Op, result telemetry.Result) float64 {
	return telemetry.Read(metricOperation, map[string]string{"op": string(op), "result": string(result)})
}

// waitReading waits until the sampler has read the running game once.
func (r *rig) waitReading(id string) Status {
	r.t.Helper()
	var st Status
	eventually(r.t, func() bool {
		st = r.c.Status(id)
		return st.TicksKnown
	}, "a reading of the game's ticks")
	return st
}

// SPEC 24.3, 24.7, 8.15: the monitor reads plain /time and /players online
// while the game is in game, and Status returns what it holds without
// sending RCON. The online list is the one the last reading saw.
func TestStatusSendsNoRCON(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Readings status")
	r.start(id)
	st := r.waitReading(id)
	if st.Ticks < 0 || st.Ticks%saveplayers.TicksPerSecond != 0 {
		t.Errorf("ticks %d, want whole /time seconds times 60", st.Ticks)
	}
	if len(st.Online) != 0 {
		t.Errorf("online %v, want nobody", st.Online)
	}
	time.Sleep(100 * time.Millisecond) // the reading's /players online lands
	before := len(r.commands(id))
	for range 200 {
		r.c.Status(id)
	}
	time.Sleep(100 * time.Millisecond) // several monitor polls
	if after := len(r.commands(id)); after != before {
		t.Errorf("%d RCON commands sent during 200 Status calls and no reading due, want 0: %v",
			after-before, r.commands(id)[before:])
	}

	if err := r.game.Join(ContainerName(id), "zed"); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return slices.Equal(r.c.Status(id).Online, []string{"zed"}) },
		"the next reading to see zed online, have %v", func() any { return r.c.Status(id).Online })

	for _, cmd := range r.commands(id) {
		if cmd != "/time" && cmd != "/players online" {
			t.Errorf("the game was sent %q; readings send only /time and /players online", cmd)
		}
	}
	if !slices.Contains(r.commands(id), "/time") || !slices.Contains(r.commands(id), "/players online") {
		t.Errorf("commands %v, want /time and /players online", r.commands(id))
	}
}

// SPEC 24.7: a new world's server settings have auto_pause on, so with
// nobody online the game reads as paused, with no UPS; a join unpauses it.
func TestPausedWhileNobodyOnline(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Readings paused")
	r.start(id)
	r.waitReading(id)
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return r.c.Status(id).Paused }, "the game to read as paused")
	if st := r.c.Status(id); st.UPSKnown {
		t.Errorf("UPS %v known while paused", st.UPS)
	}
	if err := r.game.Join(ContainerName(id), "ann"); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return !r.c.Status(id).Paused }, "a join to unpause the game")
}

// SPEC 24.7: with auto_pause off, nobody online is not paused, and two
// readings give a UPS.
func TestNotPausedWithoutAutoPause(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Readings no pause")
	r.writeFile(id, path.Join(world.ConfigDir, world.ServerSettingsFile), []byte(`{"name": "x", "auto_pause": false}`))
	r.start(id)
	r.waitReading(id)
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return r.c.Status(id).UPSKnown }, "a UPS from two readings")
	if r.c.Status(id).Paused {
		t.Error("paused with auto_pause off")
	}
}

// SPEC 24.7: a restart is a new run, so its first reading gives no UPS.
func TestUPSAbsentAfterRestart(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Readings restart")
	r.writeFile(id, path.Join(world.ConfigDir, world.ServerSettingsFile), []byte(`{"name": "x", "auto_pause": false}`))
	r.start(id)
	r.waitReading(id)
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return r.c.Status(id).UPSKnown }, "a UPS from two readings")
	if err := r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	st := r.c.Status(id)
	if st.UPSKnown {
		t.Errorf("UPS %v known right after a restart", st.UPS)
	}
	r.waitReading(id)
	if st := r.c.Status(id); st.UPSKnown {
		t.Errorf("UPS %v known after the restarted run's first reading", st.UPS)
	}
}

// SPEC 8.15: the /time reading is written into the players record at most
// once a minute, however often it is read.
func TestGameTimeRecordWrittenOnceAMinute(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Readings record")
	r.putPlayersRecord(id, trackT0)
	ticks := func() int64 { return r.playersRecord(id).GameTicks }
	r.c.takeGameTime(id, 100*time.Second, trackT0, timeAsk{})
	if got := ticks(); got != 6000 {
		t.Fatalf("game ticks %d after the first reading, want 6000", got)
	}
	r.c.takeGameTime(id, 120*time.Second, trackT0.Add(20*time.Second), timeAsk{})
	r.c.takeGameTime(id, 140*time.Second, trackT0.Add(40*time.Second), timeAsk{})
	if got := ticks(); got != 6000 {
		t.Errorf("game ticks %d: the record was written again within a minute", got)
	}
	// The reading is still kept for pages.
	if d, _, ok := r.c.liveGameTime(id); !ok || d != 140*time.Second {
		t.Errorf("live game time %v (%v), want the newest reading", d, ok)
	}
	r.c.takeGameTime(id, 160*time.Second, trackT0.Add(60*time.Second), timeAsk{})
	if got := ticks(); got != 9600 {
		t.Errorf("game ticks %d a minute after the last write, want 9600", got)
	}
}

// SPEC 24.6, 7.13: every start, restart and stop ends in opRun.end, which
// counts it by result; a refused start is counted although the refusal
// came before any operation began.
func TestStartCountersByResult(t *testing.T) {
	r := newRig(t, rigOptions{})

	okID := r.newWorld("Counted start ok")
	startOK, restartOK, stopOK := opsOf(telemetry.OpStart, telemetry.ResultOK),
		opsOf(telemetry.OpRestart, telemetry.ResultOK), opsOf(telemetry.OpStop, telemetry.ResultOK)
	r.start(okID)
	if got := startsOf(okID, telemetry.ResultOK); got != 1 {
		t.Errorf("ok starts %v, want 1", got)
	}
	if err := r.c.Restart(context.Background(), okID, admin, StopOptions{}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := startsOf(okID, telemetry.ResultOK); got != 2 {
		t.Errorf("ok starts %v after a restart, want 2", got)
	}
	if err := r.c.Stop(context.Background(), okID, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := opsOf(telemetry.OpStart, telemetry.ResultOK) - startOK; d != 1 {
		t.Errorf("start ok operations rose by %v, want 1", d)
	}
	if d := opsOf(telemetry.OpRestart, telemetry.ResultOK) - restartOK; d != 1 {
		t.Errorf("restart ok operations rose by %v, want 1", d)
	}
	if d := opsOf(telemetry.OpStop, telemetry.ResultOK) - stopOK; d != 1 {
		t.Errorf("stop ok operations rose by %v, want 1", d)
	}

	refusedID := r.newWorld("Counted start refused")
	r.archiveInPlace(refusedID)
	refused := opsOf(telemetry.OpStart, telemetry.ResultRefused)
	if err := r.c.Start(context.Background(), refusedID, admin, StartOptions{}); !IsRefusal(err) {
		t.Fatalf("start = %v, want a refusal", err)
	}
	if got := startsOf(refusedID, telemetry.ResultRefused); got != 1 {
		t.Errorf("refused starts %v, want 1", got)
	}
	if d := opsOf(telemetry.OpStart, telemetry.ResultRefused) - refused; d != 1 {
		t.Errorf("start refused operations rose by %v, want 1", d)
	}

	failedID := r.newWorld("Counted start failed")
	if err := r.store.SetActiveWorld(context.Background(), failedID, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.game.SetImage(image21, false)
	failed := opsOf(telemetry.OpStart, telemetry.ResultFailed)
	if err := r.c.Start(context.Background(), failedID, admin, StartOptions{}); !errors.Is(err, ErrImageMissing) {
		t.Fatalf("start = %v, want ErrImageMissing", err)
	}
	r.game.SetImage(image21, true)
	if got := startsOf(failedID, telemetry.ResultFailed); got != 1 {
		t.Errorf("failed starts %v, want 1", got)
	}
	if d := opsOf(telemetry.OpStart, telemetry.ResultFailed) - failed; d != 1 {
		t.Errorf("start failed operations rose by %v, want 1", d)
	}
	for _, id := range []string{refusedID, failedID} {
		if got := startsOf(id, telemetry.ResultOK); got != 0 {
			t.Errorf("%s counted %v ok starts", id, got)
		}
	}
}

// SPEC 8.15: a reading at a finished save is always written into the
// players record and starts the minute again, so a stop's last save is
// never dropped for landing within a minute of the 20-second reading's
// write. The once-a-minute limit holds for those readings only.
func TestGameTimeAtASaveAlwaysWritten(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Readings at a save")
	r.putPlayersRecord(id, trackT0)
	ticks := func() int64 { return r.playersRecord(id).GameTicks }
	r.c.takeGameTime(id, 100*time.Second, trackT0, timeAsk{})
	r.c.takeGameTime(id, 110*time.Second, trackT0.Add(10*time.Second), timeAsk{atSave: true})
	if got := ticks(); got != 6600 {
		t.Fatalf("game ticks %d after a reading at a save 10 seconds after a write, want 6600", got)
	}
	r.c.takeGameTime(id, 160*time.Second, trackT0.Add(60*time.Second), timeAsk{})
	if got := ticks(); got != 6600 {
		t.Errorf("game ticks %d: a reading 50 seconds after the save's write was written", got)
	}
	r.c.takeGameTime(id, 170*time.Second, trackT0.Add(70*time.Second), timeAsk{})
	if got := ticks(); got != 10200 {
		t.Errorf("game ticks %d a minute after the save's write, want 10200", got)
	}
}

// SPEC 6.5, 8.15: a /time answer asked before a restore put the world's
// files back is not written over the players record the restore put back.
// One asked after it is.
func TestGameTimeAskedBeforeARestoreIsNotWritten(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Readings across a restore")
	r.putPlayersRecord(id, trackT0)
	ctx := context.Background()
	snap, err := r.c.Snapshot(ctx, id, admin, "before")
	if err != nil {
		t.Fatal(err)
	}
	for _, atSave := range []bool{false, true} {
		ask := r.c.askBegins(id)
		ask.atSave = atSave
		if _, err := r.c.Restore(ctx, id, admin, snap.Name, StopOptions{}); err != nil {
			t.Fatal(err)
		}
		r.c.takeGameTime(id, time.Hour, trackT0.Add(time.Minute), ask)
		if got := r.playersRecord(id).GameTicks; got != 0 {
			t.Errorf("game ticks %d (at a save %v): an answer asked before the restore was written over its record", got, atSave)
		}
	}
	r.c.takeGameTime(id, time.Hour, trackT0.Add(2*time.Minute), r.c.askBegins(id))
	if got := r.playersRecord(id).GameTicks; got != 3600*saveplayers.TicksPerSecond {
		t.Errorf("game ticks %d from an answer asked after the restore, want %d", got, 3600*saveplayers.TicksPerSecond)
	}
}

// SPEC 24.7: paused follows the auto_pause the run was started with, read
// as it was launched; a change to the settings file while it runs is the
// next run's.
func TestPausedUsesTheAutoPauseTheRunStartedWith(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Readings auto pause at launch")
	r.start(id) // a new world's settings have auto_pause on
	r.writeFile(id, path.Join(world.ConfigDir, world.ServerSettingsFile), []byte(`{"name": "x", "auto_pause": false}`))
	r.c.sampleGames()
	eventually(t, func() bool { return r.c.Status(id).TicksKnown }, "a reading of the game's ticks")
	if !r.c.Status(id).Paused {
		t.Error("not paused with nobody online: the reading used the settings changed after the launch")
	}
}

// SPEC 24.6, 7.13: every action in opNames that returns before its
// operation began is counted once as refused: a busy world, a world that
// is not the active one, a refusal before a restore or a rollback. One refused inside its operation is counted once by it.
func TestEarlyRefusalsCountedOnce(t *testing.T) {
	ctx := context.Background()
	// snap is a snapshot of the world, taken before set.
	type act func(r *rig, id, snap string) error
	start := func(r *rig, id, _ string) error { return r.c.Start(ctx, id, admin, StartOptions{}) }
	restart := func(r *rig, id, _ string) error {
		return r.c.Restart(ctx, id, admin, StopOptions{}, StartOptions{})
	}
	restore := func(r *rig, id, snap string) error {
		_, err := r.c.Restore(ctx, id, admin, snap, StopOptions{})
		return err
	}
	rollback := func(r *rig, id, _ string) error {
		_, err := r.c.Rollback(ctx, id, admin, StopOptions{})
		return err
	}
	update := func(r *rig, id, _ string) error {
		return r.c.Update(ctx, id, "2.0.99", admin, StopOptions{}, StartOptions{})
	}
	mods := func(r *rig, id, _ string) error { return r.c.ApplyMods(ctx, id, admin, ModOp{}, StopOptions{}) }
	stop := func(r *rig, id, _ string) error { return r.c.Stop(ctx, id, admin, StopOptions{}) }
	busy := func(r *rig, id string) func() {
		unlock, err := r.worlds.Lock(id)
		if err != nil {
			r.t.Fatal(err)
		}
		return unlock
	}
	newerWorld := func(r *rig, id string) func() {
		writeNewerMeta(r.t, filepath.Join(r.worldDir(id), world.MetaFile))
		return func() {}
	}
	cases := []struct {
		name   string
		op     telemetry.Op
		starts bool // counted in foreman_game_starts_total too
		set    func(r *rig, id string) func()
		act    act
	}{
		{"start busy", telemetry.OpStart, true, busy, start},
		{"restart busy", telemetry.OpRestart, true, busy, restart},
		{"restore busy", telemetry.OpRestore, false, busy, restore},
		{"rollback busy", telemetry.OpRollback, false, busy, rollback},
		{"update busy", telemetry.OpUpdate, false, busy, update},
		{"mod change busy", telemetry.OpMods, false, busy, mods},
		{"stop busy", telemetry.OpStop, false, busy, stop},
		{"switch busy", telemetry.OpSwitch, false, busy, func(r *rig, id, _ string) error {
			return r.c.Switch(ctx, id, r.newWorld("Switched to"), admin, StopOptions{}, StartOptions{}, false)
		}},
		{"restore of a newer world", telemetry.OpRestore, false, newerWorld, restore},
		{"rollback of a newer world", telemetry.OpRollback, false, newerWorld, rollback},
		{"restore of a newer snapshot", telemetry.OpRestore, false, func(*rig, string) func() { return func() {} },
			func(r *rig, id, snap string) error {
				writeNewerMeta(r.t, filepath.Join(r.worlds.Dirs().Snapshots, id, snap, world.MetaFile))
				return restore(r, id, snap)
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Counted " + tc.name)
			snap, err := r.worlds.TakeSnapshot(id, "kept", admin.Username)
			if err != nil {
				t.Fatal(err)
			}
			undo := tc.set(r, id)
			before := map[telemetry.Result]float64{}
			for _, res := range []telemetry.Result{telemetry.ResultOK, telemetry.ResultRefused, telemetry.ResultFailed} {
				before[res] = opsOf(tc.op, res)
			}
			if err := tc.act(r, id, snap.Name); err == nil {
				t.Fatal("the action ran, want it refused")
			}
			undo()
			for res, was := range before {
				want := 0.0
				if res == telemetry.ResultRefused {
					want = 1
				}
				if d := opsOf(tc.op, res) - was; d != want {
					t.Errorf("%s %s operations rose by %v, want %v", tc.op, res, d, want)
				}
				wantStarts := 0.0
				if tc.starts {
					wantStarts = want
				}
				if got := startsOf(id, res); got != wantStarts {
					t.Errorf("%s starts %v, want %v", res, got, wantStarts)
				}
			}
		})
	}

	// A restore that runs is counted by its operation alone.
	t.Run("restore that runs", func(t *testing.T) {
		r := newRig(t, rigOptions{})
		id := r.newWorld("Counted restore that runs")
		snap, err := r.worlds.TakeSnapshot(id, "kept", admin.Username)
		if err != nil {
			t.Fatal(err)
		}
		ok, refused := opsOf(telemetry.OpRestore, telemetry.ResultOK), opsOf(telemetry.OpRestore, telemetry.ResultRefused)
		if err := restore(r, id, snap.Name); err != nil {
			t.Fatal(err)
		}
		if d := opsOf(telemetry.OpRestore, telemetry.ResultOK) - ok; d != 1 {
			t.Errorf("restore ok operations rose by %v, want 1", d)
		}
		if d := opsOf(telemetry.OpRestore, telemetry.ResultRefused) - refused; d != 0 {
			t.Errorf("restore refused operations rose by %v, want 0", d)
		}
	})

	// Not the active world: Beta, beside the active Alpha.
	for name, a := range map[string]act{"start": start, "restart": restart} {
		t.Run(name+" not active", func(t *testing.T) {
			v := newInvRig(t, "Alpha", "Beta")
			b := v.ids[1]
			op := map[string]telemetry.Op{"start": telemetry.OpStart, "restart": telemetry.OpRestart}[name]
			// World ids come from names, so each rig's Beta shares a series.
			was, starts := opsOf(op, telemetry.ResultRefused), startsOf(b, telemetry.ResultRefused)
			if err := a(v.rig, b, ""); !errors.Is(err, ErrWorldNotActive) {
				t.Fatalf("%s = %v, want the not-active refusal", name, err)
			}
			if d := opsOf(op, telemetry.ResultRefused) - was; d != 1 {
				t.Errorf("%s refused operations rose by %v, want 1", op, d)
			}
			if d := startsOf(b, telemetry.ResultRefused) - starts; d != 1 {
				t.Errorf("refused starts rose by %v, want 1", d)
			}
		})
	}
}

// SPEC 24.6: a crash is counted by its reason, and one named out-of-memory
// is counted as an out-of-memory kill too.
func TestCrashCounters(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Counted crash")
	r.start(id)
	if err := r.game.Crash(ContainerName(id), 137, true); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"world": id, "reason": crashreasons.OutOfMemory}
	eventually(t, func() bool { return telemetry.Read(metricCrashes, labels) == 1 },
		"one out-of-memory crash counted, have %v", func() any { return telemetry.Read(metricCrashes, labels) })
	if got := telemetry.Read(metricOOMKills, map[string]string{"world": id}); got != 1 {
		t.Errorf("out-of-memory kills %v, want 1", got)
	}
	r.waitState(id, StateRunning) // Docker brought it back
	time.Sleep(100 * time.Millisecond)
	if got := telemetry.Read(metricCrashes, labels); got != 1 {
		t.Errorf("crashes %v after one crash, want 1", got)
	}
}

// SPEC 15.5, 15.3: each join and leave is logged at Info with the world and
// the player in fields, never in the message.
func TestJoinAndLeaveLogged(t *testing.T) {
	var logs lockedBuffer
	r := newRig(t, rigOptions{logs: &logs})
	id := r.newWorld("Logged players")
	r.start(id)
	if err := r.game.Join(ContainerName(id), "erin"); err != nil {
		t.Fatal(err)
	}
	if err := r.game.Leave(ContainerName(id), "erin"); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{`msg="player joined"`, `msg="player left"`} {
		eventually(t, func() bool { return strings.Contains(logs.String(), msg) }, "the line %s", msg)
		for _, line := range strings.Split(logs.String(), "\n") {
			if !strings.Contains(line, msg) {
				continue
			}
			if !strings.Contains(line, "level=INFO") || !strings.Contains(line, " world="+id) || !strings.Contains(line, " player=erin") {
				t.Errorf("log line %q, want Info with world and player fields", line)
			}
		}
	}
	if n := strings.Count(logs.String(), `msg="player joined"`); n != 1 {
		t.Errorf("%d join lines for one join", n)
	}
}

// SPEC 24.6: the time in the current state starts again when the state
// changes.
func TestStateSince(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("State since")
	stopped := r.waitState(id, StateStopped)
	if stopped.StateSince.IsZero() {
		t.Fatal("no time in state for a stopped game")
	}
	r.clock.Advance(time.Minute)
	if again := r.c.Status(id); !again.StateSince.Equal(stopped.StateSince) {
		t.Errorf("state since moved from %v to %v with no change", stopped.StateSince, again.StateSince)
	}
	r.start(id)
	running := r.c.Status(id)
	if !running.StateSince.After(stopped.StateSince) {
		t.Errorf("running since %v, not after stopped since %v", running.StateSince, stopped.StateSince)
	}
	if running.HaveUsage && running.CPUSeconds <= 0 {
		t.Errorf("CPU seconds %v with usage known", running.CPUSeconds)
	}
}

// SPEC 24.6, 7.13: a switch that returns before its operation began is
// counted once, with a duration of 0: refused when a check refused it (the
// same world, a countdown out of range, a busy world), failed for a fault
// (no switch service, an audit entry that could not be written). A switch
// that would start its new world counts that start too.
func TestSwitchEarlyExitsCounted(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		start  bool
		result telemetry.Result
		act    func(r *rig, a, b string) error
	}{
		{"no switch service", true, telemetry.ResultFailed, func(r *rig, a, b string) error {
			r.c.switches = nil
			return r.c.Switch(ctx, a, b, admin, StopOptions{}, StartOptions{}, true)
		}},
		{"same world", true, telemetry.ResultRefused, func(r *rig, a, _ string) error {
			return r.c.Switch(ctx, a, a, admin, StopOptions{}, StartOptions{}, true)
		}},
		{"bad countdown", true, telemetry.ResultRefused, func(r *rig, a, b string) error {
			return r.c.Switch(ctx, a, b, admin, StopOptions{Countdown: -1}, StartOptions{}, true)
		}},
		{"busy", true, telemetry.ResultRefused, func(r *rig, a, b string) error {
			unlock, err := r.worlds.Lock(a)
			if err != nil {
				r.t.Fatal(err)
			}
			defer unlock()
			return r.c.Switch(ctx, a, b, admin, StopOptions{}, StartOptions{}, true)
		}},
		{"busy new world", false, telemetry.ResultRefused, func(r *rig, a, b string) error {
			unlock, err := r.worlds.Lock(b)
			if err != nil {
				r.t.Fatal(err)
			}
			defer unlock()
			return r.c.Switch(ctx, a, b, admin, StopOptions{}, StartOptions{}, false)
		}},
		{"audit fails", false, telemetry.ResultFailed, func(r *rig, a, b string) error {
			r.waitState(a, StateStopped)
			r.audit.mu.Lock()
			r.audit.fail = true
			r.audit.mu.Unlock()
			return r.c.Switch(ctx, a, b, admin, StopOptions{}, StartOptions{}, false)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			a, b := r.twoWorlds()
			to := b
			if tc.name == "same world" {
				to = a
			}
			before := map[telemetry.Result]float64{}
			starts := map[telemetry.Result]float64{}
			for _, res := range []telemetry.Result{telemetry.ResultOK, telemetry.ResultRefused, telemetry.ResultFailed} {
				before[res], starts[res] = opsOf(telemetry.OpSwitch, res), startsOf(to, res)
			}
			if err := tc.act(r, a, b); err == nil {
				t.Fatal("the switch ran, want it ended before it began")
			}
			for _, res := range []telemetry.Result{telemetry.ResultOK, telemetry.ResultRefused, telemetry.ResultFailed} {
				want := 0.0
				if res == tc.result {
					want = 1
				}
				if d := opsOf(telemetry.OpSwitch, res) - before[res]; d != want {
					t.Errorf("switch %s operations rose by %v, want %v", res, d, want)
				}
				wantStarts := 0.0
				if tc.start {
					wantStarts = want
				}
				if d := startsOf(to, res) - starts[res]; d != wantStarts {
					t.Errorf("%s starts of the new world rose by %v, want %v", res, d, wantStarts)
				}
			}
		})
	}
}
