# Status

**Released: Foreman 1.0.0, 2026-12-05.** Tag `v1.0.0` at `50e03f5b`,
image `ghcr.io/toddawhittaker/foreman:1.0.0`, index digest
`sha256:9862cb34d5b1e2444985efc871d17b183090274636a2ac9476186813df5d6842`
(`linux/amd64` and `linux/arm64`). Its attestation verifies against
`refs/tags/v1.0.0`. Since then `main` has moved `foreman.db` to schema
17, so going back to 1.0.0 after an upgrade means restoring a backup.
One GitHub issue is open: #1526 (8.7, 8.8).

This file holds only the current state. Wanted work lives in GitHub
issues and history in git; each fold updates these lists in place
(docs/WORKFLOW.md, "Epic plans"). Numbers in parentheses are SPEC
sections.

## Gates

- **Gate A (SPEC 19.1)** passed on 2026-11-05.
- **Gate B (SPEC 19.2)** passed on `1.0.0-rc.1` on 2026-12-05: a clean
  amd64 host, following only OPERATOR.md from an anonymous pull, reached a
  running Space Age 2.1.25 server with three portal mods in 7 minutes 54
  seconds.
- **Gate C (SPEC 19.3)** passed on `1.0.0-rc.2` on 2026-12-05, the commit
  `1.0.0` was built from: 62.61 MiB idle memory on a fresh container
  (16.2), a 13.6 MB amd64 and 12.5 MB arm64 compressed image (16.1), and a
  mod that crashed the game on load undone in 2 clicks.

## Known limits in 1.0.0

Each fails safe or is a risk the spec already accepts.

- The RCON password is in the game's process arguments (4.5; OPERATOR.md
  section 4 covers hiding them).
- `mod-list.json` is mode 0646 while the game runs, re-checked each start
  (3.6). The game can write its world's hard-linked mod zips, folder mod
  copies reserve no disk, and a 1 GB mod download can fill a nearly full
  disk between space checks (6.8, 6.11).
- A crash that Docker restarts inside one stream reconnect gap is never
  read out on the Server page. The crash-loop mark lives only in memory
  and Stop cannot clear it, so after a Foreman restart Undo needs a Start
  (8.7, 8.9).
- A restore whose start check refuses is headed "The restore failed",
  though the files were restored, and a bulk Restore asks for no typed
  confirmation (6.5, 17.5).
- Some pre-start edges refuse rather than offer a fix (7.4, 9.3).
- The 2.1.13 to 2.1.17 save layouts are untested (5.6, 11).
- Group membership is checked only at sign-in (12.7).
- Not caught: a staged world file's uploader (5.14), a hand edit of
  `world.json` mid-rename or of a snapshot sequence number (5.1, 6.7), and
  a fault reading an upload limit, which falls back to the default (14.6).
- A non-ASCII public host is refused, not converted (3.2).
- After a burst of requests, idle memory settles near 85 MiB (16.2).
- An rc build never shows its own final release as newer (14.10).
- The Done box after a mod change on an Unfinished active world lacks
  "Next: Map settings" (17.9), and stacked phone tables read each label
  twice to a screen reader (17.12).
- The VPN sidecar is untried against a live VPN, and I don't plan that
  check (4.13, 14.16).

## Open gaps

Accepted edge cases that fail safe, worth knowing when running Foreman
or working on an area.

### Worlds and snapshots

- An expired session does not stop a long upload, download, import or
  restore. The upload idle limit is 60 seconds without progress, so two
  trickling uploads can hold both upload places (14.6, 6.11).
- Snapshot hashes are checked before a restore stages files, not while
  linking; a same-size rewrite with the time set back can fool one (6.5).
- Skipped unreadable snapshot folders, and retention or cleanup failures
  after a success, show only in the log (6.6).
- A file shared by snapshots of two worlds counts toward neither world's
  size, so the Worlds list can total less than the Snapshots tab (6.12).
- Leftover `.tidy.zip` files that fit no autosave slot mapping make every
  start skip the tidy, until fixed by hand or by a restore (11.6).
- The chosen-save reset retry mark, the console history and Generate's
  step 1 token live in memory and are lost on a restart (7.11, 8.4, 5.6).
- A settings file write can race a Docker restart of the container, after
  its snapshot (11.3); the delete page's "action in flight" refusal is not
  atomic with starting an action (5.10).

### Game versions

- The "Update anyway" fingerprint leaves out the target version, and the
  "Start anyway" one leaves out the save name (10.4, 7.4).
- The real-game tests pin only the latest patch of each line and run on
  amd64 only, so none covers updates within a line, the 2.1.9 map-settings
  layout, mods that break across a line, or the arm64 game image, which is
  experimental upstream (10.3, 3.1).

### Server control and live operations

- MCP and the REST API cannot skip a scheduled restart (7.12).
- The game port, 34197, is fixed (4.4, 5.3). The check that nothing else
  shares the game network runs only at start (4.4, 12.6). It does not run
  under a runtime without `/.dockerenv` or `/run/.containerenv` on a
  `unix://` socket (4.4).
- Foreman cannot see a socket proxy that also publishes a host port (3.2,
  14.2; OPERATOR.md says never to publish it).
- An unresolvable `DOCKER_HOST` refuses only its port until it resolves,
  and a daemon on another address is not refused (8.11).
- With Foreman outside a container, the trusted-header guard covers a new
  game's network range only once its container starts (12.6).
- A console-set game password is masked by pattern only, so a later log
  line that prints it, or a secret inside Lua, is shown (8.4, 14.8).
- A crash's reason shows as unknown without a game memory limit, after a
  host-wide out-of-memory kill or a fast Docker restart, or when logged
  late; the polling fallback can miss an out-of-memory kill. A change to
  `EVENTS` needs a Foreman restart (8.7).
- A failed server start or crash and a failed one-off game run (map
  preview, resources, territories, chart, planets, mod settings) name the
  mod Factorio reported, or show "Factorio said: <line>" (8.7, 8.17). A
  clash between mods is `mod-conflict`. Limits: a mod can print lines that
  look like the game's error, so the page can name another installed mod;
  the removal error never names the mod that needs the removed prototype;
  the Server page puts "Factorio said" before the cause sentence and the
  one-off runs put it after; a failed start names no mod in its own
  sentence (it has no mod list; the game's line beside it names the mod),
  while a crash on a running server does; and the `mod-error` and
  `save-unreadable` patterns are still unanchored, so a chat line can set
  those reasons (#1526, 8.8).
- Webhooks skip events while Foreman is down, a `docker restart` outside
  Foreman sends a start with no stop, and a hanging target loses events
  past a queue of 20 (8.10, 8.12).
- Schedule and webhook saves are audited after the change; a failed audit
  is only logged (12.9).
- The log history is lost when the container is recreated (8.6). Each Chat
  tab holds its own live connection, so three of them use all six HTTP/1.1
  connections to a host; a mod's `print()` can fake a chat line (8.5).
- The 2.x player-connect auto-pause cannot be seen without Lua (24.7).
- New worlds are Hidden from their first start, because Generate and
  Import write a full `server-settings.json` (11.1).

### Generate and the map preview

- Exchange strings and settings get structural checks only, so the game
  can still refuse a map at create (5.6, 11.5).
- Map data for all of 2.1 is read from 2.1.24, and 2.1.13 to 2.1.17 get no
  Enemy or Advanced settings (5.6).
- A fresh-map clone of a started world uses default settings unless the
  source has `map-gen-settings.json` (5.7).
- Territories stop at 3072 tiles and Nauvis at 600% resources fails on
  2.x, both for lack of memory (5.6).
- Resource amounts cover only the pictured area and miss some modded
  resources, fluids, rocks and tiles; modded resources have no map colour
  (5.6).
- A world whose step 4 predates the `saved` mark is Ready only through its
  audit entry, so audit pruning can send it back to step 3 (5.6).
- The star map shows the mod set's map, not what a save discovered, and
  ignores 2.1's route `shape` overrides (5.6, 17.20).

### Mods

- A pin that stops fitting after a game line change shows as a conflict
  until "newest" is chosen (9.14).
- A sync plan takes one uploaded zip, and an import offers a sync only
  when a save's mod is missing or off (9.8).
- "Update all" skips disabled mods, folder mods are not checked for
  availability, and Change version needs the portal (9.3).
- A game update and the restart after a mod change do not ask the portal,
  and conflicts from a mod with no release, Space Age off, or a non-portal
  mod get no fix (9.3).
- Favorites carry `mod-settings.dat` as is, with any token a mod keeps
  there, and the map seed (5.12, 9.4).
- The public mods page serves only a running world (9.16).
- Over plain HTTP, a visitor without script who opens the mods review
  page from a bookmark, or presses a remove or fix link on it, gets the
  "Show the plan" button first, one press (14.7, 14.10).
- The Mods tab, status and search answer cross-site requests, each costing
  one portal search or the panel's plan worked out once, and storing
  nothing (14.10).

### The factory map

- The helper lists at most 300 left-off surfaces, a failed drawing is
  retried only once after a restart, and map runs skip the after-run check
  of the loaded mods (5.16).

### Sign-in, users and audit

- The sign-in limiter holds 10,000 entries per table and resets on
  restart, and anyone who reaches the sign-in page can keep a known
  username locked out (12.11).
- Signing out a header user ends nothing; the proxy decides (12.5, 12.8).
  A header user is linked to OIDC by name on first sign-in, so someone in
  the group who can rename themselves at the provider could take it first
  (12.7; OPERATOR.md says to turn off self-service renaming).
- A form post with neither Origin nor Sec-Fetch-Site is accepted, as Go's
  cross-origin protection does (14.7).
- Renaming a user to a name someone else uses at the proxy or single
  sign-on hands them the account. Those names match regardless of letter
  case or Unicode form; an old database with two users whose names fold
  together signs in neither on an inexact match until one is renamed
  (12.12).
- With a sign-in proxy on a sibling subdomain, the redirect back after an
  expired session can land on a mod settings page's "refused" page,
  because the browser marks it same-site; one press of its link recovers
  (14.7).

### MCP, REST API and metrics

- A request whose token check just beats a revoke may still run (12.10).
- The world-delete audit entry is written first and says "requested", and
  confirm codes guard against mistakes, not a steered client, and are lost
  on a restart (21.8, 14.19).
- Web only: the raw settings editor, "Update anyway", "Start anyway", mod
  zip upload, the picks panel, favorite import and export, map preview
  pictures, and save delete. `get_new_map` does not report the `settings`
  values `set_new_map` takes (21.7, 23).
- `foreman_api_calls_total` counts as `ok` a bulk delete with faulted
  items and an action that faults after `mcpWait` ran out, and an
  operation whose start an admin's Stop ends counts as `failed` (24.6).

### The VPN sidecar

- After the sidecar is restarted or replaced, a running game has no RCON
  until force-stopped and started; there is no watcher, by design (4.13).
- A sidecar not running when Foreman starts keeps trusted-header sign-in
  refused until it runs; local sign-in still works (4.13, 12.5).
- The RCON check is a point in time, the LAN warning is evidence rather
  than proof, and the sidecar and its namespace peers are trusted (14.16,
  4.13).

### Interface, accessibility and languages

- The in-game countdown warning, Docker's state words, and labels of
  moons, modded places and rich-text objects stay English or raw names
  (22.3, 5.6, 17.20).
- Behind a proxy that rewrites Host, the language menu after a form post
  falls back to home (22.2).
- Without the Navigation API, a stopped plain post stays busy for 120
  seconds, then says it may still be running (DESIGN 7.1).
- The live stream's address carries player names, which can reach a
  reverse proxy's access log (16.3).

### Build, CI and tests

- Host path discovery (3.5) and `make deploy` have no automated test
  against a real daemon.
- The fake game does not model Docker's restart policy past 3 seconds,
  `chown`, `LOAD_LATEST_SAVE=false`, `GENERATE_NEW_SAVE`,
  `UPDATE_MODS_ON_START`, a save rewrite on stop, or locale.

## Hand checks still owed

- Before the next release, the full `make test-game` with the played saves
  set, for the factory map helper changed since 1.0.0 (5.16).
- NVDA and VoiceOver: a quick in-place post's busy state flipping, and the
  "Working" announcement and busy tint on an in-sentence link.
- NVDA and VoiceOver: the counting sentence's live region, a focused Undo
  or Restore link when the Server page redraws, and table roles in Safari.
- A real game client: ban and whitelist refusals, kick and ban log lines,
  `[CHAT]` lines, one webhook per join and leave, `/players`, in-game
  `/promote` and `/ban` persisting, a scheduled restart waiting for a
  player, a pasted map string, and ban, unban and admin on an offline
  player in the save.
- The Unraid template against a published image.
- A native-speaker check of the translations: French and Spanish
  whitelist enforcement, Czech Undo, Chinese Jump to section, Polish More
  actions, the sidecar and reserved-network refusals (22.6), and the
  factory map's size-limit note.
