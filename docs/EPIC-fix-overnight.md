# Fix batch: overnight

Branch `epic/fix-overnight`, cut from `main` at 74f713a7. This batch runs
unattended overnight. It closes the last two open issues and adds a code
audit. Nothing merges into `main` without me.

## Scope and rulings

- #1410: move the 179 entries in `pageRestylesToFix` (SPEC 17.23,
  docs/WORKFLOW.md "Where CSS goes") out of the page parts. Each override
  becomes a named variant in its shared part, applied by class in the
  template, or it is removed where the shared part already gives the same
  result. Rendered pixels stay identical across pages, themes, widths and
  states. A real visual change is reported, not made.
- #1409: real-game browser tests for Generate, Clone and Settings, a start
  after `set_new_map`, and a start from a 1.1 world's step 3. Also a 2.0
  planet-mod set and the memory measurements of the modded-planet and mod
  settings limits with a heavy set. The numbers measured go into SPEC or
  STATUS as facts; a limit is not changed without me.
- Code audit (the `refactor-audit` skill), over Go code outside the two
  lanes above. Choosing the overnight audit approves refactorings that keep
  behaviour identical and are pinned by tests. Defects and anything that
  changes behaviour become GitHub issues, not fixes. The audit's tasks are
  added to this plan when they are known.

## Tasks

| Task | Issues | Owner, model | Machine | Files it may touch |
|---|---|---|---|---|
| R. Page restyles | #1410 | ui-designer, Opus medium | Todd-Desktop-2 | `internal/web/static/css/` (shared and page parts), templates for the class names, `internal/web/stylesheet_test.go`, DESIGN.md where a variant is new |
| G. Real-game gaps | #1409 | tester, Opus medium | linux-dev | real-game test files (`*_game_test.go`) and their helpers, `e2e/` real-game specs and config, the `Makefile` game test targets, test data for the planet-mod set, SPEC and STATUS numbers it measures |
| Audit tasks | none yet | builder, Opus medium | to be set | Go code outside R's and G's files |

The closing task is mine: STATUS and the plan.

## Checks

Task agents run the fast checks; lane G also runs the real-game tests it
adds. I run the full `make verify`, `make e2e` and `make e2e-game` once on
the epic head, and CI runs once on the epic pull request.
