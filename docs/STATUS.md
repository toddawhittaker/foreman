# Status

**Released: Foreman 1.0.0, 2026-12-05.** Tag `v1.0.0` at `50e03f5b`,
image `ghcr.io/toddawhittaker/foreman:1.0.0`, index digest
`sha256:9862cb34d5b1e2444985efc871d17b183090274636a2ac9476186813df5d6842`
(`linux/amd64` and `linux/arm64`). Its attestation verifies against
`refs/tags/v1.0.0`.

This file is the current state: what is released, the known limits, the
accepted open gaps and the hand checks still owed. Wanted work lives in
GitHub issues. The spec-leftovers batch (2026-12-06) fixed most of the
old gap lists' issues (#1365, #1367 and #1370 to #1411). The post-release
batch (2026-12-06) fixed #1393, #1421 and #1425 and most of #1394, #1409
and #1410. The cleanup 2 batch (2026-12-06) fixed #1394, #1405, #1436,
#1437 and #1438, and moved `foreman.db` to schema 17. The overnight batch
(2026-12-07) fixed #1409, moved 164 of the 179 page restyles (#1410), and
fixed the defects a code audit found. The last-seven batch (2026-12-07)
fixed #1410, #1456, #1457, #1458, #1462, #1463 and #1467, and the defects
its reviews found. No issue is open.
Each epic's fold keeps it current: it adds the gaps and
limits the epic leaves, removes the ones it fixed, and updates the header
and the gates (docs/WORKFLOW.md, "Epic plans"). The history of what each epic delivered lives in git, the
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
- The Unraid template has not been run against a published image.
- 4.13, 14.16: the VPN sidecar is untried against a live VPN, and I don't
  plan that check.

## Open gaps

Grouped by area. Each is an accepted edge case or limit that fails safe
and is worth knowing when working on that area or running Foreman. Wanted
work is in GitHub issues, not here.

### Worlds and snapshots

- A session that expires during a long upload, download, import or
  restore does not stop it (14.6).
- An upload's idle limit is 60 seconds without progress, not a minimum
  speed, so one session trickling two uploads holds both upload places
  and their promised bytes until the connections close (14.6, 6.11).
- Snapshot hashes are checked before a restore stages files, not while
  linking, and a reused hash (same inode, size and time) can be fooled by
  a deliberate same-size rewrite with the time set back (6.5, 6.7).
- Skipped unreadable snapshot folders, and retention or cleanup failures
  after a success, are reported only in the log (6.6).
- Snapshot and restore are refused while Docker cannot be reached,
  because Foreman cannot tell whether the game runs (6.10).
- A file held only by snapshots of two different worlds counts toward
  neither world's figure, so the Worlds list can add up to less than the
  Snapshots tab total (5.4, 6.12).
- A world made from an uploaded save shows the upload time as "Last
  played" until it is first played (5.4).
- A world file export writes its audit entry before streaming starts, and
  a download that fails after its first byte can only break the
  connection (5.13).
- Leftover `.tidy.zip` files that fit no mapping for the current slot
  count make every start skip the autosave tidy and log why; fix the
  files by hand or restore the snapshot. The mapping is exact only in the
  cases 11.6 names under "Accuracy".
- The retry mark for a failed reset of the chosen save lives in memory, so
  a Foreman restart in between loses it (7.11).
- A settings file write can race a container that Docker restarts in the
  same moment; the snapshot comes first (11.3).
- The delete page's "action in flight" refusal is not atomic with
  starting an action (5.10).
- Without script, a snapshot selection is still posted by name, so it
  stops at about 1,500 snapshots (6.12).
- A save delete is refused while Docker cannot be reached, because
  Foreman cannot tell which save the game loaded (5.11).

### Game versions

- The "Update anyway" fingerprint leaves out the target version, and the
  start-anyway fingerprint leaves out the save name (10.4, 7.4).
- Only the latest patch of each line is pinned, so no real-game test
  covers updates within a line, the 2.1.9 map-settings layout, or mods
  that break across a line (10.3).
- The arm64 game image is experimental upstream, and the real-game tests
  run on amd64 only (3.1).

### Server control and live operations

- A scheduled restart can be skipped only from the Server page and the
  schedule page; MCP and the REST API have no skip tool (7.12).

- The check that nothing else shares the game network runs at start only
  (4.4, 12.6).
- A runtime that creates neither `/.dockerenv` nor `/run/.containerenv`,
  used with a `unix://` socket, gives Foreman no sign that it runs in a
  container, so the network checks do not run (4.4).
- Foreman cannot see a socket proxy that also publishes a host port;
  OPERATOR.md says never to publish it (3.2, 14.2).
- A `DOCKER_HOST` that cannot be resolved refuses only its port until it
  first resolves, and a Docker daemon on another address is not refused
  (8.11).
- With Foreman outside a container, a new game's range is recorded only
  after its container starts, so for that moment the trusted-header range
  guard does not cover it (12.6).
- The game port, 34197, is fixed (4.4, 5.3).
- A game password set through the console is masked by pattern only; a
  later log line that prints it, or a secret typed inside a Lua command,
  is not masked (8.4, 14.8).
- The console history (the last 20 commands per world) is in memory, and
  the log history is lost when the container is recreated at the next
  start (8.4, 8.6).
- The crash-loop restore offers the newest "Before start anyway" snapshot
  whatever its age; the age is on the button (8.9).
- Crash naming: with no memory limit on the game container, a host-wide
  OOM kill, or one Docker restarts before the monitor sees it, shows as
  unknown, as does a reason that reaches the log more than two polls late.
  1.1 gives no reason for a missing dependency. A crash loop that Docker
  keeps refusing to stop shows as crashed (8.7, 8.9).
- Docker events are read from startup; after changing `EVENTS`, restart
  Foreman. The polling fallback can miss an OOM kill under heavy load
  (8.7).
- A save that fails without any log line waits the 2-minute timeout (7.6).
- The notifications page shows an "added" or "saved" Done message for a
  crafted link whenever a matching webhook is listed, and can drop the
  "deleted" message after two deletes from two tabs; it never shows one
  for a change that did not happen (8.10).
- Webhooks: events while Foreman is down are not sent, by design; a
  `docker restart` outside Foreman sends a start with no stop; a hanging
  target loses its own events once its queue of 20 is full; a remote
  Docker with a fast clock could repeat a join or leave (8.10, 8.12).
- Schedule and webhook saves are audited after the change, and a failed
  audit is only logged (12.9).
- Chat: each Chat tab opens a second live connection, so three Chat tabs
  use all six HTTP/1.1 connections to one host, and a mod's `print()` can
  fake a `[CHAT]` line (8.5).
- Players: without script the panel does not refresh while a read runs;
  the Overview's panel polls every 5 seconds; a re-attached game's
  replayed log has no time limit (8.1, 8.2, 8.14).
- Tracked play time moves only when the game answers `/time`, so up to
  the last minute of a run can be lost (8.15, 24.7).
- The 2.x `auto_pause_when_players_connect` pause cannot be seen without
  Lua, and an admin's pause with players online reads UPS 0 and paused 0.
  A re-attached container reads `auto_pause` from the settings file
  (24.7).
- New worlds are Hidden from their first start, because Generate and
  Import write a full `server-settings.json` (11.1).
- A row of a player who is not online offers no Kick or whitelist change
  (8.14).

### Generate and the map preview

- Leftover preview containers and work folders after a crash are removed
  at the next preview, not at startup (5.6).
- Exchange strings and the settings rules get structural checks only, not
  the game's numeric bounds, so the game can still refuse a map at create
  (5.6, 11.5).
- Map data for the whole 2.1 line is read from 2.1.24; 2.1.13 to 2.1.17
  have no tested layout, so their Enemy and Advanced settings are not
  offered (5.6).
- A map string read from a save is the map as created, not later script
  changes (5.12).
- A fresh-map clone of a world that has already started has lost its
  preset, so it uses default settings unless the source has
  `map-gen-settings.json` (5.7).
- With two Generate tabs open, each one's preview replaces the other's
  (5.6).
- Exchange strings get no achievement warnings (5.6).
- Territories are offered up to 3072 tiles, because 4096 runs out of
  memory, and Nauvis at 600% resource settings runs out of memory on 2.x;
  both fail safe (5.6).
- Resource amounts cover the picture only, with no mods' resources in the
  fast preview; some modded fluids, rocks, local noise controls and tile
  resources are not counted (the page says so for tiles) (5.6, 17.15).
- The large view's settings column has Resources and Terrain only, and
  Previous and Next end a preparation (5.6).
- Modded resources have no map colour, and real-game pictures need
  script and are lost on a restart (5.6).
- A world whose step 4 was saved before the `saved` mark existed is
  Ready only through its audit log entry, so audit pruning can send its
  Continue back to step 3 (5.6).
- Generate's step 1 token is forgotten on a Foreman restart, so a resend
  then meets "Another world already has this name" (5.6).
- Star map: moons and modded places show the mod's label in English or
  the raw name, 2.1's route `shape` overrides are not read, and it shows
  the mod set's map, not what a save has discovered (5.6, 17.20).

### Mods

- A pinned mod version is saved with the world's pick, from a favorite or
  the review page. A pin that stops fitting after the world moves to
  another game line shows as a conflict until "newest" is chosen. A pin
  chosen in another tab while a change runs is cleared when that change
  sets the mod's release; the review then offers "newest" (9.14).
- A sync plan accepts one uploaded zip, and the sync after an import is
  offered only when the pre-start check finds a save mod missing or off
  (9.8).
- "Update all" skips disabled mods and has no per-mod version lists, and
  folder mods are not checked for availability (9.3).
- A game version update and the restart after a mod change do not ask the
  portal, and no fix is offered for a conflict from a mod with no release,
  Space Age off, or a mod not on the portal (9.3).
- There is no Change version when the mod portal cannot be reached (9.3).
- A pasted name in the wrong case falls back to the name as pasted (9.2).
- A misfit's deeper dependencies are not checked until it is ticked (9.2).
- Favorites carry `mod-settings.dat` as it is, with any token a mod keeps
  there and the map seed; uploaded zips are kept as portal mods; drafts
  live in memory for two hours (5.12, 9.4).
- Mod icons: layered or tinted icons show the object's name, folder mods
  and 1.1 worlds get none, and the browser may show an old icon for up to
  5 minutes (5.6, 14.10).
- Object names in rich text are prototype names made readable, not
  localised (5.6).
- The public mods page serves only a running world (9.16).
- Over plain HTTP, a visitor without script who opens the review page
  from a bookmark, or presses a remove or fix link on it, gets the "Show
  the plan" button first, one press (14.7, 14.10).
- The Mods tab, its status and its search still answer a request another
  site sends: each costs one portal search or works out the panel's plan,
  and stores nothing (14.10).

### The factory map

- The helper lists at most 300 surfaces it left off, and stops scanning
  once the list is full, so the page's count then reads "at least" (5.16).
- A failed map drawing is tried again once after a Foreman restart (5.16).
- The map pans only by arrow keys, drag or tap; a screen reader's browse
  mode keeps the arrow keys (5.16).
- Map runs skip the after-run check of the mods the game loaded (5.16).

### Sign-in, users and audit

- The sign-in limiter's tables hold at most 10,000 entries each and evict
  the oldest, and the limiter resets when Foreman restarts (12.11).
- Anyone who can reach the sign-in page can keep a known username locked
  out by failing on purpose (12.11).
- Signing out a header user ends nothing; the proxy decides (12.5, 12.8).
- A header user is linked to OIDC by name on first sign-in; until then,
  anyone in the group who can rename themselves at the provider could take
  the account. OPERATOR.md says to turn off self-service renaming (12.7).
- Two tabs that start single sign-on at once overwrite each other's
  binding cookie; the first fails safe (12.7).
- A form post with neither an Origin nor a Sec-Fetch-Site header is
  accepted, by design of Go's cross-origin protection (14.7).
- A rename takes the new name's proxy and single sign-on identity, so
  renaming a user into a name another person uses at the proxy hands them
  the account (12.12).
- A proxy or single sign-on name that differs from an existing user's
  only in case, of any letter, or in Unicode form signs in as that user,
  never as a lookalike account. A letter folds only to letters on its own
  side of ASCII, so "ſam" is not "sam". A database from before names were
  folded can hold two users whose names fold together; a name matching
  neither exactly then signs in as neither until an admin renames one
  (12.12).
- Signing in after a block lands mid sign-in says the password is wrong,
  not that the account is blocked; no session starts (12.12).
- With a sign-in proxy on a sibling subdomain, the redirect back after an
  expired session can land on a mod settings page's "refused" page, since
  the browser marks it same-site; its link recovers in one press (14.7).

### MCP, REST API and metrics

- A token-expiring reminder is best effort and not retried (8.12).
- The MCP snapshot cap can overshoot by one or two when calls race (21.5).
- A request whose token check finishes just before a revoke commits may
  still run (12.10).
- The world-delete audit entry is written before a delete that may still
  fail; its detail says "requested" (21.8).
- The two-step confirm guards against mistakes, not a steered client
  (14.19). Confirm codes are lost on a restart (21.8).
- Some tools are web only: the raw settings editor, "update anyway" and
  "start anyway", mod zip upload, the plan's picks panel, favorite import
  and export, map preview pictures, and deleting a save (21.7, 23).
- `get_new_map` does not report the `settings` values `set_new_map` takes,
  or list the map types (21.7).
- In `foreman_api_calls_total`, a bulk snapshot delete whose single
  deletes fault still counts as `ok` (its answer lists the failures), and
  an action that faults after `mcpWait` has run out counts as `ok`, since
  the call ended first (24.6).
- A restart, update, mod change, restore or switch whose start step an
  admin's stop ends counts as `failed` in the operation metrics, since it
  had already stopped the game, though a scheduled restart ended this way
  sends nothing and is not a failure (7.12, 24.6).

### The VPN sidecar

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

- No right-to-left language ships, so the chevrons' mirrored turns are
  checked in the CSS by a unit check, not in a browser (17.1).
- The countdown warning sent into the game chat stays English on purpose,
  and Docker's own state words stay English inside the shared-network
  refusal (22.3).
- Behind a proxy that rewrites the Host header, the language menu after a
  form post falls back to home (22.2).
- The theme buttons' names show only to screen readers and as hover text
  (17.3).
- Done messages with Undo or Next stay in the page, because a toast has no
  action slot; a reload after a toast's parameters are dropped loses its
  one-time offers, and a no-JS settings result shows no toast (17.9,
  17.21).
- During a running switch a screen reader may hear both the announcement
  and the focused Done message (17.1).
- A browser without the Navigation API keeps a plain post busy after a
  stopped load for 120 seconds, then says the change may still be running
  (DESIGN 7.1).
- The live stream's address names the players the page listed, so player
  names can reach a reverse proxy's access log (16.3).
- An Unarchive refused on the worlds list, when two people race, draws
  the World page while the address stays `/worlds` (5.9, 17.24).
- General settings stays a full post, and links and cross-page forms
  still load whole pages (17.24, ADR 0041).

### Build, CI and tests

- `make test-game` gives the game and web packages 75 minutes; the game
  package took 35 minutes on a busy host. A timed-out run's containers are
  removed, but its `.cache/test-game` folders stay. `TestRealGameCatalogue`
  (2.0.77 out of memory) and `TestRealGameMetrics` (1.1.110) each failed
  once under load and passed alone.
- Host path discovery (3.5) and `make deploy` have no automated test
  against a real daemon; Gate B checked host path discovery by hand.
- `make test-game` binds host UDP 34197, so it cannot run beside a real
  Factorio server on the same host.
- Some real-game cases skip unless their inputs are set: the played saves
  (`FOREMAN_TEST_CHARTED_SAVE_2_0`, `_2_1`, `FOREMAN_TEST_PLAYERS_SAVE`)
  and the planet-mod sets (`FOREMAN_TEST_PLANET_MODS`, `_2_0`).
- The fake game does not model Docker's restart policy past 3 seconds,
  `chown`, `LOAD_LATEST_SAVE=false`, `GENERATE_NEW_SAVE`,
  `UPDATE_MODS_ON_START`, a mod's crash, a rewrite of the save on stop, or
  a game locale.
- The phone e2e projects do not emulate touch, except in the specs that
  turn it on.
- GitHub keeps blob reports only for a run's latest attempt, for 7 days,
  so `make e2e-times` needs separate green full runs.

## Hand checks still owed

- The real-game factory map tests against the changed helper (5.16), and
  the whole `make test-game` run on the epic head.
- NVDA and VoiceOver: a quick in-place post may read "unavailable" then
  "available" as its button's busy state flips; the "Working" announcement
  and the busy tint on a link inside a sentence.
- NVDA and VoiceOver: the counting sentence and its failures read by the
  hidden live region; a focused Undo or Restore link when the Server
  page's control region redraws; the explicit table roles in Safari.
- A real game client: a banned player, and a player not on the whitelist
  while the switch is on, are refused; the log lines when an online player
  is kicked or banned; a client's `[CHAT]` line; joins and leaves each
  sending one webhook; `/players` with players listed; in-game `/promote`
  and `/ban` persisting; a scheduled restart waiting while a player is
  online; a pasted map string in the game client; ban, unban and admin
  on a player who is in the save but not online.
- The Unraid template against a published image.
- A native-speaker check of the translations, starting with the five
  named in the record: French and Spanish whitelist enforcement, Czech
  Undo, Chinese Jump to section and Polish More actions, the eight sidecar
  refusals, the reserved game network refusal (22.6) and the factory map's
  size-limit note.
