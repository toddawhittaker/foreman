# Fix batch: the last seven

Branch `epic/fix-last-seven`, cut from `main` at 1632ce7f. This batch runs
unattended overnight and closes the seven open issues. Nothing merges into
`main` without me.

## Scope and rulings

- #1456: follow SPEC 7.6 as written. The start step of a restart, update,
  mod change, restore and switch registers itself the way `Start` does
  through `askStart`, so a graceful stop sent over REST or MCP during that
  step wins instead of being refused with `ErrBusy`. The spec does not
  change.
- #1462: a start that a graceful stop overtakes before it touches the game
  (`StartStopAsked`) counts as "refused" in
  `foreman_operation_duration_seconds` (SPEC 24.6), not "failed".
- #1463: add the audit actions `restore-refused` and `rollback-refused`
  (SPEC 12.9), written when a restore or rollback refuses because its stop
  would be refused, as restart's `restart-refused` does (ADR 0039). New
  audit words in all eight languages (docs/I18N.md).
- #1457: the mods review page (`GET /worlds/{id}/mods/plan`) follows the
  same rule as `mayStartRun`. A request with `Sec-Fetch-Site` of
  `same-origin` or `none` goes through. With no `Sec-Fetch-Site`, it goes
  through only with `HX-Request`. Otherwise the page shows with a button
  and makes no mod portal lookup and keeps no draft until the button is
  pressed (SPEC 14.7, 14.10). The code comment says what the check does.
- #1467: the cap on one mod icon read from a zip rises from 2 MiB to
  8 MiB (SPEC 14.6). The 4096-pixel side cap still bounds decode memory.
- #1458: every button that waits on a request is busy the same way:
  `aria-disabled="true"` and `aria-busy="true"`, the spinner that
  `buttons.css` draws, and a script that ignores a second press. It keeps
  focus. One shared helper sets and clears it, and `swap.js`,
  `generateshared.js`, `flowmodsettings.js` and the other scripts that mark
  a busy button use it (DESIGN, one thing, one look).
- #1410: move the last 15 entries in `pageRestylesToFix` (SPEC 17.23,
  docs/WORKFLOW.md "Where CSS goes") into a named variant of their shared
  part or a page-only class, and empty the map. Rendered pixels stay the
  same across pages, themes, widths and states; a real visual change is
  reported, not made. The other items #1410 listed are already done.

## Tasks

| Task | Issues | Owner, model | Machine | Files it may touch |
|---|---|---|---|---|
| G. Game operations | #1456, #1462, #1463 | builder, Opus medium | pve1 | `internal/game/`, the REST and MCP handlers' tests for stop, `internal/web/auditlog.go`, the `audit.action.*` keys in `internal/i18n/locales/`, SPEC 12.9 |
| W. Mods plan check and icon cap | #1457, #1467 | builder, Opus medium | Todd-Desktop-2 | `internal/web/mods_plan_handlers.go`, `internal/web/modsettings.go` (to share the check), the mods plan template, `internal/world/modicon.go`, their tests and e2e specs, new `mods.plan.*` keys in `internal/i18n/locales/`, SPEC 14.6 and 14.10 |
| B. Busy buttons | #1458 | ui-designer, Opus medium | Todd-Desktop-2 | `internal/web/static/*.js` that mark a busy button, `internal/web/static/css/buttons.css`, the e2e specs for those pages, DESIGN.md's busy state |
| R. Page restyles | #1410 | ui-designer, Opus medium | pve1 | `internal/web/static/css/` except `buttons.css`, templates for the class names, `internal/web/stylesheet_test.go`, DESIGN.md where a variant is new |

G and W both add keys to the locale files and edit different sections of
SPEC.md. Their keys and sections do not touch, so the two land one after
the other without conflict; I resolve any that appears. B and R split the
stylesheets at `buttons.css` and do not share templates.

security-reviewer reviews W. a11y-reviewer reviews B and R. code-reviewer
reviews each task, and an integration review runs on the epic head before
the closing task.

The closing task is mine: STATUS and the plan.

## Checks

Task agents run the fast checks in docs/WORKFLOW.md, "Checks". I run the
full `make verify` and `make e2e` on the epic head. G changes how
operations start, so I run its new real-game test and `make e2e-game`
before the epic pull request (docs/WORKFLOW.md, "Real-game check"). CI
runs once on the epic pull request.
