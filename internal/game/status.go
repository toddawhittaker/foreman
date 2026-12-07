package game

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
)

// Status is everything the server page shows about a world's game
// (SPEC 7.1, 7.2, 8.7).
type Status struct {
	World string
	State State
	// Reason says why the state is Unknown; Unknown holds its facts, so a
	// page can word it (SPEC 22.3).
	Reason  string
	Unknown UnknownReason
	// CrashReason is the game's own reason for a crash, from its log, while
	// crashed or crash-looping; "" when the log names none (SPEC 8.7). It
	// is masked like every line a page shows, and is a sentence's end:
	// ": 2 mods were made for..." or ". Factorio said: ...".
	CrashReason string
	// Crash is what CrashReason is made from.
	Crash     LoadReason
	LastCrash time.Time
	// StartedAt is when the current run began; zero when not running.
	StartedAt   time.Time
	Uptime      time.Duration
	GameVersion string
	Image       string
	// Save is the save the current run loaded, from its log.
	Save string
	// StateSince is when the game moved to State, as this Foreman saw it:
	// the first look after Foreman started for the state it found then.
	StateSince time.Time
	// The monitor's last reading of the run over RCON (SPEC 24.7), only
	// while the state is running. Ticks is the game's time in ticks, valid
	// when TicksKnown. UPS is valid when UPSKnown: never while paused, and
	// not until two good readings of the same run. Paused is the run having
	// started with auto_pause on and nobody online. Online is who the last
	// reading saw online, in the game's order; nil when unknown; empty when
	// nobody is online.
	Ticks      int64
	TicksKnown bool
	UPS        float64
	UPSKnown   bool
	Paused     bool
	Online     []string
	HaveUsage  bool
	CPUPercent float64
	// CPUSeconds is the CPU time the current container has used, which
	// starts again with each new container; valid with HaveUsage.
	CPUSeconds  float64
	MemoryBytes uint64
	// MemoryLimit is the most memory the container may use, as Docker
	// reports it (the host's memory when no limit is set); 0 when unknown.
	MemoryLimit uint64
	// Operation is the operation running now, or the last one.
	Operation *Operation
	// Download is the image download running now, or the last one.
	Download *Operation
	// Notice reports an unfinished switch found at startup, on the world
	// that is active after it (SPEC 7.10); nil when there is none.
	Notice *SwitchNotice
	// LowDisk is set while the game runs with less than LowDiskBelow free
	// where worlds are kept, until it rises above LowDiskClear; FreeBytes
	// is the free space then (SPEC 8.13).
	LowDisk   bool
	FreeBytes uint64
	// LANUnpublished is the VPN sidecar's name while the game runs in its
	// network and the sidecar published no host port for UDP 34197 when the
	// game started or was taken on; "" otherwise. LAN players then cannot
	// join, but VPN players can, so it is a warning and never refuses a
	// start (SPEC 4.13).
	LANUnpublished string
}

// View is what a page shows when it opens: the status and the log so far.
type View struct {
	Status Status
	Lines  []string
}

// Status returns the world's status as last seen. It makes no Docker call.
func (c *Controller) Status(id string) Status {
	w := c.world(id)
	w.mu.Lock()
	defer w.mu.Unlock()
	return c.statusLocked(w)
}

// Watch returns the world's status and log so far, and a channel of the
// changes after them. The two are taken together, so a page sees every
// line once, with no gap. Call the function to stop watching; the channel
// is also closed when the page falls too far behind.
func (c *Controller) Watch(id string) (View, <-chan Update, func()) {
	w := c.world(id)
	w.mu.Lock()
	defer w.mu.Unlock()
	v := View{Status: c.statusLocked(w), Lines: w.logs.Lines()}
	ch, stop := w.hub.Subscribe()
	return v, ch, stop
}

// Lines returns the world's log so far, for a page that does not follow
// it live.
func (c *Controller) Lines(id string) []string {
	return c.world(id).logs.Lines()
}

// statusLocked builds the status. w.mu is held.
func (c *Controller) statusLocked(w *worldRun) Status {
	st := Status{
		World: w.id, LastCrash: w.lastCrash, Operation: w.op.clone(), Download: w.download.clone(),
	}
	// The run's facts outlive it, so they are shown only while a game is
	// live: a world updated or restored while stopped is not the old run
	// (SPEC 7.2). They describe the container that ran it, so a container
	// up that could not be taken on does not show them.
	if w.containerID != "" && gameLive(w.dockerStatus) {
		st.GameVersion, st.Image, st.Save = w.gameVersion, w.image, w.run.save
	}
	if w.notice != nil {
		n := *w.notice
		st.Notice = &n
	}
	st.State, st.Unknown = c.shownStateLocked(w)
	st.StateSince = c.noteStateLocked(w, st.State)
	st.Reason = st.Unknown.Text()
	if st.State == StateRunning || st.State == StateStarting || st.State == StateStopping || st.State == StateCrashed {
		if w.dockerStatus == docker.StatusRunning && !w.startedAt.IsZero() {
			st.StartedAt = w.startedAt
			st.Uptime = max(c.now().Sub(w.startedAt), 0)
		}
	}
	if w.dockerStatus == docker.StatusRunning && w.usage.ok {
		st.HaveUsage, st.CPUPercent, st.MemoryBytes, st.MemoryLimit = true, w.usage.cpu, w.usage.memory, w.usage.limit
		st.CPUSeconds = w.usage.cpuSeconds
	}
	if r := w.readings; st.State == StateRunning && r.run == (runKey{container: w.containerID, started: w.startedAt}) {
		st.Ticks, st.TicksKnown = r.ticks, r.ticksKnown
		st.UPS, st.UPSKnown = r.ups, r.upsKnown
		st.Paused, st.Online = r.paused, slices.Clone(r.online)
	}
	if w.dockerStatus == docker.StatusRunning {
		st.LowDisk, st.FreeBytes = c.diskLow()
		st.LANUnpublished = w.lanUnpublished
	}
	if st.State == StateCrashed || st.State == StateCrashLooping {
		st.Crash, _ = c.crashLocked(w)
		st.CrashReason = strings.TrimSuffix(st.Crash.text(), ".")
	}
	return st
}

// shownStateLocked is the state a page shows. w.mu is held.
func (c *Controller) shownStateLocked(w *worldRun) (State, UnknownReason) {
	st, why := c.stateLocked(w)
	if st == StateCrashLooping && containerUp(w.dockerStatus) {
		// The crash-loop stop has not held yet, or Docker refused it, so
		// Docker may run the game again at any moment: until the stop holds
		// it shows as crashed, a game that may be up (SPEC 6.5, 7.7, 8.9).
		// Its events still name the crash loop from the look that found it.
		st = StateCrashed
	}
	return st, why
}

// noteStateLocked records when the shown state became st and returns that
// time (SPEC 24.6). w.mu is held.
func (c *Controller) noteStateLocked(w *worldRun, st State) time.Time {
	if w.shownState != st {
		w.shownState, w.stateSince = st, c.now()
	}
	return w.stateSince
}

// stateLocked decides the state from what Docker and the log said
// (SPEC 7.1, 8.7, 8.9). The exit code is never used: 1.1 exits 0
// after a failed load. w.mu is held.
func (c *Controller) stateLocked(w *worldRun) (State, UnknownReason) {
	if w.opDone != nil && w.opState != "" {
		return w.opState, UnknownReason{}
	}
	return c.gameStateLocked(w, w.opDone == nil)
}

// gameStateLocked is the state of the game itself, whatever an operation
// shows. Docker faults make it Unknown only when askDocker is set. w.mu
// is held.
func (c *Controller) gameStateLocked(w *worldRun, askDocker bool) (State, UnknownReason) {
	listed, dockerErr := c.dockerState()
	if askDocker {
		if dockerErr != nil {
			return StateUnknown, dockerFault(UnknownDocker, dockerErr)
		}
		if w.inspectErr != nil {
			return StateUnknown, dockerFault(UnknownInspect, w.inspectErr)
		}
		if w.attachErr != nil && w.containerID == "" {
			r := UnknownReason{Kind: UnknownPassword, text: "Foreman " + w.attachErr.Error()}
			if inner := errors.Unwrap(w.attachErr); inner != nil {
				r.Detail = inner.Error()
			}
			return StateUnknown, r
		}
		if !listed && w.containerID == "" {
			return StateUnknown, UnknownReason{Kind: UnknownAsking}
		}
	}
	if w.crashLoop {
		return StateCrashLooping, UnknownReason{}
	}
	switch w.dockerStatus {
	case "":
		return StateStopped, UnknownReason{}
	case docker.StatusRunning:
		switch {
		case w.stopping:
			return StateStopping, UnknownReason{}
		case w.run.loadFailed || w.crashedRun:
			return StateCrashed, UnknownReason{}
		case w.run.inGame:
			return StateRunning, UnknownReason{}
		}
		return StateStarting, UnknownReason{}
	case docker.StatusRestarting:
		if w.stopping {
			return StateStopping, UnknownReason{}
		}
		return StateCrashed, UnknownReason{}
	case docker.StatusPaused:
		return StateUnknown, UnknownReason{Kind: UnknownPaused}
	case docker.StatusCreated:
		// Docker never ran it, so it cannot have crashed.
		return StateStopped, UnknownReason{}
	}
	if w.expectRunning && !w.stopping {
		return StateCrashed, UnknownReason{}
	}
	return StateStopped, UnknownReason{}
}

// The kinds of UnknownReason.
const (
	// UnknownUnreachable: Docker answers nothing at Target (DOCKER_HOST).
	UnknownUnreachable = "docker-unreachable"
	// UnknownDocker: listing the containers failed.
	UnknownDocker = "docker"
	// UnknownInspect: reading the game container failed.
	UnknownInspect = "inspect"
	// UnknownPassword: the world's RCON password cannot be read; Detail
	// says why.
	UnknownPassword = "password"
	// UnknownAsking: Docker has not answered yet.
	UnknownAsking = "asking"
	// UnknownPaused: someone paused the game container in Docker.
	UnknownPaused = "paused"
)

// UnknownReason says why a game's state is Unknown; Kind is "" when it is
// known.
type UnknownReason struct {
	Kind, Target, Detail string
	text                 string
}

// Text is the reason in English, for the log and the API.
func (r UnknownReason) Text() string {
	switch r.Kind {
	case UnknownUnreachable, UnknownPassword:
		return r.text
	case UnknownDocker:
		return "Foreman cannot reach Docker. The details are in Foreman's log."
	case UnknownInspect:
		return "Foreman cannot read the game container from Docker. The details are in Foreman's log."
	case UnknownAsking:
		return "Foreman is still asking Docker about the game."
	case UnknownPaused:
		return "The game container is paused in Docker. Foreman never pauses it; unpause it with Docker."
	}
	return ""
}

// dockerFault is the reason shown for a failed Docker call. A Docker that
// answers nothing already has a plain sentence of its own; any other fault
// shows plain, never the raw error.
func dockerFault(kind string, err error) UnknownReason {
	if ue, ok := errors.AsType[*docker.UnreachableError](err); ok {
		return UnknownReason{Kind: UnknownUnreachable, Target: ue.Target, text: ue.Error()}
	}
	return UnknownReason{Kind: kind}
}

// logDockerFault logs a failed listing of containers with the raw error,
// which the page never shows. It logs once while the same fault lasts.
func (c *Controller) logDockerFault(before, err error) {
	c.logFault("cannot reach Docker", before, err)
}

// logFault logs a Docker fault's raw error once while the same fault lasts.
func (c *Controller) logFault(msg string, before, err error, args ...any) {
	if before != nil && before.Error() == err.Error() {
		return
	}
	raw := err
	if ue, ok := errors.AsType[*docker.UnreachableError](err); ok {
		raw = ue.Err
	}
	c.log.Warn(msg, append(args, "error", raw)...)
}
