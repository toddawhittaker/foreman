package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// PathMetrics is the Prometheus endpoint (SPEC 24.1).
const PathMetrics = "/metrics"

// snapshotFiguresAge is how old the figures that need a walk of the
// snapshot and world folders may be (SPEC 24.3).
const snapshotFiguresAge = 5 * time.Minute

// maxPlayerSeries caps foreman_player_online per world (SPEC 24.8).
const maxPlayerSeries = 200

// scrapeWait bounds the store reads of one scrape, and its wait for the
// folder walk.
const scrapeWait = 10 * time.Second

// metricsRoutes adds GET /metrics (SPEC 24.1, 24.2). Each request passes,
// in order: no foreign Origin (403), GET only (405), the token checks /mcp
// and /api/ share, so its requests count with theirs (SPEC 23.9), and a
// metrics token (403). There is no on or off switch: the token is the
// switch. Nothing here reads a cookie, a session or a trusted header.
func (s *server) metricsRoutes(checks func(http.Handler) http.Handler) {
	s.metrics = newScrapeCollector(s)
	// The scrape-time collector lives on this handler's own registry, so
	// each handler reports its own worlds; the pushed metrics live on
	// telemetry's. One gather reads both.
	own := prometheus.NewRegistry()
	own.MustRegister(s.metrics)
	serve := promhttp.HandlerFor(prometheus.Gatherers{telemetry.Registry(), own}, promhttp.HandlerOpts{
		ErrorLog: metricsErrorLog{s.log},
		// A collector that fails leaves its own metrics out (SPEC 24.3).
		ErrorHandling:     promhttp.ContinueOnError,
		EnableOpenMetrics: true,
	})
	inner := checks(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mcpRequestToken(mcpauth.TokenInfoFromContext(r.Context())).Scope != auth.ScopeMetrics {
			http.Error(w, "Only a token with the metrics scope reads /metrics.", http.StatusForbidden)
			return
		}
		serve.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc(PathMetrics, func(w http.ResponseWriter, r *http.Request) {
		if !s.mcpOrigin(r) {
			http.Error(w, "Requests from a web page are refused.", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// metricsErrorLog writes the library's gather errors to Foreman's log.
type metricsErrorLog struct{ log *slog.Logger }

func (l metricsErrorLog) Println(v ...any) { l.log.Warn("metrics: " + fmt.Sprint(v...)) }

// gameReleaseCheck is the part of the update check that knows the newest
// game release (SPEC 24.12). An UpdateCheck without it reports no game
// updates.
type gameReleaseCheck interface {
	NewestGame(context.Context) (string, bool)
}

// scrapeCollector reads the gauges of SPEC 24.6 when Prometheus scrapes.
// It reads only memory, the store and the file system: never RCON, Docker
// or the internet (SPEC 24.3).
type scrapeCollector struct {
	s *server
	// status and activeWorlds are the game's status and the active worlds;
	// tests replace them.
	status       func(id string) game.Status
	activeWorlds func(context.Context) ([]string, error)
	// wait bounds one scrape's reads and walk is the folder walk; tests
	// replace them.
	wait time.Duration
	walk func(context.Context, *world.Manager, time.Time) *folderFigures

	// turn is held by the scrape that walks; others wait for it, each only
	// as long as its own bound.
	turn    chan struct{}
	figures *folderFigures
}

// folderFigures are the figures that walk the world and snapshot folders,
// kept for snapshotFiguresAge.
type folderFigures struct {
	at       time.Time
	byState  map[string]int
	worlds   []string // the worlds that are not deleted
	newest   map[string]time.Time
	adds     map[string]uint64
	worldErr error
	snapErr  error
}

func newScrapeCollector(s *server) *scrapeCollector {
	c := &scrapeCollector{s: s, status: s.game.Status, wait: scrapeWait, walk: walkFolders,
		turn: make(chan struct{}, 1)}
	c.activeWorlds = func(ctx context.Context) ([]string, error) {
		// One world is active at a time today (SPEC 5.3); the collector
		// already covers each one in the list.
		id, found, err := s.store.ActiveWorld(ctx)
		if err != nil || !found {
			return nil, err
		}
		return []string{id}, nil
	}
	return c
}

var scrapeDescs = []*prometheus.Desc{
	telemetry.GameState, telemetry.GameStateSeconds, telemetry.PlayersOnline, telemetry.PlayerOnline,
	telemetry.GameTicks, telemetry.GameUPS, telemetry.GamePaused, telemetry.GameCPUSeconds,
	telemetry.GameMemoryBytes, telemetry.GameMemoryLimitBytes, telemetry.SaveSizeBytes,
	telemetry.GameUpdateAvailable, telemetry.Worlds, telemetry.SnapshotLastTimestamp,
	telemetry.SnapshotsBytes, telemetry.DataVolumeFreeBytes, telemetry.UpdateAvailable,
}

// Describe implements prometheus.Collector.
func (c *scrapeCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range scrapeDescs {
		ch <- d
	}
}

// Collect implements prometheus.Collector. A part that fails sends an
// invalid metric, which leaves only that part out (SPEC 24.3).
func (c *scrapeCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), c.wait)
	defer cancel()
	ids, err := c.activeWorlds(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(telemetry.GameState, err)
	}
	newestGame, gameKnown := "", false
	if g, ok := c.s.updates.(gameReleaseCheck); ok {
		newestGame, gameKnown = g.NewestGame(ctx)
	}
	for _, id := range ids {
		c.collectGame(ch, id, newestGame, gameKnown)
	}
	c.collectFolders(ctx, ch)
	if c.s.worlds != nil {
		if free, err := world.FreeBytes(c.s.worlds.Dirs().Worlds); err != nil {
			ch <- prometheus.NewInvalidMetric(telemetry.DataVolumeFreeBytes, err)
		} else {
			ch <- prometheus.MustNewConstMetric(telemetry.DataVolumeFreeBytes, prometheus.GaugeValue, float64(free))
		}
	}
	if c.s.updates != nil {
		ch <- prometheus.MustNewConstMetric(telemetry.UpdateAvailable, prometheus.GaugeValue,
			oneIf(c.s.updates.Newer(ctx) != ""), telemetry.ComponentForeman)
	}
}

// collectGame sends one active world's game gauges, from the status the
// monitor keeps in memory (SPEC 24.7).
func (c *scrapeCollector) collectGame(ch chan<- prometheus.Metric, id, newestGame string, gameKnown bool) {
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, append([]string{id}, labels...)...)
	}
	st := c.status(id)
	for _, state := range telemetry.GameStates {
		gauge(telemetry.GameState, oneIf(string(st.State) == state), state)
	}
	if !st.StateSince.IsZero() {
		gauge(telemetry.GameStateSeconds, max(c.s.now().Sub(st.StateSince).Seconds(), 0))
	}
	// A nil list is unknown, so neither the count nor the names are given;
	// an empty one is nobody online.
	if st.Online != nil {
		gauge(telemetry.PlayersOnline, float64(len(st.Online)))
		for _, name := range playerLabels(st.Online) {
			gauge(telemetry.PlayerOnline, 1, name)
		}
	}
	if st.TicksKnown {
		gauge(telemetry.GameTicks, float64(st.Ticks))
	}
	if st.UPSKnown && !st.Paused {
		gauge(telemetry.GameUPS, st.UPS)
	}
	gauge(telemetry.GamePaused, oneIf(st.Paused))
	if st.HaveUsage {
		ch <- prometheus.MustNewConstMetric(telemetry.GameCPUSeconds, prometheus.CounterValue, st.CPUSeconds, id)
		gauge(telemetry.GameMemoryBytes, float64(st.MemoryBytes))
	}
	if st.MemoryLimit > 0 {
		gauge(telemetry.GameMemoryLimitBytes, float64(st.MemoryLimit))
	}
	if c.s.worlds == nil {
		return
	}
	if save, found, err := c.s.worlds.LoadTarget(id); err != nil {
		ch <- prometheus.NewInvalidMetric(telemetry.SaveSizeBytes, err)
	} else if found {
		gauge(telemetry.SaveSizeBytes, float64(save.Size))
	}
	if gameKnown {
		if meta, err := c.s.worlds.Meta(id); err != nil {
			ch <- prometheus.NewInvalidMetric(telemetry.GameUpdateAvailable, err)
		} else if meta.GameVersion != "" {
			gauge(telemetry.GameUpdateAvailable, oneIf(world.CompareGameVersions(newestGame, meta.GameVersion) > 0))
		}
	}
}

// playerLabels cleans the names (SPEC 24.9), drops empty ones, merges names
// that clean to the same text and keeps at most maxPlayerSeries (SPEC 24.8).
func playerLabels(online []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range online {
		if len(out) == maxPlayerSeries {
			break
		}
		// A name that held a world secret is counted but gets no series
		// (SPEC 14.8, 24.9).
		if strings.Contains(name, game.Mask) {
			continue
		}
		clean := telemetry.CleanLabel(name)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

// collectFolders sends the worlds by state and each world's snapshot
// figures, from a walk at most snapshotFiguresAge old.
func (c *scrapeCollector) collectFolders(ctx context.Context, ch chan<- prometheus.Metric) {
	if c.s.worlds == nil {
		return
	}
	f, err := c.folderFigures(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(telemetry.Worlds, err)
		ch <- prometheus.NewInvalidMetric(telemetry.SnapshotsBytes, err)
		ch <- prometheus.NewInvalidMetric(telemetry.SnapshotLastTimestamp, err)
		return
	}
	if f.worldErr != nil {
		ch <- prometheus.NewInvalidMetric(telemetry.Worlds, f.worldErr)
	} else {
		for _, state := range telemetry.WorldStates {
			ch <- prometheus.MustNewConstMetric(telemetry.Worlds, prometheus.GaugeValue, float64(f.byState[state]), state)
		}
	}
	// Both snapshot metrics come from the one count, so a failed count
	// shows in the log under each.
	if f.snapErr != nil {
		ch <- prometheus.NewInvalidMetric(telemetry.SnapshotsBytes, f.snapErr)
		ch <- prometheus.NewInvalidMetric(telemetry.SnapshotLastTimestamp, f.snapErr)
		return
	}
	for _, id := range f.worlds {
		if t, ok := f.newest[id]; ok {
			ch <- prometheus.MustNewConstMetric(telemetry.SnapshotLastTimestamp, prometheus.GaugeValue,
				float64(t.UnixNano())/1e9, id)
		}
		ch <- prometheus.MustNewConstMetric(telemetry.SnapshotsBytes, prometheus.GaugeValue, float64(f.adds[id]), id)
	}
}

// folderFigures returns the cached walk, walking again when it is older
// than snapshotFiguresAge. Concurrent scrapes wait for one walk, but no
// longer than ctx allows, so a stuck walk never queues scrapes without
// limit. A walk cut short by ctx is not kept.
func (c *scrapeCollector) folderFigures(ctx context.Context) (*folderFigures, error) {
	select {
	case c.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the folder walk: %w", ctx.Err())
	}
	defer func() { <-c.turn }()
	now := c.s.now()
	if c.figures != nil && now.Sub(c.figures.at) < snapshotFiguresAge && !now.Before(c.figures.at) {
		return c.figures, nil
	}
	f := c.walk(ctx, c.s.worlds, now)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("walk the folders: %w", err)
	}
	c.figures = f
	return f, nil
}

func walkFolders(ctx context.Context, m *world.Manager, now time.Time) *folderFigures {
	f := &folderFigures{at: now, byState: map[string]int{}, newest: map[string]time.Time{}}
	list, err := m.List(ctx)
	if err == nil {
		for _, w := range list {
			f.worlds = append(f.worlds, w.ID)
			switch {
			case w.Archived:
				f.byState["archived"]++
			case w.Unfinished:
				f.byState["unfinished"]++
			default:
				f.byState["ready"]++
			}
		}
		var deleted []world.DeletedWorld
		deleted, err = m.Deleted()
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		f.byState["deleted"] = len(deleted)
	}
	f.worldErr = err
	count, err := m.CountSnapshots()
	if err != nil {
		f.snapErr = err
		return f
	}
	if f.worldErr != nil {
		// Without the list the live worlds are unknown, and deleted ones
		// must not be reported (SPEC 24.5).
		f.snapErr = f.worldErr
		return f
	}
	f.adds = count.WorldAdds()
	for _, u := range count.Snapshots() {
		if t, ok := f.newest[u.WorldID]; !ok || u.TakenAt.After(t) {
			f.newest[u.WorldID] = u.TakenAt
		}
	}
	return f
}

func oneIf(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
