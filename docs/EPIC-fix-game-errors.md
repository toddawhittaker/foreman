# Fix batch: game errors people can act on

Branch `epic/fix-game-errors`, cut from `main` at
e5016a423ee1166be181b5958fb2ae4443300926. Closes #1521, made general.

When a game run fails, Foreman should say why, in words a person can act
on, wherever the failure shows. Today only server start and crashes pass
the game's own line on (SPEC 8.7). The Mod settings page (SPEC 9.6), the
Generate preview, resource count, territories and chart runs (SPEC 5.6),
and the new-map planet list show a fixed sentence, and a data-stage clash
between two mods (one removes a prototype another needs) is named nowhere.

## Rulings

1. When Foreman names no mod, the page shows a plain sentence and then
   "Factorio said: <line>", put through the same redaction and 300-character
   cut as a failed server start (`shownText`, `internal/game/loadfailure.go`).
2. A data-stage clash gets a new stable reason id, `mod-conflict`: one mod
   removed or changed something another mod needs. It names both mods when
   the game's lines give them, and the one it can name otherwise. SPEC 8.7
   gains the id in the closing task.
3. Crash and crash-loop notifications (history, the in-game announcement
   and webhooks) add the reason phrase, such as "the mod X stopped the
   game", never the game's raw line, because a webhook leaves Foreman.
4. Game output is untrusted (SPEC 14.1, 14.6, 14.8). A mod name is shown
   only after it matches one of the world's installed mods; anything shown
   verbatim is redacted, cut and escaped.
5. Every preview-type run logs the game's error line to Foreman's log, so
   the log holds the cause even when the page names it.

## Tasks

| # | Task | Owner, model | Files it may touch | Issues |
|---|------|--------------|--------------------|--------|
| 1 | Game layer. Capture real logs from `factoriotools/factorio` (2.0.77, 2.1.24 or 2.1.25, and 1.1.110 where the failure exists) for: a two-mod data-stage clash (local test mods: one removes a technology, another requires it), a mod that declares another incompatible (`!` dependency), and a data-stage Lua error. Add `mod-conflict` to the catalogue with those fixtures. Teach the start and crash path (`loadFailure`) and the preview-type runs one shared reading: a function that turns a failed run's error into the same `LoadReason` the start path gives (kind, mod or mods, the redacted line), so the web layer has one way to word both. Extend `CrashedMod` to data-stage lines ("It was removed by <mod>", the "Modifications:" chain when the game prints one). Capture the extra error lines `PreviewError` needs. | builder, Opus medium | `internal/game/modcrash.go`, `loadfailure.go`, `preview.go`, `modsettings.go` (only `modSettingsError`), `internal/game/crashreasons/`, `internal/game/testdata/<version>/`, their tests | #1521 |
| 2 | Web layer, started from task 1's verified head. Word every failed game run from the shared reading: Mod settings (page and Generate step 3) names the mod or mods with a link to the Mods tab, or shows "Factorio said"; the same for the map preview, resources, territories, chart and the new-map planet list (`crashedWorldMod` keeps its matching rule and grows to two mods). Server start and crash pages gain the `mod-conflict` phrase. Notifications add the reason phrase (ruling 3). Log the game's line in `runFailure` (ruling 5). All new text in the eight languages (docs/I18N.md). Unit tests per surface; end-to-end tests for the Mod settings page and one Generate run with a stubbed failing run. | builder, Opus medium | `internal/web/modsettings.go`, `flowmodsettings.go`, `genpreview.go`, `genresources.go`, `genterritories.go`, `genchart.go`, `newmap.go`, `gametext.go`, their templates and tests; `internal/game/events.go` (notify only); `internal/i18n/locales/*/{mods,worlds,mapgen,newmap,server,notify}.json`; the e2e specs for those pages | #1521 |
| 3 | Closing task: SPEC 8.7 gains `mod-conflict` and a sentence that preview-type runs and Mod settings name the cause the same way; SPEC 9.6 and 5.6 a sentence each; STATUS from the task bodies; delete this plan. | builder, Sonnet | `docs/SPEC.md`, `docs/STATUS.md`, this file | — |

Waves: task 1, then task 2 from its verified head, then task 3.

## Reviews and checks

- Each task: code-reviewer. Tasks 1 and 2: security-reviewer (untrusted
  game output shown on pages and sent by webhook). Task 2: a11y-reviewer.
- Real-game check: task 1's fixtures come from real containers. Before the
  epic pull request, the orchestrator runs the mod settings and start
  failure checks of `make test-game` against a real container with the
  two clashing test mods.
- Builders run on the other T3 machines (docs/WORKFLOW.md, "Agents on
  other machines"); linux-dev runs only the orchestrator's checks.

## Left out

- Warning about a clash before any run. Only the game knows a prototype
  was removed, so the first run is the earliest Foreman can tell.
- Showing the raw game line in notifications (ruling 3).
