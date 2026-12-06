# Status

**Released: Foreman 1.0.0, 2026-12-05.** Tag `v1.0.0` at `50e03f5b`,
image `ghcr.io/toddawhittaker/foreman:1.0.0`, index digest
`sha256:9862cb34d5b1e2444985efc871d17b183090274636a2ac9476186813df5d6842`
(`linux/amd64` and `linux/arm64`). Its attestation verifies against
`refs/tags/v1.0.0`.

This file is the current state: what is released, the known limits, the
open gaps and the hand checks still owed. Each epic's fold keeps it
current: it adds the gaps and limits the epic leaves, removes the ones it
fixed, and updates the header and the gates (docs/WORKFLOW.md, "Epic
plans"). The history of what each epic delivered lives in git, the
merged pull requests and the release notes, not here.

The real-game tests pin only the latest patch of each line: 1.1.110,
2.0.77 and 2.1.24 (STACK.md).

## Gates

- **Gate A (SPEC 19.1)** passed on 2026-11-05.
- **Gate B (SPEC 19.2)** passed on `1.0.0-rc.1` on 2026-12-05: a clean
  amd64 host, following only OPERATOR.md from an anonymous pull, reached
  a running Space Age 2.1.25 server with three portal mods in 7 minutes
  54 seconds.
- **Gate C (SPEC 19.3)** passed on `1.0.0-rc.2` on 2026-12-05, the commit
  `1.0.0` was built from. Idle memory was 62.61 MiB on a fresh container
  (16.2); the image is 13.6 MB on amd64 and 12.5 MB on arm64, compressed
  (16.1). A mod that crashed the game on load was undone in 2 clicks: the restore link and its confirmation.
- The Epic 11a gate on the trial deployment was skipped; Gate C stands in
  for it.

## Known limits in 1.0.0

Each fails safe or is a risk the spec already accepts.

- 4.5: the RCON password is in the game's process arguments (OPERATOR
  section 4 covers hiding them).
- 3.6: `mod-list.json` is 0646 while the game runs; re-checked on every
  start.
- 6.8, 6.11: the running game can write its world's hard-linked mod zips;
  folder mod copies reserve no disk; a 1 GB mod download can fill a nearly
  full disk between space checks.
- 8.7, 8.9: a crash that Docker restarts inside one stream reconnect gap
  is never read out.
- 8.9: the crash-loop mark lives only in memory. After a Foreman restart
  the world shows as stopped, and a restore leaves it stopped, so Undo
  needs a Start as well.
- 8.9: an admin's Stop cannot clear the crash-loop mark.
- 6.5: a restore whose start check refuses is headed "The restore failed",
  although the files were restored and only the start was refused.
- 7.4, 9.3: some pre-start edges refuse rather than offer a fix.
- 5.6, 11: the 2.1.13 to 2.1.17 save layouts are untested.
- 12.7: group membership is checked only at sign-in.
- 14.6: a fault reading an upload limit uses the default.
- 6.5, 17.5: a bulk Restore asks no typed confirmation.
- 5.14: a staged world file is not tied to its uploader.
- 5.1, 6.7: a `world.json` swapped by hand mid-rename, or a hand-edited
  snapshot sequence number, is not caught.
- 12.10: a token's scope is not checked against its owner's role; it
  matters only once a second role exists.
- 3.2: a non-ASCII public host is refused, not converted.
- 16.2: after a burst of requests, idle memory settles near 85 MiB.
- 14.10: an rc build never shows its own final as newer.
- 17.9: the Done box after a mod change on an Unfinished active world
  lacks "Next: Map settings".
- 17.12: stacked tables on a phone read each label twice to a screen
  reader.
- DESIGN "no moving controls": the Server page buttons keep their place
  in English only.
- The Unraid template has not been run against a published image.
- 4.13, 14.16: the VPN sidecar is untried against a live VPN (#1350).

## Open gaps

Grouped by area. Each is known and accepted unless it names an open
issue.

### Worlds and snapshots

- A session that expires during a long upload, download, import or
  restore does not stop it (14.6).
- An upload's idle limit is 60 seconds without progress, not a minimum
  speed. One signed-in session trickling two uploads holds both upload
  places and keeps their declared bytes promised, so other admins get 429
  and, on a fairly full disk, large writes are refused until the
  connections close (14.6, 6.11). Nothing is damaged.
- Free space is briefly counted twice while a write runs, which errs on
  the safe side (6.11).
- Snapshot hashes are checked before a restore stages files, not again
  while linking; a file changed in that window is not caught. Reusing a
  hash when inode, size and time are unchanged can be fooled by a
  deliberate same-size rewrite with the time set back (6.5, 6.7).
- Skipped unreadable snapshot folders, and retention or cleanup failures
  after a success, are reported only in the log (6.6).
- Snapshot and restore are refused while Docker cannot be reached,
  because Foreman cannot tell whether the game runs (6.10).
- Restore's final name re-check lists every world while it holds the
  create lock (6.5).
- `mods/mod-list.json` differs in every snapshot, because the game and the
  image's entrypoint rewrite it at each start (6.1).
- A file held only by snapshots of two different worlds counts toward
  neither world's figure, so the Worlds list can add up to less than the
  Snapshots tab total (5.4, 6.12).
- The restore page shows a snapshot's size without `snapshot.json`, so it
  differs from the lists by a few hundred bytes (6.5).
- Snapshot bulk selection is capped by the 64 KB form limit, about 1,500
  snapshots; after "Select all automatic" a reload asks to resend the form
  (6.12).
- There is no delete of a single save (5.11).
- "Last played" shows the import time for a world that was never played
  (5.4). (not rechecked)
- The server keeps no limit on a world name's length; only the form's
  `maxlength` of 100 does (5.8).
- A world file export writes its audit entry before streaming starts, and
  a download that fails after its first byte can only break the
  connection. The export card always shows its note about a running game
  (5.13).
- A bad or newer world file, or an unsupported game version, gets an error
  page with a way back, not a field error on the Import page; a staged file
  that fails a version check stays until the hourly cleanup (5.14).
- The autosave tidy's snapshot and audit entry name "Foreman", not the
  user who started the game (11.6). Leftover `.tidy.zip` files that fit no
  mapping for the current slot count make every start skip the tidy and
  log why; the admin fixes the files by hand or restores the snapshot.
  The tidy's mapping is exact only in the cases 11.6 names under
  "Accuracy".
- The retry mark for a failed reset of the chosen save lives in memory, so
  a Foreman restart in between loses it (7.11).
- A settings file write can race a container that Docker restarts in the
  same moment; the window is small and the snapshot comes first (11.3).
- The delete page's "action in flight" refusal is not atomic with
  starting an action (5.10).
- An import of snapshots inside world files (5.15, not built) must reset
  the snapshot sequence number when it is built.

### Game versions

- The "Update anyway" fingerprint leaves out the target version, and the
  start-anyway fingerprint leaves out the save name; both are accepted
  trade-offs (10.4, 7.4).
- The releases client's `http.ProxyFromEnvironment` and its real
  10-second deadline are untested (10.2).
- No real-game test covers updates within a line or the 2.1.9
  map-settings layout, since only the latest patch of each line is pinned;
  2.1.24 is checked to refuse the 2.1.9 file (10.3). Mods that break across
  a line are not covered either.
- The arm64 game image is experimental upstream, and the real-game tests
  run on amd64 only (3.1).
- A development build, with no release version, never shows
  `foreman_game_update_available` (24.12).

### Server control and live operations

- The check that nothing else shares the game network runs at start only,
  so a container that joins later is noticed at the next start (4.4, 12.6).
- A runtime that creates neither `/.dockerenv` nor `/run/.containerenv`,
  used with a `unix://` socket, gives Foreman no sign that it runs in a
  container, so the network checks do not run (4.4).
- Foreman cannot see a socket proxy that also publishes a host port;
  OPERATOR.md says never to publish it (3.2, 14.2).
- A `DOCKER_HOST` that cannot be resolved refuses only its port until it
  first resolves, and a Docker daemon listening on another address is not
  refused (8.11).
- With Foreman outside a container, a new game's range is recorded only
  after its container starts, so for that moment the trusted-header range
  guard does not cover it (12.6).
- The game port, 34197, is fixed; a per-world port would be an additive
  `world.json` field (4.4, 5.3).
- A game password set through the console is masked by pattern only; a
  later log line that prints it is not masked, nor is a secret typed
  inside a Lua command (8.4, 14.8).
- The console history (the last 20 commands per world) is in memory, and
  the log history is lost when the container is recreated at the next
  start (8.4, 8.6).
- The save reader skips six bytes of the 2.x header whose meaning is
  unknown; a save that differs there is refused, not misread (9.9).
- The stop countdown's player list is a snapshot from its start, and the
  countdown uses the browser's clock, so a phone with a wrong clock shows
  a wrong time left (7.6). (not rechecked)
- Restart anyway uses the default countdown, with no field to change it
  (7.8). (not rechecked)
- The crash-loop restore offers the newest "Before start anyway"
  snapshot whatever its age; the age is on the button (8.9).
- The step list has no "Step N of M" line, and finished steps are not
  collapsed, because the list is redrawn live (7.9).
- The world name in the status strip and on the Server page does not
  update live after a switch until the page reloads; the state beside it
  does (7.9).
- Crash naming: the game container has no memory limit, so a host-wide
  OOM kill shows as unknown, as does an OOM kill Docker restarts before the
  monitor sees it. A crash whose reason reaches the log more than two polls
  late is sent as unknown. 1.1 gives no reason for a missing dependency
  (8.7). A run that dies of a reason the crash catalogue does not know
  reports an earlier run's failed load. A crash loop that Docker keeps
  refusing to stop shows as crashed, not crash-looping (8.9).
- Docker events are read from startup; after changing `EVENTS`, restart
  Foreman. The polling fallback can still miss an out-of-memory kill under
  heavy load (8.7).
- A save that fails without any log line waits the 2-minute timeout (7.6).
- A crash in the microseconds between a stop's catch-up and its plan takes
  the plain-stop path; a stale monitor look applied after the catch-up can
  wind the run's start time back until the next poll (7.6).
- Webhook events that happen while Foreman is down are not sent, by
  design. A `docker restart` outside Foreman sends a start with no stop.
  "address already in use" is not named port-in-use. A hanging target
  loses its own events once its queue of 20 is full. Docker's log times
  are compared with Foreman's clock, so a remote Docker with a fast clock
  could repeat a join or leave (8.10, 8.12).
- A scheduled restart that fails sends no webhook and counts no telemetry
  outcome; an admin's cancel or a missed restart sends none either. There
  is no "restarted on schedule" Done message (7.12, 8.10).
- Not built: signed webhook bodies, days of the week or "skip tonight" for
  the schedule, and undelivered events kept across a restart (8.10, 7.12).
- Schedule and webhook saves are audited after the change, and a failed
  audit is only logged (12.9).
- Chat: each Chat tab opens a second live connection, so three Chat tabs
  use all six HTTP/1.1 connections to one host; a mod's `print()` can fake
  a `[CHAT]` line; text typed while a chat answer is in flight can be lost
  (8.5).
- Players: offline rows of the Players panel offer no ban or admin action.
  Without script the players panel does not refresh while a read runs, and
  the Overview's panel polls every 5 seconds instead of following the live
  stream. There is no time limit on a re-attached game's replayed log
  catching up (8.1, 8.2, 8.14).
- Tracked play time moves only when the game answers `/time`, so up to
  the last minute of a run can be lost when it quits, and a failed `/time`
  keeps the last ticks shown (8.15, 24.7).
- The 2.x `auto_pause_when_players_connect` pause cannot be seen without
  Lua, and an admin's pause with players online reads UPS 0 and paused 0
  (24.7). A re-attached container reads `auto_pause` from the settings
  file, so an edit made since its launch is taken as the run's.
- New worlds are Hidden from their first start, because Generate and
  Import write a full `server-settings.json` (11.1).
- `allow_commands` is written as `true`, `false` or `"admins-only"`; the
  real-game check covers only the last (11.1).
- At startup, an orphan stopped game container whose world folder is gone
  logs a warning that it cannot read the world's settings (7.1).
- Foreman starts with the compose file's placeholder `FOREMAN_SECRET_KEY`
  instead of refusing it (#1367). OPERATOR.md and the README say to
  replace it first (3.2).

### Generate and the map preview

- Leftover preview containers and work folders after a crash are removed
  at the next preview, not at startup (5.6).
- Exchange strings get structural range checks only, not the game's
  numeric bounds, so the game can still refuse a string at create. The
  settings rules check `map-gen-settings.json` and `map-settings.json` only
  for non-negative numbers, and `water` and `terrain_segmentation` on 1.1
  only (5.6, 11.5).
- Map data for the whole 2.1 line is read from 2.1.24, though
  `map-settings.json` differs between 2.1 patches; 2.1.13 to 2.1.17 have no
  tested layout, so their Enemy and Advanced settings are not offered
  (5.6).
- Map strings are proven byte for byte only on 1.1.110, 2.0.77, 2.1.23
  and 2.1.24; another patch is accepted only if the result decodes in full
  and its fields match. The string read from a save is the map as created,
  not later script changes (5.6, 5.12).
- A fresh-map clone of a world that has already started has lost its
  preset, so it uses default settings unless the source has
  `map-gen-settings.json` (5.7).
- A preset's map-settings (evolution, pollution) are not carried into
  Custom, and choosing another preset after editing in Custom replaces
  those edits (5.6).
- A refused preview for a missing image has no download button, because
  the download belongs to a world (5.6).
- On a stopped world, if a confirmation changes two files and the second
  write fails, the page does not say the first was saved; the snapshot
  was taken first (11.3).
- With two Generate tabs open, each one's preview replaces the other's
  (5.6). A preset chosen during the sub-second settings redraw is lost.
- Exchange strings get no achievement warnings, and whether the game
  really disables achievements is decided in its client and untested
  (5.6).
- Territories are offered up to 3072 tiles, because 4096 runs out of
  memory, and territory labels crowd in the 320 px thumbnail (5.6).
- Nauvis at 600% resource settings runs out of memory on 2.x and fails
  safe with the out-of-memory message (5.6).
- Resource amounts cover the picture only, and no mods' resources in the
  fast preview. Alignment on Fulgora and Aquilo is not checked. Fluid
  pools a mod places with no resource control are not counted, nor rocks
  that give items. A control named only in a noise expression's local
  expressions is not seen. Tile resources such as Vesta's are not counted
  (the page says so). The summary's patch count includes spots (5.6,
  17.15).
- When the resource count leaves fluid spots out to stay within its
  limits, it records how many, but the page does not say so (5.6).
- The large view's settings column has Resources and Terrain only, and
  Previous and Next end a preparation (5.6).
- `set_new_map` covers the preset, the seed and the planet controls only
  (21.7).
- Modded resources have no map colour; they are listed and counted under
  their own names. Real-game pictures need script, are dropped lazily and
  are lost on a restart (5.6).
- Continue after Skip decides step 4 from the audit log, so if audit
  pruning removes the `new-map` entry, Continue shows step 3 again (5.6).
- The no-script `?wait=1` link is a GET that can start a run, as `/form`
  can (17.19).
- Generate's step 1 token is forgotten on a Foreman restart, so a resend
  then meets "Another world already has this name" (5.6).
- Star map: moons and modded places that are not planets show the mod's
  label in English or the raw name; 2.1's route `shape` overrides are not
  read; it shows the mod set's map, not what a save has discovered; "One
  planet", 1.1 and a world whose planets could not be read show none
  (5.6, 17.20).

### Mods

- A confirmed drop on a stopped world is not remembered for the next
  Start, so that Start is refused until the admin starts anyway. A drop
  that is not a mod problem, such as a Space Age mismatch, is not passable
  (7.4).
- A sync plan accepts one uploaded zip, and the sync after an import is
  offered only when the pre-start check finds a save mod missing or off
  (9.8).
- Removing the stored factorio.com account asks no confirmation, and the
  token is not checked against factorio.com when saved (9.11).
- A disabled mod is not updated by "update all", "update all" has no
  per-mod version lists, and folder mods are not checked for availability
  (9.3).
- A game version update and the restart after a mod change do not ask the
  portal (9.3). No fix is offered for a conflict from a mod with no
  release, Space Age off, or a mod not on the portal.
- The snapshot step reads "done" when a run's snapshot is reused (9.13).
- Flagged mod rows are not sorted first; the flags arrive after the page
  loads (9.3).
- There is no Change version when the mod portal cannot be reached (9.3).
- A pasted name in the wrong case falls back to the name as pasted (9.2).
- A zip-uploaded mod made for another Factorio version gets no warning in
  the plan and is refused only at start (9.5, #1365). It fails safe.
- On a failed mod change the crash box offers Restore "Before mod change",
  while a successful one offers "Undo this mod change": the same action in
  different words (6.5, 8.7).
- A misfit's deeper dependencies are not checked until it is ticked (9.2).
- Favorites: a favorite's pinned versions live only in the review page's
  address; uploaded zips are kept as portal mods; `mod-settings.dat` is
  carried as it is, with any token a mod keeps there and the map seed;
  removing a mod on the review page does not remove it from the saved
  picks; drafts live in memory for two hours; a favorite on an unsupported
  game version blocks the review install; making and deleting a favorite
  are not audited (5.12, 9.4).
- The mod settings page sorts two mods that require each other both as
  dependencies (9.6).
- Mod icons: layered or tinted icons show the object's name; folder mods
  and 1.1 worlds get none; a mod with a space in its name is not in the
  control mod's load-after list; the browser may show an old icon for up
  to 5 minutes; a refused icon file is read again on each request. Wiki
  icons follow the prototype name only (5.6, 14.10).
- Object names in rich text are prototype names made readable, not
  localised (5.6).
- The public mods page serves only a running world (9.16).

### The factory map

- A failed map drawing is tried again once after a Foreman restart (5.16).
- Surfaces past the helper mod's 360 MiB chart cap are left out, with no
  note on the page (5.16).
- The map pans only by arrow keys, drag or tap; a screen reader's browse
  mode keeps the arrow keys (5.16).
- The layer swatch colours are written twice, in
  `internal/factorymap/categories.go` and `static/factorymap.css` (5.16).
- Map runs skip the after-run check of the mods the game loaded; a wrong
  mod set can only draw a slightly different picture (5.16).

### Sign-in, users and audit

- The sign-in limiter's tables hold at most 10,000 entries each and evict
  the oldest, and the limiter resets when Foreman restarts (12.11).
- Anyone who can reach the sign-in page can keep a known username locked
  out by failing on purpose (12.11).
- Signing out a header user ends nothing; the proxy decides (12.5, 12.8).
- A header user is linked to OIDC by name on first sign-in; until then,
  anyone in the group who can rename themselves at the provider could take
  the account. OPERATOR.md tells operators to turn off self-service
  renaming (12.7).
- Two tabs that start single sign-on at once overwrite each other's
  binding cookie; the first fails safe (12.7).
- No sign-out at the provider, userinfo call, token refresh or
  per-provider claim settings (12.7).
- The audit log has no CSV export, and its action menu is sorted by
  recorded name, not by the translated words (12.9).
- No user rename, role, password reset in the UI or block list; users are
  not in MCP. `reset-password` reads standard input as is, so a terminal
  shows what is typed; OPERATOR.md shows the `< file` form (12.3, 12.12).
- A form post with neither an Origin nor a Sec-Fetch-Site header is
  accepted, by design of Go's cross-origin protection (14.7).

### MCP, REST API and metrics

- A token-expiring reminder is best effort: a full queue or a shutdown
  can drop one, and it is not retried (8.12).
- The MCP snapshot cap can overshoot by one or two when calls race (21.5).
- A request whose token check finishes just before a revoke commits may
  still run (12.10).
- With no viewer role, the "All tokens" list and the MCP switch show to
  every user (12.1).
- The world-delete audit entry is written before a delete that may still
  fail; its detail says "requested" (21.8).
- `server_status` does not show detached work past 50 seconds (clone,
  world delete, bulk snapshot delete) (21.4).
- `change_mod_settings` and the UI share one snapshot label (21.7).
- The two-step confirm guards against mistakes, not a steered client
  (14.19). Confirm codes are lost on a restart (21.8).
- Some tools are web only: the raw settings editor, "update anyway" and
  "start anyway", mod zip upload, the plan's picks panel, favorite import
  and export, and map preview pictures (21.7).
- The REST switch's badge reuses the MCP badge's classes `state--mcp-on`
  and `state--mcp-off` (23.8).
- The OpenAPI document has no `servers` entry, so a client generated from
  it under a path prefix needs its base address set by hand, and the
  linter's `info.license` warning is not addressed (23.10).
- Restore, rollback and update counting is complete only for refusals
  returned before an operation or through `refused` and `checkFailed`; a
  tool fault that goes through neither `mcpFail` nor `mcpWorldFail` counts
  as refused, not error (24.6).

### The VPN sidecar

- The live acceptance is not done (#1350): no live Tailscale test has run
  and no client has played through the sidecar, and reboot and
  Docker-restart recovery is unmeasured. OPERATOR section 16 is to be
  corrected to the measured behaviour afterwards (4.13).
- There is no sidecar watcher or automatic recovery, by design: after the
  sidecar is restarted or replaced, a running game shows Running with no
  RCON until the operator force-stops and starts it (4.13).
- The RCON check is a point in time; Docker cannot rule out a swap between
  the check and the login (14.16).
- A stopped or missing sidecar when Foreman starts keeps trusted-header
  sign-in refused until it runs; local sign-in still works (4.13, 12.5).
- VPN interface ranges are not visible through Docker, and the LAN
  warning is evidence from inspection, not proof of reachability (4.13).
- The sidecar and its namespace peers are trusted; Foreman has no peer
  scanner or VPN firewall manager (14.16).

### Interface, accessibility and languages

- Translations are AI-made and reviewed by a second AI pass, not by
  native speakers, nor are the glossary and address rules (22.6).
- The countdown warning sent into the game chat stays English on purpose,
  and Docker's own state words stay English inside the shared-network
  refusal (22.3).
- Behind a proxy that rewrites the Host header, the language menu after a
  form post falls back to home (22.2).
- The theme buttons' names show only to screen readers and as hover text
  (17.3).
- Spain's flag is 81 KB; it loads lazily (22.2).
- At 320 px the Russian word beside the logo breaks inside the word, and
  between 40 and 50rem in German the header wraps to a second row (17.2, 22.7).
- Four breadcrumbs end on a link rather than on the page shown, and the
  Server page has no breadcrumb (17.18).
- Done messages with Undo or Next stay in the page, because a toast has no
  action slot. A reload after a toast's parameters are dropped loses its
  one-time offers, a no-JS settings result shows no toast, and a toast
  under a still pointer does not pause until the pointer moves (17.9, 17.21).
- A Mods, update or player-action result can still lose its toast if the
  action ends within milliseconds (17.21).
- A running switch and a screen reader: the announcement and the focused
  Done message may both be heard (17.1).
- A world page does not update live during an image download; its note
  says to reload (16.3).
- With a long plan, a pointer user cannot see Mod tools on a wide screen
  (9.13).
- When the mod review's columns flip on a wide screen, the version list's
  row jumps at once; on the two-column Server page, a player who joins
  above a players row in view moves the snapshots column (DESIGN "no
  moving controls").
- A browser without the Navigation API keeps the page busy after a
  stopped load, until a reload; a live redraw during the wait drops the
  busy ring from the redrawn button (17.24).
- An Unarchive refused on the worlds list draws the World page while the
  address stays `/worlds`, only when two people race (5.9, 17.24).
- General settings stays a full post, and links and cross-page forms
  still load whole pages (17.24, ADR 0041).

### Build, CI and tests

- The release workflow's publish and attest jobs ran for real only on
  `1.0.0-rc.1`, `1.0.0-rc.2` and `1.0.0`; the release-page job only on
  `1.0.0` (14.21).
- Host path discovery (3.5) and `make deploy` have no automated test
  against a real daemon; Gate B checked host path discovery by hand.
- `make test-game` binds host UDP 34197, so it cannot run beside a real
  Factorio server on the same host.
- Some real-game cases skip unless their inputs are set: a played save for
  the factory map and player lists (`FOREMAN_TEST_CHARTED_SAVE_2_0`,
  `_2_1`, `FOREMAN_TEST_PLAYERS_SAVE`) and the planet-mod sets
  (`FOREMAN_TEST_PLANET_MODS`, `_2_0`). No 2.0 planet-mod set exists, the
  2 GiB modded-planet limit and the mod settings run's 4 GiB were not
  measured with a heavy set, and the 120-second limit rests on a survey.
- No real-game test covers Generate, Clone or Settings through the
  browser, a start after `set_new_map`, or a start from a 1.1 world's
  step 3.
- The fake game differs from Docker: its restart delay stops at 3
  seconds, the `on-failure` policy is not modelled, it does not model
  `chown`, `LOAD_LATEST_SAVE=false`, `GENERATE_NEW_SAVE` or
  `UPDATE_MODS_ON_START`, it cannot crash with a mod's error, does not
  rewrite the save when stopped, supplies no game locale, and keeps its
  players setting per process.
- The fake game's crash loop in `undo_failed_mods_test.go` is armed by a
  timing-dependent goroutine, not a deterministic hook.
- Covered by Go tests only, with no e2e: the game network refusals, the
  header refusal for a peer in a game range, the crash box's mod name, low
  disk on the Server page, the newer-release and "No image yet" notices
  (also without an axe scan) and the filled version picker, the busy
  sign-in page, idle session expiry, and the `Content-Length` over-limit
  check.
- The rename scroll check is a `test.fixme`
  (`worlds-steady.spec.ts:122`), since a rename reloads the page at the
  top.
- The phone e2e projects do not emulate touch, except in the specs that
  turn it on.
- The slice file arguments are regular expressions to Playwright, so a
  later spec under a folder named `tests` or with `+` or `(` in its name
  could run twice or not at all.
- GitHub keeps blob reports only for a run's latest attempt, for 7 days,
  so `make e2e-times` needs separate green full runs.
- Code debt: `pageRestylesToFix` still allows 179 page restyles of shared
  parts (17.23); `.section-head` and `.group__head` are two shared title
  rows; the `form-foot` partial has no Back or second button;
  `preview.js` is 1,209 lines, past the 800-line split point; the
  dead-selector guard skips custom properties and `static/log.css`; the
  session sweeper lives in `internal/web`, not `internal/auth`; the plan
  bar's triangle does not flip for right-to-left text.

## Hand checks still owed

- NVDA and VoiceOver: the counting sentence and its failures read by the
  hidden live region; a focused Undo or Restore link when the Server
  page's control region redraws; the explicit table roles in Safari.
- A real game client: a banned player, and a player not on the whitelist
  while the switch is on, are refused; the log lines when an online player
  is kicked or banned; a client's `[CHAT]` line; joins and leaves each
  sending one webhook; `/players` with players listed; in-game `/promote`
  and `/ban` persisting; a scheduled restart waiting while a player is
  online; a pasted map string in the game client.
- The live VPN acceptance on a separate test stack (#1350).
- The Unraid template against a published image.
- A native-speaker check of the translations, starting with the five
  named in the record: French and Spanish whitelist enforcement, Czech
  Undo, Chinese Jump to section and Polish More actions, and the eight
  sidecar refusals.
