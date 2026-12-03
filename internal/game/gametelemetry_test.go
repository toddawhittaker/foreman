package game

import (
	"context"
	"errors"
	"path"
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
	r.c.takeGameTime(id, 100*time.Second, trackT0, time.Time{})
	if got := ticks(); got != 6000 {
		t.Fatalf("game ticks %d after the first reading, want 6000", got)
	}
	r.c.takeGameTime(id, 120*time.Second, trackT0.Add(20*time.Second), time.Time{})
	r.c.takeGameTime(id, 140*time.Second, trackT0.Add(40*time.Second), time.Time{})
	if got := ticks(); got != 6000 {
		t.Errorf("game ticks %d: the record was written again within a minute", got)
	}
	// The reading is still kept for pages.
	if d, _, ok := r.c.liveGameTime(id); !ok || d != 140*time.Second {
		t.Errorf("live game time %v (%v), want the newest reading", d, ok)
	}
	r.c.takeGameTime(id, 160*time.Second, trackT0.Add(60*time.Second), time.Time{})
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
