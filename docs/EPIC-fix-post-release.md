# Fix batch: post-release gaps

Branch `epic/fix-post-release`, cut from `main` at 8647facb. This batch
takes the open issues that need no new spec ruling. The issues that do
(#1394 user management, #1396, #1404, #1405) wait for a feature epic.

## Scope and rulings

- #1425: both parts.
- #1393: the four steps in the issue's findings comment.
- #1410: everything except the 179 entries in `pageRestylesToFix`
  (SPEC 17.23). That list is its own CSS batch.
- #1409: the releases client tests and the Go-only behaviours that get
  end-to-end tests. The real-game browser flows (Generate, Clone,
  Settings, a start after `set_new_map`, a 1.1 world's step 3), the 2.0
  planet-mod set and the heavy-set memory measurements stay open.
- #1394: only `reset-password` hiding what is typed. The rest of the
  issue stays open.
- #1421: pinned versions are saved with the favorite and read back by its
  review page. This reverses ADR 0021, so the task writes a new ADR that
  supersedes it.

## Tasks

| Task | Issues | Owner, model | Machine | Files it may touch |
|---|---|---|---|---|
| A. Real-game test limits | #1425 | debugger, Opus medium | pve1-dev | `Makefile` (the game test timeout only), real-game test files and their helpers in `internal/game` and `internal/web` (`*_game_test.go`, game test helpers) |
| B. Factory map note | #1393 | builder, Opus medium | pve1-dev | `internal/game/factorymap/control.lua`, `internal/factorymap/` except `categories.go`, `internal/fakegame/factorymap.go` and `chart.go` with their tests, the factory map handler and template in `internal/web`, `internal/i18n/locales/*/factorymap.json`, `e2e/tests/factory-map.spec.ts` |
| C. Favorite pinned versions | #1421 | builder, Opus medium | linux-dev | `internal/world/favorite*.go`, `internal/web/favorites.go` and the favorite review page template and tests, `internal/i18n/locales/*/favorites.json`, `e2e/tests/favorites.spec.ts`, a new ADR, ADR 0021's status line |
| D. Shared UI debt | #1410 (part) | ui-designer, Opus medium | Todd-Desktop-2 | CSS under `internal/web/static/`, templates using `.section-head`, `.group__head`, `form-foot` or the REST badge, `internal/web/stylesheet_test.go`, `internal/factorymap/categories.go`, `static/factorymap.css`, the REST switch code |
| E. Code debt and password prompt | #1410 (part), #1394 (part) | builder, Opus medium | pve1-dev | `internal/web/static/preview.js` and the files split from it, the templates and asset lists that load them, `internal/web/sweep.go` and its tests, `internal/auth/`, `cmd/foreman/main.go` (`resetPassword`) |
| F. Test gaps | #1409 (part) | tester, Opus medium | Todd-Desktop-2 | `internal/releases/*_test.go`, new spec files under `e2e/tests/` |
| G. Closing task | all | builder, Sonnet | linux-dev | `docs/STATUS.md`, `docs/SPEC.md`, `docs/DESIGN.md`, this plan (deleted) |

All of A to F run at once from the plan's merge commit. The locale
hash file `internal/i18n/translated.json` is regenerated at each merge
with `make i18n-hash`, not hand-merged. Where D and C or B meet in a
template, the later merge keeps both changes.

## Checks

Task agents run the fast checks in docs/WORKFLOW.md, "Checks". I run
each task's merged head with the race tests for its packages and the
specs for the pages its files load, then the full `make verify` and
`make e2e` on the epic head before the epic pull request. The
real-game check covers the factory map tests (B) and the timeout and
cliff fixes (A) with `make test-game` on pve1-dev.

Reviews: code-reviewer on every task; security-reviewer on B (Foreman
parses the changed manifest), C (favorite files) and E (sessions and the
password prompt); a11y-reviewer on B, C and D; devops-reviewer on A
(Makefile) and on E if it adds a module.
