# Fix batch: cleanup 2

Branch `epic/fix-cleanup-2`, cut from `main` at ba3c522d and moved to
5d7832dc (#1446). The aim is speed. No task adds or changes a real-game
test, so the real-game check is the smoke run alone, `make e2e-game`
(docs/WORKFLOW.md, "Real-game check").

## Scope and rulings

- #1394: the Users page gains rename, password reset and block (SPEC
  12.12). A reset makes a random password and shows it once to the admin
  who asked for it. It is never logged, stored in plain text, or shown
  again. Block ends the user's sessions and refuses their sign-in and
  API tokens until an admin unblocks them. Foreman keeps at least one
  unblocked admin, and an admin cannot block their own account.
  `reset-password` already hides what is typed (#1434). Roles and MCP
  user tools stay out.
- #1405: the restart schedule gains a set of weekdays, all seven by
  default, and a "Skip next restart" on the Server page and on the
  schedule page, which can be undone until that restart is due (SPEC
  7.12). The skip survives a Foreman restart. The restart itself runs
  through the existing code, unchanged.
- #1438: fake-game or test-server hooks, with end-to-end tests, for the
  game-range header refusal, the crash box's mod name and low disk on
  the Server page.
- #1436: an upload of a mod, or a version change made by hand on the
  Mods tab, clears that mod's saved pin, so a later review never
  proposes a downgrade to the old pin (SPEC 9.14, ADR 0046).
- #1437: the favorite's review page (`?favorite=`) reads the world's
  saved picks and the unsupported-version note, not the favorite file, so
  the saved picks are the one source of versions. A favorite mod that is
  not a pick is no longer listed there. SPEC 5.12 changes to match.
- Closed as not planned: #1396 (signing out at the provider would sign
  a person out of every other app behind it) and #1404 (signing helps
  only a custom receiver, and the lost-event case is rare).
- Left for later: #1410 (the 179 page restyles) gets its own CSS batch. #1409 is
  now only the slow real-game work.

## Tasks

| Task | Issues | Owner, model | Machine | Files it may touch |
|---|---|---|---|---|
| A. User management | #1394 | builder, Opus medium | pve1-dev | `internal/store/` user and session code, migration `0016_*.sql`, `internal/auth/`, `internal/web/users*.go` and their templates (`users.html`, new user templates), `internal/i18n/locales/*/users.json`, `e2e/tests/users.spec.ts`, SPEC 12.12 |
| B. Schedule days and skip | #1405 | builder, Opus medium | Todd-Desktop-2 | `internal/schedule/`, `internal/store/schedules*.go`, migration `0017_*.sql`, the schedule settings handler and template, the Server page's next-restart block, `internal/i18n/locales/*/schedule.json`, `e2e/tests/schedule.spec.ts`, SPEC 7.12 |
| D. Saved pins | #1436, #1437 | builder, Opus medium | linux-dev | `internal/store/modplans.go`, `internal/web/mods_plan_handlers.go`, the mod upload and version-change handlers in `internal/web`, the favorite review's code in `internal/web/favorites.go` and `internal/world/favorite.go`, their tests and templates, `internal/i18n/locales/*/mods.json` and `favorites.json`, `e2e/tests/mods-plan.spec.ts`, `mods-files.spec.ts`, `mods-version.spec.ts`, `favorites.spec.ts`, SPEC 5.12 and 9.14 |
| C. Test hooks | #1438 | tester, Opus medium | Todd-Desktop-2 | `internal/fakegame/`, test-only hooks in `internal/web` (`*_testhook*.go` or the existing hook file), new spec files under `e2e/tests/` |

A to D all run at once from the plan's merge commit. Each task
edits its own SPEC section. `internal/i18n/translated.json` is
regenerated at each merge with `make i18n-hash`, not hand-merged. If B
and C both touch the Server page template, the later merge keeps both
changes. The closing task is mine: STATUS lists, then this plan is
deleted.

## Checks

Task agents run the fast checks in docs/WORKFLOW.md, "Checks". I check
each merged head with the race tests for its packages and the specs for
the pages its files load. Then I run the full `make verify`, `make e2e` and `make e2e-game` once
on the epic head, and CI runs once on the epic pull request.

Reviews: code-reviewer on every task, security-reviewer on A (sign-in,
sessions and secrets), devops-reviewer on the migrations in A and B,
and a11y-reviewer on A and B. D has no new screen, so it gets
code-reviewer only.
