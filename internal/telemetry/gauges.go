package telemetry

import "github.com/prometheus/client_golang/prometheus"

// Descriptors of the metrics read at scrape time (SPEC 24.3, 24.6). The
// scrape-time collector sends them with prometheus.MustNewConstMetric, so
// every name, help text and label list stays in this one file.
var (
	GameState = prometheus.NewDesc("foreman_game_state",
		"1 for the game's current state (SPEC 7.1), 0 for each of the others.",
		[]string{"world", "state"}, nil)
	GameStateSeconds = prometheus.NewDesc("foreman_game_state_seconds",
		"Seconds since the game's state last changed.", []string{"world"}, nil)
	PlayersOnline = prometheus.NewDesc("foreman_players_online",
		"Players online now (SPEC 8.1).", []string{"world"}, nil)
	PlayerOnline = prometheus.NewDesc("foreman_player_online",
		"1 for each player online now (SPEC 24.8).", []string{"world", "player"}, nil)
	GameTicks = prometheus.NewDesc("foreman_game_ticks",
		"Game time in ticks, from plain /time (SPEC 24.7).", []string{"world"}, nil)
	GameUPS = prometheus.NewDesc("foreman_game_ups",
		"Updates per second (SPEC 24.7); absent while paused or unknown.", []string{"world"}, nil)
	GamePaused = prometheus.NewDesc("foreman_game_paused",
		"1 while Foreman knows the game is paused (SPEC 24.7).", []string{"world"}, nil)
	GameCPUSeconds = prometheus.NewDesc("foreman_game_cpu_seconds_total",
		"CPU time the game container used; starts again at each new container.", []string{"world"}, nil)
	GameMemoryBytes = prometheus.NewDesc("foreman_game_memory_bytes",
		"Memory the game uses, as the Server page shows it (SPEC 7.2).", []string{"world"}, nil)
	GameMemoryLimitBytes = prometheus.NewDesc("foreman_game_memory_limit_bytes",
		"Docker's memory limit for the game, or the host's memory when none is set.", []string{"world"}, nil)
	SaveSizeBytes = prometheus.NewDesc("foreman_save_size_bytes",
		"Size of the save that loads next (SPEC 7.11).", []string{"world"}, nil)
	GameUpdateAvailable = prometheus.NewDesc("foreman_game_update_available",
		"1 when the release list holds a stable game release newer than the world's version (SPEC 24.12).",
		[]string{"world"}, nil)
	Worlds = prometheus.NewDesc("foreman_worlds",
		"Worlds by state.", []string{"state"}, nil)
	SnapshotLastTimestamp = prometheus.NewDesc("foreman_snapshot_last_timestamp_seconds",
		"When the world's newest snapshot was taken.", []string{"world"}, nil)
	SnapshotsBytes = prometheus.NewDesc("foreman_snapshots_bytes",
		"The space the world's snapshots add (SPEC 6.12).", []string{"world"}, nil)
	DataVolumeFreeBytes = prometheus.NewDesc("foreman_data_volume_free_bytes",
		"Free space on the disk that holds the worlds (SPEC 8.13).", nil, nil)
	UpdateAvailable = prometheus.NewDesc("foreman_update_available",
		"1 when the update check (SPEC 14.10) found a newer release of the component.",
		[]string{"component"}, nil)
)

// The label values of the scrape-time gauges with fixed lists (SPEC 24.6).
var (
	GameStates  = []string{"stopped", "starting", "running", "stopping", "crashed", "crash-looping", "unknown"}
	WorldStates = []string{"ready", "unfinished", "archived", "deleted"}
)

// ComponentForeman is foreman_update_available's one component.
const ComponentForeman = "foreman"
