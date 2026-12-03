package game

import (
	"errors"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
)

var readT0 = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// run1 and run2 are two runs of one container: a restart gives a new start
// time.
var (
	run1 = runKey{container: "c1", started: readT0.Add(-time.Hour)}
	run2 = runKey{container: "c1", started: readT0.Add(-time.Minute)}
)

// good is a reading of a game at played seconds of play with names online.
func good(at time.Time, played int, names ...string) sample {
	return sample{at: at, played: time.Duration(played) * time.Second, online: names}
}

// SPEC 24.7: two good readings 20 seconds apart, 1200 ticks apart, are 60
// UPS. Ticks are the /time seconds times 60.
func TestUPSFromTwoReadings(t *testing.T) {
	var r readings
	r.take(run1, false, good(readT0, 100, "ann"))
	if !r.ticksKnown || r.ticks != 6000 {
		t.Errorf("ticks %d (known %v), want 6000", r.ticks, r.ticksKnown)
	}
	if r.upsKnown {
		t.Errorf("UPS %v known after one reading", r.ups)
	}
	r.take(run1, false, good(readT0.Add(20*time.Second), 120, "ann"))
	if !r.upsKnown || r.ups != 60 {
		t.Errorf("UPS %v (known %v), want 60", r.ups, r.upsKnown)
	}
	// A slow game: 15 seconds of game time in 20 seconds of wall time.
	r.take(run1, false, good(readT0.Add(40*time.Second), 135, "ann"))
	if !r.upsKnown || r.ups != 45 {
		t.Errorf("UPS %v (known %v), want 45", r.ups, r.upsKnown)
	}
}

// SPEC 24.7: a new run (a start, switch, restart or re-attach) gives no UPS
// until two good readings of it follow.
func TestUPSResetsWithANewRun(t *testing.T) {
	var r readings
	r.take(run1, false, good(readT0, 100, "ann"))
	r.take(run1, false, good(readT0.Add(20*time.Second), 120, "ann"))
	if !r.upsKnown {
		t.Fatal("setup: no UPS from two readings")
	}
	// The new run's game went back to a save: its ticks are lower.
	r.take(run2, false, good(readT0.Add(40*time.Second), 50, "ann"))
	if r.upsKnown {
		t.Errorf("UPS %v known after the first reading of a new run", r.ups)
	}
	if r.ticks != 3000 {
		t.Errorf("ticks %d, want the new run's 3000", r.ticks)
	}
	r.take(run2, false, good(readT0.Add(60*time.Second), 70, "ann"))
	if !r.upsKnown || r.ups != 60 {
		t.Errorf("UPS %v (known %v), want 60 from the new run's two readings", r.ups, r.upsKnown)
	}
}

// SPEC 24.7: a failed reading gives no UPS until two good readings follow.
func TestUPSResetsAfterAFailedReading(t *testing.T) {
	for name, bad := range map[string]sample{
		"time":    {at: readT0.Add(40 * time.Second), timeErr: errors.New("no answer")},
		"players": {at: readT0.Add(40 * time.Second), played: 140 * time.Second, onlineErr: errors.New("no answer")},
	} {
		t.Run(name, func(t *testing.T) {
			var r readings
			r.take(run1, false, good(readT0, 100, "ann"))
			r.take(run1, false, good(readT0.Add(20*time.Second), 120, "ann"))
			r.take(run1, false, bad)
			if r.upsKnown {
				t.Errorf("UPS %v known after a failed reading", r.ups)
			}
			r.take(run1, false, good(readT0.Add(60*time.Second), 160, "ann"))
			if r.upsKnown {
				t.Errorf("UPS %v known after one good reading since the failure", r.ups)
			}
			r.take(run1, false, good(readT0.Add(80*time.Second), 180, "ann"))
			if !r.upsKnown || r.ups != 60 {
				t.Errorf("UPS %v (known %v), want 60", r.ups, r.upsKnown)
			}
		})
	}
}

// SPEC 24.7: paused is a run started with auto_pause on and nobody online.
// UPS is then absent, not 0, and comes back only after two good readings
// with players on.
func TestPausedRule(t *testing.T) {
	cases := []struct {
		name      string
		autoPause bool
		online    []string
		paused    bool
	}{
		{"auto pause, nobody on", true, nil, true},
		{"auto pause, a player on", true, []string{"ann"}, false},
		{"no auto pause, nobody on", false, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r readings
			r.take(run1, tc.autoPause, good(readT0, 100, tc.online...))
			r.take(run1, tc.autoPause, good(readT0.Add(20*time.Second), 120, tc.online...))
			if r.paused != tc.paused {
				t.Errorf("paused %v, want %v", r.paused, tc.paused)
			}
			if r.upsKnown == tc.paused {
				t.Errorf("UPS known %v while paused %v", r.upsKnown, tc.paused)
			}
		})
	}

	// Unpaused by a join: the reading taken while paused is no base.
	var r readings
	r.take(run1, true, good(readT0, 100))
	r.take(run1, true, good(readT0.Add(20*time.Second), 100))
	r.take(run1, true, good(readT0.Add(40*time.Second), 110, "ann"))
	if r.paused || r.upsKnown {
		t.Errorf("paused %v, UPS %v known %v after the first reading with a player on", r.paused, r.ups, r.upsKnown)
	}
	r.take(run1, true, good(readT0.Add(60*time.Second), 130, "ann"))
	if !r.upsKnown || r.ups != 60 {
		t.Errorf("UPS %v (known %v), want 60", r.ups, r.upsKnown)
	}
}

// SPEC 24.7: the run's own /time reading never goes back; a reading that
// does is no UPS, never a negative one.
func TestUPSNeverNegative(t *testing.T) {
	var r readings
	r.take(run1, false, good(readT0, 100, "ann"))
	r.take(run1, false, good(readT0.Add(20*time.Second), 90, "ann"))
	if r.upsKnown {
		t.Errorf("UPS %v from ticks that went back", r.ups)
	}
}

// SPEC 7.2, 24.6: Docker's CPU total, in nanoseconds, is the game's CPU
// seconds.
func TestUsageCPUSeconds(t *testing.T) {
	u := usageFrom(docker.Stats{CPUTotal: 3_500_000_000})
	if u.cpuSeconds != 3.5 {
		t.Errorf("CPU seconds %v, want 3.5", u.cpuSeconds)
	}
}

// SPEC 24.6, 24.7: a /players online that fails leaves who is online
// unknown, so paused, which is 1 only while Foreman knows the game is
// paused, reads 0. The last good ticks are kept.
func TestFailedPlayersReadingForgetsOnlineAndPaused(t *testing.T) {
	failed := sample{at: readT0.Add(20 * time.Second), played: 120 * time.Second, onlineErr: errors.New("no answer")}

	var r readings
	r.take(run1, true, good(readT0, 100))
	if !r.paused {
		t.Fatal("setup: not paused with auto_pause on and nobody online")
	}
	r.take(run1, true, failed)
	if r.paused {
		t.Error("paused after a failed /players online")
	}
	if r.online != nil {
		t.Errorf("online %v after a failed /players online, want unknown", r.online)
	}
	if !r.ticksKnown || r.ticks != 7200 {
		t.Errorf("ticks %d (known %v), want 7200 from the good /time", r.ticks, r.ticksKnown)
	}

	r = readings{}
	r.take(run1, false, good(readT0, 100, "ann"))
	r.take(run1, false, failed)
	if r.online != nil {
		t.Errorf("online %v after a failed /players online, want unknown", r.online)
	}
}
