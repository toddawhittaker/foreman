package game

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/rcon"
	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// sampleEvery is how often the monitor reads a game that is in game: its
// play time and who is online (SPEC 24.7).
const sampleEvery = 20 * time.Second

// runKey names one run of the game: a container, and the start time Docker
// gave the run. A restart of the same container is a new run.
type runKey struct {
	container string
	started   time.Time
}

// sample is one reading of a running game: its /time reply, read at at,
// and its /players online reply. Either may have failed.
type sample struct {
	at        time.Time
	played    time.Duration
	timeErr   error
	online    []string
	onlineErr error
}

// readings is what the monitor's samples say of a run of the game, kept in
// memory so a page or a scrape never asks the game itself (SPEC 24.3,
// 24.7). The zero value knows nothing.
type readings struct {
	run       runKey
	autoPause bool // the run's server settings had auto_pause on

	ticks      int64
	ticksKnown bool
	ups        float64
	upsKnown   bool
	online     []string
	paused     bool

	// base is the good reading UPS is measured from; baseAt is zero when
	// there is none.
	baseTicks int64
	baseAt    time.Time
}

// take folds in one sample of run. A sample of another run starts afresh,
// so a start, switch, restart or re-attach gives no UPS until two good
// readings of the new run follow. So does a failed reading, and one taken
// while paused, when the game does not tick (SPEC 24.7).
func (r *readings) take(run runKey, autoPause bool, s sample) {
	if r.run != run {
		*r = readings{run: run, autoPause: autoPause}
	}
	if s.timeErr == nil {
		r.ticks, r.ticksKnown = ticksOf(s.played), true
	}
	if s.onlineErr == nil {
		r.online = slices.Clone(s.online)
		r.paused = r.autoPause && len(s.online) == 0
	} else {
		// Who is online is not known, so neither is a pause: paused is
		// only what Foreman knows (SPEC 24.6). The last ticks stay.
		r.online, r.paused = nil, false
	}
	r.ups, r.upsKnown = 0, false
	if s.timeErr != nil || s.onlineErr != nil || r.paused {
		r.baseAt = time.Time{}
		return
	}
	if !r.baseAt.IsZero() && s.at.After(r.baseAt) && r.ticks >= r.baseTicks {
		r.ups = float64(r.ticks-r.baseTicks) / s.at.Sub(r.baseAt).Seconds()
		r.upsKnown = true
	}
	r.baseTicks, r.baseAt = r.ticks, s.at
}

// ticksOf is a /time reading in ticks: whole seconds times 60 (SPEC 24.7).
func ticksOf(played time.Duration) int64 {
	return int64(played/time.Second) * saveplayers.TicksPerSecond
}

// autoPauseOf reads auto_pause from the world's server settings; a file or
// key that cannot be read is the game's own default.
func (c *Controller) autoPauseOf(id string) bool {
	on := gamesettings.GameDefaultFlag("auto_pause")
	conf, err := c.worlds.ReadConfig(id, world.ServerSettingsFile)
	if err != nil {
		return on
	}
	var s struct {
		AutoPause *bool `json:"auto_pause"`
	}
	if json.Unmarshal(conf.Data, &s) != nil || s.AutoPause == nil {
		return on
	}
	return *s.AutoPause
}

// sampleGames starts a reading of each world whose game is in game and
// was last read sampleEvery ago (SPEC 24.7). A world an operation owns is
// left alone, as the monitor leaves it.
func (c *Controller) sampleGames() {
	for _, w := range c.allRuns() {
		w.mu.Lock()
		run := runKey{container: w.containerID, started: w.startedAt}
		known := w.readings.run == run
		// A new run is read at once, so its first UPS is not held back.
		due := w.containerID != "" && w.dockerStatus == docker.StatusRunning && w.run.inGame && w.rc != nil &&
			w.opDone == nil && !w.stopping && !w.sampling && (!known || c.now().Sub(w.sampledAt) >= sampleEvery)
		autoPause, pauseKnown := w.autoPause, w.autoPauseKnown
		if known {
			autoPause, pauseKnown = w.readings.autoPause, true
		}
		if due {
			rc := w.rc
			if c.spawn(func() { c.sampleGame(w, run, pauseKnown, autoPause, rc) }) {
				w.sampling, w.sampledAt = true, c.now()
			}
		}
		w.mu.Unlock()
	}
}

// sampleGame reads a run of the game with plain /time and /players online,
// never Lua, so achievements stay on (SPEC 8.15, 24.7), and keeps the
// answers. pauseKnown says the run's auto_pause is known already, as it is
// for a run Foreman launched; a run taken on after a restart reads it from
// the settings file. The play time goes on to the players record
// (takeGameTime).
func (c *Controller) sampleGame(w *worldRun, run runKey, pauseKnown, autoPause bool, rc *rcon.Client) {
	if !pauseKnown {
		autoPause = c.autoPauseOf(w.id)
	}
	ask := c.askBegins(w.id)
	var s sample
	var reply string
	reply, s.timeErr = c.execReply(c.ctx, rc, "/time")
	s.at = c.now()
	if s.timeErr == nil {
		s.played, s.timeErr = ParseTimeReply(reply)
	}
	s.online, s.onlineErr = c.online(c.ctx, rc)
	w.mu.Lock()
	w.sampling = false
	current := w.containerID == run.container && w.startedAt.Equal(run.started) && w.run.inGame
	if current {
		// The game reports the names, and one may hold a world secret:
		// the readings feed the scrape and the pages, so such a name is
		// hidden whole, one entry per player still (SPEC 14.8, 24.9).
		for i, name := range s.online {
			s.online[i] = SafePlayerName(name, w.secrets...)
		}
		w.readings.take(run, autoPause, s)
	}
	w.mu.Unlock()
	if s.timeErr != nil || s.onlineErr != nil {
		c.log.Debug("cannot read the game's play time or players", "world", w.id,
			"error", errors.Join(s.timeErr, s.onlineErr))
	}
	if current && s.timeErr == nil {
		c.takeGameTime(w.id, s.played, s.at, ask)
	}
}
