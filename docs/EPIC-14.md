# Epic 14: Telemetry (#1058)

Branch `epic/14-telemetry`, cut from `main` at 774739d8. This plan lives
only on the epic branch; the closing task folds its lasting rules into
SPEC.md and ADR 0042 and deletes it.

Prometheus metrics at `/metrics`, read with a never-expiring `metrics`
token, and logs that stay JSON by default with a text option, cleaned of
control characters. The issue's comments hold the decisions made on
2026-11-28; the rulings below add the ones made on 2026-12-03.

## Rulings

1. **Log format.** `FOREMAN_LOG_FORMAT` is `json` (the default, and what
   Foreman writes today) or `text`. Any other value is a startup error.
   This replaces "text stays the default" in the issue: every install
   keeps its current output.
2. **No on or off switch for `/metrics`.** The token is the switch. With
   no metrics token nobody can read it, and revoking the token closes it.
3. **Only metrics tokens read `/metrics`.** Every other scope gets 403,
   and a metrics token gets 403 on `/mcp` and `/api/`. The scope stands
   outside the read, operate and admin ladder.
4. **Rate limit shared.** `/metrics` uses the same checks as `/mcp` and
   `/api/` (14.19), and its requests count with theirs.
5. **Histogram buckets** are the fixed lists in 24.6, not the library's
   defaults, which stop at 10 seconds.
6. **Operator guide** gets a Prometheus scrape config, the forward-auth
   note for `/metrics`, and four example alerts in prose: game not
   running, no snapshot in 24 hours, low disk, and crash rate. No Grafana
   dashboard.
7. **Game updates in metrics.** The background update check (14.10),
   under its existing switch (13.1), also reads the factorio.com release
   list every 6 hours. `foreman_game_update_available{world}` is 1 when
   that list has a stable release newer than the world's pinned version,
   for each active world. A separate metric, because Prometheus needs
   one label set per name; `foreman_update_available` keeps only
   `component="foreman"`. SPEC 3.7 and 14.10 change to allow this.
8. **A scrape only reads** (24.3): it never sends RCON, never calls
   Docker and never contacts the internet. A 20-second sampler in the
   monitor reads `/time` and `/players online` and keeps the answers in
   memory. It writes the players record at most once a minute, as now.
9. **Additions to the approved metric list,** from what the code has: the
   states `crash-looping` and `unknown` (7.1 has seven states); the
   scheduled-restart outcome `waited` is called `skipped`, which is
   7.12's word; and the operation labels gain `start`, `stop`,
   `restart`, `update` and `rollback`, which come free from the one
   place every game operation ends.
10. **Scope storage.** Migration 0014 rebuilds `api_tokens` to add
    `metrics` to the scope CHECK, the first table rebuild in this repo.
    Never-expiring follows from the scope; nothing stores it.
11. **Log keys.** The core keys (`time`, `level`, `msg`, `world`, `user`,
    `player`, `client`, `error`) are frozen in 15.1. The six `err` keys
    in `internal/game/saveplayers_seed.go` become `error`.
12. **Push or read.** Counters and histograms are written where the event
    happens, through package-level vectors in `internal/telemetry`.
    Gauges are read at scrape time from memory. Snapshot sizes and times
    are cached for 5 minutes. Only `internal/telemetry` and
    `internal/web/metrics.go` import client_golang, on Foreman's own
    registry.

## Tasks

| # | Task | Owner | Model | Files it may touch | Starts after |
|---|---|---|---|---|---|
| 1 | Spec, STACK and ADR: apply the text below to SPEC.md, STACK.md and a new `docs/adr/0042-metrics-scope-and-read-only-scrape.md` | builder | Sonnet | `docs/SPEC.md`, `docs/STACK.md`, `docs/adr/0042-*.md` | plan approval |
| 2 | Telemetry core: registry and metric definitions, `CleanLabel`, the cleaning log handler and `FOREMAN_LOG_FORMAT`, upstream counts, snapshot, import and purge durations, scheduled-restart outcomes, the game release read in the update check | builder | Opus | `go.mod`, `go.sum`, `internal/telemetry/**` (new), `cmd/foreman/main.go`, `internal/config/**`, `internal/world/{snapshot,import,worldfile_import,purge}.go`, `internal/schedule/schedule.go`, `internal/modportal/client.go`, `internal/releases/releases.go`, `internal/updatecheck/**`, and their tests | 1 |
| 3 | The `metrics` scope: migration 0014, never-expiring metrics tokens, 403 for them on `/mcp` and `/api/` | builder | Opus | `internal/store/migrations/0014_metrics_scope.sql` (new), `internal/store/apitokens.go`, `internal/auth/apitokens.go`, `internal/web/mcp.go` and `internal/web/api.go` (the 403 only), and their tests | 1 (beside 2) |
| 4 | Game readings: the 20-second sampler, UPS, paused, the cached online list, time in state and CPU total on `game.Status` (fields `StateSince`, `Ticks`, `UPS`, `Paused`, `Online []string`, `CPUSeconds`); crash, start and OOM counts and operation durations in `opRun.end`; join and leave log lines; the `err` to `error` rename | builder | Opus | `internal/game/**` only | 2 |
| 5 | `/metrics`: the endpoint and its token gate, the scrape-time collector, HTTP counts by route pattern, tool-call counts, sign-in refusal counts | builder | Opus | `internal/web/metrics.go` (new), `internal/web/server.go`, `internal/web/middleware.go`, `internal/web/mcp.go` (tool-call middleware), `internal/web/accounts.go`, `internal/web/oidc.go`, `internal/web/identity.go`, and their tests | 3 and 4 (from 4's verified head) |
| 6 | API tokens page: the Metrics scope option, "Never" as its expiry, no Renew for it, the `/metrics` address on the created page, in all eight languages | ui-designer | Opus | `internal/web/apitokens.go`, `templates/apitokens.html`, `templates/apitokencreated.html`, `internal/i18n/locales/*/apitokens.json`, `internal/i18n/translated/apitokens.json`, the API tokens e2e spec | 3 (beside 4 and 5) |
| 7 | Closing. Tester first: new tests only, covering a leak scan of a scrape, that a scrape makes no RCON, Docker or network call, label caps and control characters, and `TestRealGameMetrics` (game tag) for the 18.14 gate. Then the fold: STATUS, SPEC from this plan, OPERATOR.md (ruling 6), shard times, delete this plan | tester, then orchestrator | Opus | tester: new test files only; fold: `docs/STATUS.md`, `docs/SPEC.md`, `docs/OPERATOR.md`, `e2e/shard-times.json`, this file | 5 and 6 |

**Waves.** Wave 1 is task 1 (the plan PR carries this file; task 1 lands
the spec text right after it). Wave 2 is tasks 2 and 3 together. Wave 3
is task 4 (from 2) and task 6 (from 3). Wave 4 is task 5, from task 4's
verified head with 3 merged in. Wave 5 is task 7.

**Reviews.** code-reviewer on every task. security-reviewer on 2 (log
cleaning, secrets), 3 (tokens), 4 (new RCON polling) and 5 (the endpoint
gate, untrusted labels). devops-reviewer on 2 (new dependency, new
variable, image size), 3 (the migration) and 7 (OPERATOR.md).
a11y-reviewer on 6.

**Real-game check.** Task 4 changes `internal/game`, so the full `make
test-game` runs on the epic head. `TestRealGameMetrics` runs on 1.1.110,
2.0.77 and 2.1.24 and covers the 18.14 gate. It also proves what the UPS
research took only from the documentation: the `/time` reply forms on
1.1.110 and 2.1.24, that `/time` stays frozen while the game is
auto-paused, and that nothing the poll sends shows in chat. It turns
`auto_pause` off to measure UPS.

**Left out on purpose.** Player history, per-player counters, addresses
and chat in metrics; per-mod series; counts of webhook deliveries and
OIDC calls; detecting the 2.x `auto_pause_when_players_connect` pause,
which cannot be seen without Lua; a log-level variable; a separate
metrics port; sharper UPS through a mod command; a Grafana dashboard.

## Spec text for task 1

### New section 24

## 24. Telemetry

24.1. **Metrics endpoint.** Foreman serves Prometheus metrics at
`GET /metrics` on its main listener, in the Prometheus text format, or
OpenMetrics when the scraper asks for it. Any other method answers 405. (P1)

24.2. **Who may read.** Only an API token whose scope is `metrics`
(12.10), sent in `Authorization: Bearer`. Another scope gets 403, no
token or a bad one gets 401, and a metrics token gets 403 on `/mcp` and
`/api/`. The checks of 14.19 apply as on `/mcp`: the per-address failure
limit, the token's own 120 requests a minute with at most 4 at once, and
the Origin rule. The endpoint never reads a cookie, a session or a
trusted header. It has no on or off switch: with no metrics token, nobody
can read it, and revoking the token closes it at once. (P1)

24.3. **A scrape only reads.** Answering `/metrics` never sends an RCON
command, never calls Docker, never contacts the internet, and writes
nothing but the token's last use (12.10). It reports what Foreman holds
in memory, plus free space and the size of the save that loads next,
read from the file system. Figures that need a walk of the snapshot
folders are at most 5 minutes old. One collector that fails leaves its
own metrics out and the rest of the answer stands. (P1)

24.4. **A stable contract.** Every metric name starts with `foreman_`
and carries its unit (`_seconds`, `_bytes`, `_total`). Foreman may add
metrics and label values. It never renames or removes one, or changes
what one means, without saying so in the release notes of a new major
version. Prometheus's own Go and process metrics (`go_`, `process_`)
come from the library as they are. (P1)

24.5. **Worlds in labels.** A per-world metric's `world` label is the
world's id (5.2), never its name, so a rename keeps the series and no
name a person typed becomes a label. Game metrics cover every active
world (3.4), so a second running world needs no new metric. Snapshot
metrics cover every world that is not deleted. (P1)

24.6. **The metrics.**

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `foreman_game_state` | gauge | world, state | 1 for the current state of 7.1 (`stopped`, `starting`, `running`, `stopping`, `crashed`, `crash-looping`, `unknown`), 0 for each of the others |
| `foreman_game_state_seconds` | gauge | world | Seconds since the state last changed |
| `foreman_players_online` | gauge | world | Players online now (8.1) |
| `foreman_player_online` | gauge | world, player | 1 per player online now (24.8) |
| `foreman_game_ticks` | gauge | world | Game time in ticks, from plain `/time` (24.7) |
| `foreman_game_ups` | gauge | world | Updates per second (24.7); absent while paused or unknown |
| `foreman_game_paused` | gauge | world | 1 while Foreman knows the game is paused (24.7) |
| `foreman_game_crashes_total` | counter | world, reason | Crashes by reason id of 8.7, or `unknown` |
| `foreman_game_starts_total` | counter | world, result | Starts, restarts and switch starts: `ok`, `refused`, `failed` (7.13) |
| `foreman_scheduled_restarts_total` | counter | outcome | `done`, `skipped` (players stayed online), `cancelled` (an admin's Cancel stop), `missed` (7.12) |
| `foreman_game_cpu_seconds_total` | counter | world | CPU time the game container used, from Docker; starts again at each new container |
| `foreman_game_memory_bytes` | gauge | world | Memory in use, as 7.2 shows it |
| `foreman_game_memory_limit_bytes` | gauge | world | Docker's limit, which is the host's memory when none is set |
| `foreman_game_oom_kills_total` | counter | world | Crashes named `out-of-memory` (8.7) |
| `foreman_save_size_bytes` | gauge | world | Size of the save that loads next (7.11) |
| `foreman_game_update_available` | gauge | world | 1 when the release list holds a stable game release newer than the world's version (24.12) |
| `foreman_worlds` | gauge | state | Worlds by state: `ready`, `unfinished`, `archived`, `deleted` |
| `foreman_snapshot_last_timestamp_seconds` | gauge | world | When the newest snapshot was taken |
| `foreman_snapshots_bytes` | gauge | world | The space the world's snapshots add (6.12) |
| `foreman_data_volume_free_bytes` | gauge | | Free space on the disk that holds the worlds (8.13) |
| `foreman_operation_duration_seconds` | histogram | op, result | `start`, `stop`, `restart`, `switch`, `update`, `rollback`, `mods`, `restore`, `snapshot`, `import`, `purge`; result `ok`, `refused`, `failed` |
| `foreman_build_info` | gauge | version, commit | Always 1 |
| `foreman_start_time_seconds` | gauge | | When Foreman started |
| `foreman_http_requests_total` | counter | route, code | Requests by route (24.10) and status |
| `foreman_http_request_duration_seconds` | histogram | route | Time to answer |
| `foreman_signin_refused_total` | counter | reason | `password`, `rate-limited`, `busy`, `oidc`, `header-network` |
| `foreman_api_calls_total` | counter | tool, scope, result | MCP and REST tool calls: `ok`, `refused`, `error`. Never the token or its name |
| `foreman_upstream_requests_total` | counter | service, result | `mod-portal`, `factorio-releases`, `docker-hub`, `github`; result `ok`, `http-error`, `failed` |
| `foreman_upstream_duration_seconds` | histogram | service | Time per request |
| `foreman_update_available` | gauge | component | `foreman`: 1 when the update check (14.10) found a newer release |

Histogram buckets, in seconds: HTTP 0.005, 0.01, 0.025, 0.05, 0.1,
0.25, 0.5, 1, 2.5, 5, 10, 30, 60; upstream 0.1, 0.25, 0.5, 1, 2.5, 5,
10, 30, 60, 300; operations 1, 5, 10, 30, 60, 120, 300, 600, 1800,
3600. (P1)

24.7. **Ticks, UPS and pause.** Every 20 seconds while a game is in
game, Foreman sends plain `/time` and `/players online` over RCON, never
Lua, so achievements stay on (8.15). Ticks are the `/time` seconds times
60. UPS is the change in ticks divided by the wall-clock seconds between
two readings of the same run, so it is good to about 3 UPS. A start, a
switch, a restart, re-attaching after Foreman restarts, or a failed
reading gives no UPS until two good readings follow. `foreman_game_paused`
is 1 while the run was started with `auto_pause` on and nobody is online.
UPS is then absent rather than 0. An admin's pause with players online
reads 0 UPS with paused at 0: without Lua it cannot be told apart from a
frozen game, and this is accepted. (P1)

24.8. **Players in metrics.** Only players online now: one series each,
value 1, removed when they leave. There is no player history, no
per-player counter and no address in metrics; joins and leaves with
names go to the log (15.5). A name is cleaned (24.9). Names that clean
to the same text share one series. At most 200 player series per world;
`foreman_players_online` still counts everyone. (P1)

24.9. **Label values from outside.** A label value that comes from the
game, today only a player's name, has every C0 and C1 control character,
DEL, Unicode bidirectional control and invalid UTF-8 byte replaced with
U+FFFD, and is cut to 64 bytes at a character boundary. A value that is
empty afterwards is left out. Every other label value comes from a fixed
list in 24.6, a world id, a route pattern, a tool name or Foreman's own
version. (P0)

24.10. **Routes.** The `route` label is the pattern the router matched,
such as `GET /worlds/{id}`, or `unmatched`. It is never the request's
path or query. (P1)

24.11. **Never in metrics.** No secret (14.8), no token or token name, no
user name, no player address, no chat, no log line, and no world, save,
mod or file name. (P0)

24.12. **Game updates.** While the update check is on (13.1), it also
reads the factorio.com release list on the same schedule (14.10) and
keeps the newest stable version in memory. A world's
`foreman_game_update_available` is 1 when that version is newer than the
world's pinned version, for each active world, and absent until the
first good read. A failed read keeps the last answer. (P1)

### Edits elsewhere in SPEC.md

- **3.2 table, new row.** `FOREMAN_LOG_FORMAT` | `json` | `json` or
  `text` (15.1). Any other value is a startup error.
- **3.7.** After "when the admin opens a page that shows them", add:
  "The one exception is the update check (14.10), which also reads the
  release list in the background while its switch is on (24.12)."
- **8.15.** Replace "Foreman asks at most once a minute and at each
  finished save" with "Foreman asks every 20 seconds while the game is in
  game (24.7) and at each finished save, and writes the figure into the
  players record (8.14) at most once a minute."
- **12.10, first paragraph.** "...the REST API (section 23) and the
  metrics endpoint (24.2) accept one."
- **12.10, Creating.** Add: "For a metrics token the page shows the
  address of `/metrics` instead, built the same way."
- **12.10, Scope.** Add: "**metrics**: only `GET /metrics` (24.2). It
  stands apart from the three above: it includes none of them, and none
  of them includes it."
- **12.10, Period.** "Every token except a metrics token expires 30 days
  after it was created or last renewed. This is not a setting. A metrics
  token never expires. It stays Valid until it is revoked, has no
  reminder or banner, cannot be renewed, and the list shows its expiry as
  'Never'."
- **12.10, Storage.** Add: "Never expiring follows from the scope; no
  field stores it."
- **14.1 table, new row.** Metrics reader | A program such as Prometheus
  reading `/metrics` with a metrics token | Only reading `/metrics`.
- **14.7.** "...the REST API (`/api/`) and the metrics endpoint
  (`/metrics`, GET only) are the exceptions."
- **14.8.** "...never appear in a log line, a metric, an API response..."
- **14.10, update check.** Add: "While its switch is on it also reads
  the factorio.com release list on the same schedule, with the release
  list's limits above (24.12)."
- **14.19.** `/mcp`, `/api/` and `/metrics` requests count together; add
  `/metrics` to the Origin line and the forward-auth line. Accepted
  risk: "A metrics token never expires. A user removed at the proxy or
  the OIDC provider keeps a working metrics token until an admin revokes
  it. A leaked one shows who is online and the state of the worlds, and
  nothing else. The token list shows each token's owner and last use."
- **New 14.20, Telemetry.** "Logs and metrics never hold a secret
  (14.8), a player's network address, chat text or the game's own log
  lines. Text from players, mods, files or the game is cleaned before it
  is logged (15.4) or used as a label (24.9). Untrusted text goes in a
  field, never in a log message. Foreman's own pages never rely on
  another tool to escape these values. (P0)"
- **15.1.** "Foreman writes structured logs to standard output, one line
  per event: a JSON object by default, or `key=value` text when
  `FOREMAN_LOG_FORMAT` is `text` (3.2). The keys `time`, `level`, `msg`,
  `world`, `user`, `player`, `client` and `error` keep their names and
  meanings. (P0)"
- **15.2.** Add: "Foreman's own join and leave lines (15.5) are not
  copies of the game's lines."
- **New 15.3.** "Text from outside Foreman goes in a field, never in the
  message: player names, chat, world, save, mod and file names, request
  paths, and error text that may quote them. (P0)"
- **New 15.4.** "Every logged value, message included, has C0 and C1
  control characters, DEL, Unicode bidirectional controls and invalid
  UTF-8 bytes replaced with U+FFFD before either format writes the line,
  so a player's name or a requested path cannot recolour or rewrite a
  line in `docker logs`. (P0)"
- **New 15.5.** "Foreman logs a `player joined` and a `player left` line
  at Info, with `world` and `player`, for each join and leave it sees
  (8.1). It never logs or exports a player's network address. (P1)"
- **23.9.** `/mcp`, `/api/` and `/metrics` requests count together.
- **18.14, new entry.**

  18.14. **Epic 14: Telemetry** (#1058). Section 24; the metrics scope
  and its never-expiring tokens (12.10, 14.19); `/time` every 20 seconds
  (8.15); the game release read in the update check (3.7, 14.10); JSON
  or text logs, cleaned values and join and leave lines (3.2, 15); 14.20.
  **Gate:** against real `factoriotools/factorio` containers on 1.1.110,
  2.0.77 and 2.1.24, using `curl` and a metrics token: with `auto_pause`
  off, `/metrics` shows the world `running`, its ticks rising and its UPS
  between 57 and 63 within 60 seconds of reaching InGame, and CPU and
  memory for the game container; with `auto_pause` on and nobody online,
  `foreman_game_paused` is 1, UPS is absent and the ticks stop; a
  snapshot adds 1 to the operation histogram's `snapshot` count; a
  `docker kill` of the game adds 1 to `foreman_game_crashes_total` and
  the state reads `crashed`. The same request without a token gets 401
  and with an admin token gets 403, and the metrics token gets 403 on
  `/mcp` and `/api/`. The game's log holds no `/c`, `/sc` or
  `/silent-command`, and neither the scrape nor Foreman's log holds the
  RCON password, the game password or the token.

### STACK.md

- **Section 1.** Add `github.com/prometheus/client_golang` v1.25.0,
  direct from Epic 14, for `/metrics` (SPEC 24). It brings in
  `client_model`, `common`, `procfs`, `google.golang.org/protobuf`,
  `xxhash`, `perks`, `goautoneg` and `klauspost/compress`, all indirect.
- **Section 7.** "logs use `log/slog` in JSON, or text with
  `FOREMAN_LOG_FORMAT`. A wrapping handler cleans every value (SPEC
  15.4)."
- **Section 12, Metrics (SPEC 24).** client_golang on Foreman's own
  registry, never the global default; only `internal/telemetry` and
  `internal/web/metrics.go` import it. Rejected: a hand-written text
  format (no dependency, but OpenMetrics, compression and histograms
  would be mine to get right) and `VictoriaMetrics/metrics` (fewer
  dependencies, but not the reference library).

### ADR 0042

"Metrics: a separate never-expiring scope, and a scrape that only reads."
Why the scope stands outside the ladder; why a scrape never calls RCON or
Docker; why plain `/time` and not Lua (the UPS research in #1058); and the
rejected options: an unauthenticated port, Lua polling, and a mod command.
