//go:build game

package game

// Decision 2026-11-29, on the real game: a record that Foreman's own restart
// marked inexact follows the save the game rewrites at a restart, keeping
// its play time and players and staying inexact; a start with a record
// made for another save reads the save before the game's container starts;
// and a restart with an exact record moves it and reads nothing.
// The game runs in a sidecar's network that publishes no port. Run by `make
// test-game`, never by `make verify`.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/saveplayers"
)

func TestRealGameInexactRecordFollowsRestart(t *testing.T) {
	forEachSidecarTag(t, func(t *testing.T, e *gameEnv, tag, fixture, version string) {
		if tag != "2.1" {
			t.Skip("the check is planned on 2.1.24")
		}
		ctx := context.Background()
		l := newSidecarLab(t, e, tag, version)
		l.startSidecar(t, false)
		c, stopC := l.controller(t)
		id := e.newWorld(t, tag, version, "ifr", fixture, map[string]time.Duration{"main.zip": time.Hour})
		e.aSaveWithTicks(t, c, id)
		waitFor(t, 4*time.Minute, "the read of the save", func() bool {
			v, err := c.SavePlayers(ctx, id)
			if err != nil {
				t.Fatalf("SavePlayers: %v", err)
			}
			return v.State != SavePlayersReading
		})
		ticks := rptCheck(t, e, c, id, "after the read", 1)

		if err := c.Start(ctx, id, admin, StartOptions{}); err != nil {
			t.Fatalf("start: %v\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
		}
		time.Sleep(5 * time.Second)

		// Foreman restarts while the game runs: the new Controller takes the
		// game on and marks the record inexact. It reads nothing by itself,
		// so only tracking can move the record.
		stopC()
		c2, _ := l.controller(t)
		c2.seeds.noAuto = true
		waitFor(t, time.Minute, "the re-attach to mark the record inexact", func() bool {
			return ifrRecord(t, e, id).Inexact
		})
		before := ifrRecord(t, e, id)
		waitState(t, c2, id, StateRunning, time.Minute)
		time.Sleep(5 * time.Second)

		if err := c2.Restart(ctx, id, admin, StopOptions{Countdown: time.Second}, StartOptions{}); err != nil {
			t.Fatalf("restart: %v\nlog:\n%s", err, strings.Join(logLines(c2, id), "\n"))
		}
		waitState(t, c2, id, StateRunning, time.Minute)
		after := ifrRecord(t, e, id)
		target, ok, err := e.worlds.LoadTarget(id)
		if err != nil || !ok {
			t.Fatalf("no save to load (%v)", err)
		}
		if !sameSave(after.Basis, target) {
			t.Fatalf("after the restart the record is for %+v, the world loads %s (%d bytes, %s)\nlog:\n%s",
				after.Basis, target.Name, target.Size, target.ModTime, strings.Join(logLines(c2, id), "\n"))
		}
		if after.Basis.Same(before.Basis) {
			t.Errorf("the restart wrote no new save: the record is still for %+v", before.Basis)
		}
		if !after.Inexact {
			t.Error("the record lost its inexact mark without a read")
		}
		if after.GameTicks < ticks {
			t.Errorf("play time %d ticks after the restart, below %d before", after.GameTicks, ticks)
		}
		if !slices.Equal(ifrNames(after), ifrNames(before)) {
			t.Errorf("players %v after the restart, want %v", ifrNames(after), ifrNames(before))
		}
		t.Logf("FOLLOWED %s -> %s, %d ticks", before.Basis.Save, after.Basis.Save, after.GameTicks)

		// A start with a record made for another save reads first, while no
		// game runs, and the game starts after the read is kept.
		if err := c2.Stop(ctx, id, admin, StopOptions{Countdown: time.Second}); err != nil {
			t.Fatalf("stop: %v", err)
		}
		waitState(t, c2, id, StateStopped, time.Minute)
		stale := ifrRecord(t, e, id)
		stale.Basis.Size++
		raw, err := stale.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := e.worlds.WritePlayersRecord(id, raw); err != nil {
			t.Fatal(err)
		}
		c2.seeds.noAuto = false
		began := time.Now()
		if err := c2.Start(ctx, id, admin, StartOptions{}); err != nil {
			t.Fatalf("start with a stale record: %v\nlog:\n%s", err, strings.Join(logLines(c2, id), "\n"))
		}
		read := ifrRecord(t, e, id)
		st := c2.Status(id)
		target, _, _ = e.worlds.LoadTarget(id)
		if !sameSave(read.Basis, target) || read.Inexact || read.Seed.Result != saveplayers.ResultOK || read.Seed.At.Before(began) {
			t.Fatalf("after the start the record is %+v, want a fresh good read of %s", read, target.Name)
		}
		if st.StartedAt.IsZero() || !read.Seed.At.Before(st.StartedAt) {
			t.Errorf("the read was kept at %s, the game's container started at %s: want the read first", read.Seed.At, st.StartedAt)
		}
		if read.GameTicks < after.GameTicks {
			t.Errorf("the read gives %d ticks, below the %d tracked", read.GameTicks, after.GameTicks)
		}
		t.Logf("READ FIRST at %s, container started %s, %d ticks", read.Seed.At, st.StartedAt, read.GameTicks)

		// An exact record for the save that loads, and a restart with reads
		// by themselves on: the stop's last save moves the record before the
		// start looks, so the start reads nothing (SPEC 8.14).
		waitState(t, c2, id, StateRunning, time.Minute)
		time.Sleep(5 * time.Second)
		if err := c2.Restart(ctx, id, admin, StopOptions{Countdown: time.Second}, StartOptions{}); err != nil {
			t.Fatalf("restart with an exact record: %v\nlog:\n%s", err, strings.Join(logLines(c2, id), "\n"))
		}
		waitState(t, c2, id, StateRunning, time.Minute)
		kept := ifrRecord(t, e, id)
		target, _, _ = e.worlds.LoadTarget(id)
		if !kept.Seed.At.Equal(read.Seed.At) {
			t.Errorf("the restart read the save again at %s (last read %s): the exact record was due", kept.Seed.At, read.Seed.At)
		}
		if !sameSave(kept.Basis, target) || kept.Basis.Same(read.Basis) || kept.Inexact {
			t.Errorf("after the restart the record is for %+v (inexact %v), was %+v; the world loads %s (%d bytes, %s): want it moved, exact",
				kept.Basis, kept.Inexact, read.Basis, target.Name, target.Size, target.ModTime)
		}
		t.Logf("EXACT FOLLOWED %s -> %s, no read", read.Basis.Modified, kept.Basis.Modified)
		if err := c2.Stop(ctx, id, admin, StopOptions{Countdown: time.Second}); err != nil {
			t.Fatalf("last stop: %v", err)
		}
		waitState(t, c2, id, StateStopped, time.Minute)
	})
}

func ifrRecord(t *testing.T, e *gameEnv, id string) saveplayers.Record {
	t.Helper()
	raw, err := e.worlds.ReadPlayersRecord(id)
	if err != nil {
		t.Fatalf("no players record: %v", err)
	}
	rec, err := saveplayers.Parse(raw, time.Now())
	if err != nil {
		t.Fatalf("players record: %v", err)
	}
	return rec
}

func ifrNames(r saveplayers.Record) []string {
	var out []string
	for _, p := range r.Players {
		out = append(out, p.Name)
	}
	return out
}
