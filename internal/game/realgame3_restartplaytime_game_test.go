//go:build game

package game

// The players record follows the save the real game rewrites as it quits
// (SPEC 8.14, 8.15): after a restart through the Controller, as the Server
// page's Restart does, and after a stop then a start, the record still
// matches the save the world loads, so its play time is kept rather than
// read again or lost. The game runs in a sidecar's network that publishes
// no port, so the test needs none of the host's ports. Run by `make
// test-game`, never by `make verify`.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/saveplayers"
)

func TestRealGameRestartKeepsPlayTime(t *testing.T) {
	forEachSidecarTag(t, func(t *testing.T, e *gameEnv, tag, fixture, version string) {
		if tag != "2.1" {
			t.Skip("the check is planned on 2.1.24")
		}
		ctx := context.Background()
		l := newSidecarLab(t, e, tag, version)
		l.startSidecar(t, false)
		c, _ := l.controller(t)
		id := e.newWorld(t, tag, version, "rpt", fixture, map[string]time.Duration{"main.zip": time.Hour})
		e.aSaveWithTicks(t, c, id)

		// The first record comes from a read of the played save.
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
		ticks = rptCheck(t, e, c, id, "after the start", ticks)

		if err := c.Restart(ctx, id, admin, StopOptions{Countdown: time.Second}, StartOptions{}); err != nil {
			t.Fatalf("restart: %v\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
		}
		waitState(t, c, id, StateRunning, time.Minute)
		ticks = rptCheck(t, e, c, id, "after the restart", ticks)
		time.Sleep(5 * time.Second)

		if err := c.Stop(ctx, id, admin, StopOptions{Countdown: time.Second}); err != nil {
			t.Fatalf("stop: %v", err)
		}
		waitState(t, c, id, StateStopped, time.Minute)
		ticks = rptCheck(t, e, c, id, "after the stop", ticks)

		if err := c.Start(ctx, id, admin, StartOptions{}); err != nil {
			t.Fatalf("start again: %v\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
		}
		ticks = rptCheck(t, e, c, id, "after the second start", ticks)
		if err := c.Stop(ctx, id, admin, StopOptions{Countdown: time.Second}); err != nil {
			t.Fatalf("last stop: %v", err)
		}
		waitState(t, c, id, StateStopped, time.Minute)
		rptCheck(t, e, c, id, "after the last stop", ticks)
	})
}

// rptCheck fails unless the world's players record matches the save the
// world loads now, exactly, with a play time of at least least ticks. A
// stopped world's Server page must show that play time without reading the
// save again. It returns the record's ticks.
func rptCheck(t *testing.T, e *gameEnv, c *Controller, id, when string, least int64) int64 {
	t.Helper()
	// The record on disk first: a view of a stopped world that does not
	// match would start a read that rewrites it.
	raw, err := e.worlds.ReadPlayersRecord(id)
	if err != nil {
		t.Fatalf("%s: no players record: %v", when, err)
	}
	rec, err := saveplayers.Parse(raw, time.Now())
	if err != nil {
		t.Fatalf("%s: players record: %v", when, err)
	}
	target, ok, err := e.worlds.LoadTarget(id)
	if err != nil || !ok {
		t.Fatalf("%s: no save to load (%v)", when, err)
	}
	if !sameSave(rec.Basis, target) {
		t.Fatalf("%s: the record is for %s (%d bytes, %s), the world loads %s (%d bytes, %s)\nlog:\n%s", when,
			rec.Basis.Save, rec.Basis.Size, rec.Basis.Modified, target.Name, target.Size, target.ModTime,
			strings.Join(logLines(c, id), "\n"))
	}
	if rec.Inexact {
		t.Errorf("%s: the record is marked inexact", when)
	}
	if rec.GameTicks < least || rec.GameTicks <= 0 {
		t.Errorf("%s: the record has %d ticks of play time, want at least %d and above 0", when, rec.GameTicks, least)
	}
	v, err := c.SavePlayers(context.Background(), id)
	if err != nil {
		t.Fatalf("%s: SavePlayers: %v", when, err)
	}
	if v.State != SavePlayersReady {
		t.Errorf("%s: the Server page's players state is %q, want %q", when, v.State, SavePlayersReady)
	}
	if c.Status(id).State == StateStopped && (!v.GameTimeKnown || v.GameTime <= 0) {
		t.Errorf("%s: the Server page shows play time %s (known %v), want above 0", when, v.GameTime, v.GameTimeKnown)
	}
	t.Logf("PLAYTIME %s: record %d ticks (%s), page %s (known %v), save %s", when, rec.GameTicks,
		time.Duration(rec.GameTicks)*time.Second/saveplayers.TicksPerSecond, v.GameTime, v.GameTimeKnown, target.Name)
	return rec.GameTicks
}
