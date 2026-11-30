# Fix batch: code audit

Branch `epic/fix-refactor-audit`, cut from main ad78ecc1. `make verify`
passed on that commit (coverage 91.2%).

The batch comes from a whole-code audit: six architect reviews, one per
area, and one security review of every place that takes outside input.
It holds three kinds of task, and never mixes them:

- **Defects** change wrong behaviour. Each starts with a failing test.
- **Unifications** make variants the same, which users can see. Each was
  approved on its own.
- **Refactorings** change how the code is built and nothing else. Each
  pins the behaviour with tests first. A CSS refactoring requires
  identical pixels before and after.

## Why

- Three defects stand in the way of Gate C (SPEC 19.3, "every P0 and P1
  met"). A world written by a newer Foreman can still be started, and the
  start changes its files (SPEC 5.1, P0). An update's failed download
  shows the generic message instead of SPEC 17.9's wording. The Server
  page shows the old game version after a stopped world is updated
  (SPEC 7.2).
- Two of the defects come from a rule written twice that drifted: the
  "This will:" list on confirm pages (once in a template, once in Go)
  and the refusal wording for a pre-start check.
- The CLAUDE.md rule "never write a world's files without the snapshot"
  holds by convention only. For mod changes and game updates, no test
  would notice if it broke.
- The stylesheet is already clean: a script that lists every definition
  later overridden with a different value finds two, both deliberate
  fallbacks.

## Tasks

Machines: linux-dev runs only the orchestrator and the heavy checks.
pve1-dev takes tasks whose checks are Go tests; Todd-Desktop-2 takes
tasks with browser tests.

### Wave 1 (all start from the plan's merge commit)

| Task | Kind | Owner | Model | Machine | Files it may touch | Done when |
|---|---|---|---|---|---|---|
| T1 A world from a newer Foreman cannot start (SPEC 5.1) | defect | builder | Opus, medium | pve1-dev | `internal/world` (one new start check beside `readChangeable`; `mods.go` `EnsureModList`; `autosaves.go` `PlanAutosaveTidyHeld`), `internal/game/actions.go` (`checkArchived`), `internal/game/launch.go`, their tests | Start, Restart, restore-and-start, MCP `start_server` and a scheduled restart refuse an active world with a newer `format_version`, and its `saves/` folder is unchanged |
| T2 Update download wording, status after a run, one refusal list (SPEC 7.2, 10.3, 17.9) | defect + unification | builder | Opus, medium | Todd-Desktop-2 | `internal/game/update.go`, `switch.go`, `controller.go` (`statusLocked`, `IsRefusal`), `internal/docker/dockertest`, their tests | a failed update pull is an `ImageDownloadError` (including the 404 "no image" case, which the fake Docker can now produce); `Status` reports game version, image and save only while a game is live; `IsRefusal` covers the switch and update refusals, so the page and the audit log agree |
| T5 One wording for each refusal; mod change shows its result | defect + unification | builder | Opus, medium | Todd-Desktop-2 | `internal/web/update.go`, `serverpage.go` (`Failure`), `modgone.go`, `genpreview.go`, `genresources.go`, `genchart.go`, `genterritories.go`, `mods.go` (`applyModsThen` only), `flowmodsettings.go`, their tests | a refused update of an inactive world offers the same fix as the Server page; the resource count and territory run word "control mod taken" like the preview, with no Retry; a mod change on the active world lands on `/server?result=1` |
| T6a The mod settings editor names the snapshot it really takes (ADR 0014) | defect | builder | Opus, medium | Todd-Desktop-2 | `internal/web/modsettings.go`, `templates/modsettingsform.html`, `internal/web/mcpadmin_mods.go` (`modSettingsWill`), their tests | on a stopped world with an open mod run, the page and `change_mod_settings` both say the run's snapshot is kept |
| T7 Finding the active world reads one row | defect | builder | Opus, medium | pve1-dev | `internal/web/game.go` (`activeWorld`), `worlds.go` (`switchBusy`, `runningMemory`), their tests | the Server, Console and Chat pages no longer list every world; an unreadable other world does not turn them into a 500 |
| T9 Webhooks cannot reach Foreman's own Docker or loopback; AI clients confirm them (SPEC 14.12) | security | builder | Opus, medium | pve1-dev | `internal/notify` (URL check and the dialer), `internal/web/mcpadmin_foreman.go` (`add_webhook`, `change_webhook`), their tests | targets on loopback, link-local or the Docker host or socket proxy are refused when connecting; private addresses stay allowed; `add_webhook`, and `change_webhook` when the URL changes, need the two-step confirm |
| T10 Trusted headers and the setup page (SPEC 12.5, 14.14) | security | builder | Opus, medium | pve1-dev | `internal/auth/headers.go`, `internal/web/accounts.go`, `internal/web/server.go` (setup route only), `docs/SPEC.md` 12.5 (one accepted-risk sentence), their tests | a repeated user or groups header refuses the sign-in; with `FOREMAN_PUBLIC_URL` set, a `/setup` post from another host is refused; setup's password hash runs inside the limit of 4; the unusable-hash log line names the user id, not the name |
| T11 Every message starts with its word (DESIGN 7.3, SPEC 17.4) | defect | builder | Opus, medium | Todd-Desktop-2 | `templates/components.html` (new `message` partial), `factorymap.html`, `generatepreview.html`, `world.html`, `import.html`, `static/preview.js` (the chart error box), a new template test | the eight boxes without a leading word gain it; the script-built error clones a server-sent template; a test fails on any `message--` block without its word |
| T18 One save for step 4's map settings (SPEC 5.6, 21) | unification | builder | Opus, medium | pve1-dev | `internal/web/newmap.go`, `mcpnewmap.go`, their tests | one `saveNewMap` takes the lock, saves, audits and returns a refusal as a catalogue message; the page shows it and `set_new_map` sends it in English, so both word the five refusals the page's way; the tool builds its input with `newMapInput` |

### Wave 2 (each starts from the verified heads it names)

| Task | Kind | Owner | Model | Machine | After | Files it may touch | Done when |
|---|---|---|---|---|---|---|---|
| T3 Writers refuse to run without a snapshot | refactoring | builder | Opus, medium | pve1-dev | T1, T2 | `internal/world/modchange.go`, `update.go`, `autosaves.go`, `configfiles.go`, `snapshot.go`; `internal/game/mods.go`, `update.go`, `autosaves.go`; their tests | pinned first: with the disk full, a mod change and a game update fail and write nothing; then each `Apply*Held` writer takes the `Snapshot` it follows and refuses a zero one; `WriteConfigHeld` is unexported |
| T4 One mod file name rule, one built-in mod list | refactoring | builder | Opus, medium | Todd-Desktop-2 | T1 | `internal/world/mods.go`, `modversion.go`; `internal/web/restoremods.go`; `internal/game/modsettings.go`, `baselocale.go`; `internal/fakegame/modsettings.go`; `internal/mapgen/mapgen.go`; `internal/mods/origins.go`; `internal/modsettings/iconindex.go`; their tests | pinned first with a table of edge names; then `world.SplitModFile` replaces six copies, and the icon index and origins read mapgen's list |
| T12 Dead front-end code; one dialog rule | refactoring | builder | Opus, medium | Todd-Desktop-2 | T11 | `static/css/pages/generate.css`, `pages/settings.css`, `plates.css`, `messages.css`, `static/preview.js`, `static/factorymap.js` | the dead selectors, `nothingToDraw`, the radio half of `settingsMode` and the `#fm-refused` swap are gone; the About and leave dialogs share one rule; screenshots identical |
| T13 One reset per run and per container; one stop intent | refactoring | builder | Opus, high | pve1-dev | T1, T2 | `internal/game/controller.go`, `monitor.go`, `launch.go`, `actions.go`, their tests | `worldRun`'s per-run and per-container fields are grouped and reset in one assignment each; `stopping` and `expectRunning` become one three-value field; `go test ./internal/game` passes with no test edited |
| T16 Shared rules for "may be up" and "may force stop" | unification | builder | Opus, medium | pve1-dev | T5 | new `internal/game/states.go`, `internal/web/settings.go`, `snapshots.go`, `serverpage.go`, `mcpadmin_live.go`, their tests | named predicates in `game`; Settings, restore, the Server page and MCP use them; Settings treats Crashed as up |

### Wave 3

| Task | Kind | Owner | Model | Machine | After | Files it may touch | Done when |
|---|---|---|---|---|---|---|---|
| T8 One console send | refactoring | builder | Opus, medium | pve1-dev | T16 | `internal/web/console.go`, `mcpadmin_live.go`, their tests | pinned first: a password-printing command sent by the page and by the tool both return `game.Mask`; then one `sendConsole` serves both |
| T17 Import uses the shared radio card (DESIGN 7.2) | unification | ui-designer | Opus, medium | Todd-Desktop-2 | T12 | `static/css/forms.css`, `pages/settings.css`, `pages/worlds.css`, `templates/import.html`, `docs/DESIGN.md` 7.2 | `.choice-card` lives in `forms.css` with one large variant; Import renders through it |
| T6b One "This will:" list per confirm page | refactoring | builder | Opus, medium | Todd-Desktop-2 | T5, T6a, T8, T9, T16 | `internal/web/mcpadmin_*.go`, the 14 confirm templates, the page types they render | pinned first: the `wantWill` test covers all 14 lists; then each page type has one `Will() []i18n.Msg` that the template ranges over and the tool reads |
| T14 Stale comments and dead code | refactoring | builder | Sonnet | pve1-dev | all above | comments anywhere; `ActionRestore` to `AuditRestore`; the `planError` string match (after a test shows a vanished staged zip still words `mods.error.staged_gone`); `world.ModSpaceAge` in place of the raw `"space-age"` in `internal/web/mods.go` and `modclash.go`; `internal/world/factorymapmode.go`, `players.go`, `saves.go` and `internal/game/factorymap.go` for the two helpers; `internal/web/generate.go` for `mode=exchange`; `docs/DESIGN.md` 12 | "step 3" comments that mean the map step say step 4; the `nolint:unused` markers on used fields go; the `StopCountdown`, lock-list and `Busy` comments state today's values; the game layer calls `Meta.FactoryMapSetting` instead of its own copy, and `AddSave` and `RemovePlayersRecord` share one removal; `mode=exchange` is gone once a test shows no page sends it |

Then: the integration review on the epic head, the real-game check, and
the closing task.

## Reviews

- code-reviewer on every task as it lands.
- security-reviewer on T2 (Docker), T8 (secret masking), T9, T10 and T13.
- a11y-reviewer on T11, T12 and T17.
- ui-designer, review only, on T11 and T17.

## Checks

- Each task: lint, `go test -race` for the changed packages, and the
  browser tests for touched pages (docs/WORKFLOW.md, "Checks").
- Epic head: `make verify` and the full browser suite in CI.
- Real-game check (CLAUDE.md, "Project rules"): T1, T2, T3 and T13
  touch server control and snapshots. Run start, stop, restart, update,
  a mod change and a refused start of a newer-format world against
  `factoriotools/factorio`.

## Rulings

- Scope: defects, security fixes and the refactorings that make wrong
  behaviour likely; everything else becomes an issue.
- The update check keeps comparing major.minor.patch only (SPEC 14). An
  rc build is not told about the matching release.
- Header sign-in keeps matching an existing user by name. SPEC 12.5
  records it as an accepted risk, as 12.7 does for OIDC.
- Approved unifications: the mod change result path (T5), one refusal
  list (T2), Crashed counts as up on Settings (T16), one radio card
  (T17), one step 4 save with the page's wording for MCP too (T18).
- Both snapshot tables take the all-worlds row: who took it in the
  Taken column, and "Deleting it frees" under the name, once (the copy
  under Details goes). The per-world page gains the per-row figure.
  This goes into the issue for the shared snapshot row.
- Left out, to be filed as issues by the closing task:
  - Defects: the no-script preview page drops step 3's "none" state
    and the gone-controls notice; the recycler mod's title is
    untranslated; a corrupt admin list hides the admin buttons with no
    log line; `generate_world` reports any favorite read failure as
    "gone"; a reused world id inherits the deleted world's log and
    operation; a failed clear of the chosen save is only logged; a
    token's scope is not capped by its owner's role; the zip checks
    live only in the web handlers; a failed read of the favorites list
    hides step 1's chooser with no log line.
  - Unification: a refused restart, switch or update shows no step
    list, unlike a refused start.
  - Web structure: split `mods.go`; one route pattern per world URL;
    one Server action table; one two-step skeleton for MCP tools; the
    preview store in one file with one eviction rule; the two mod
    settings save handlers; the map-gen file builder; toast helpers;
    shared state created at route registration; the busy state worked
    out once per page, not twice; step 4 reads its saved map files
    without a throwaway `GenerateForm`; step 1 reads its favorite once;
    one name for the return-to query (`?from=` on stop and restart,
    `?return=` elsewhere; internal links only, so the URLs users see do
    not change).
  - Templates: every message box through the new `message` partial (109
    hand-written boxes are left after T11); the Settings form foot and
    the mod settings empty state through their shared partials.
  - Scripts: one text helper and one announcer; shared plumbing for
    `generate.js` and `preview.js`; one "newest request wins" helper.
  - CSS, as comments on #1017: server-state tones in four places;
    regroup `shell.css`; one breakpoint block in `mods.css`; shadow
    tokens; the language-menu partial; the shared snapshot row in the all-worlds
    layout (see the ruling above).
  - Domain: per-line facts on `GameLine`; a `Reason` type for
    snapshots; world reads through `Manager` instead of `OpenWorld`;
    remove the web fallbacks for a missing game controller; the data
    directory layout in one place; `main.go` worker start-up; one store
    transaction helper; one Space Age version rule.
  - MCP and API: one countdown rule; General switches from one table;
    one access switch; `two_step` from the schema; one settings error
    list; split password errors; one Retry-After; values derived from
    their constants.
