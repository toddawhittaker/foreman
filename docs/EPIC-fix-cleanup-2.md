# Fix batch: cleanup 2

Branch `epic/fix-cleanup-2`, cut from `main` at ba3c522d. The aim is
speed. This batch takes only issues that change no game, world,
snapshot, mod or version code, so it needs no real-game check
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
- Closed as not planned: #1396 (signing out at the provider would sign
  a person out of every other app behind it) and #1404 (signing helps
  only a custom receiver, and the lost-event case is rare).
- Left for later: #1436 and #1437 change mod code and go with a mods
  batch. #1410 (the 179 page restyles) gets its own CSS batch. #1409 is
  now only the slow real-game work.

## Tasks

| Task | Issues | Owner, model | Machine | Files it may touch |
|---|---|---|---|---|
| A. User management | #1394 | builder, Opus medium | pve1-dev | `internal/store/` user and session code, migration `0016_*.sql`, `internal/auth/`, `internal/web/users*.go` and their templates (`users.html`, new user templates), `internal/i18n/locales/*/users.json`, `e2e/tests/users.spec.ts`, SPEC 12.12 |
| B. Schedule days and skip | #1405 | builder, Opus medium | Todd-Desktop-2 | `internal/schedule/`, `internal/store/schedules*.go`, migration `0017_*.sql`, the schedule settings handler and template, the Server page's next-restart block, `internal/i18n/locales/*/schedule.json`, `e2e/tests/schedule.spec.ts`, SPEC 7.12 |
| C. Test hooks | #1438 | tester, Opus medium | Todd-Desktop-2 | `internal/fakegame/`, test-only hooks in `internal/web` (`*_testhook*.go` or the existing hook file), new spec files under `e2e/tests/` |

A, B and C all run at once from the plan's merge commit. Each task
edits its own SPEC section. `internal/i18n/translated.json` is
regenerated at each merge with `make i18n-hash`, not hand-merged. If B
and C both touch the Server page template, the later merge keeps both
changes. The closing task is mine: STATUS lists, then this plan is
deleted.

## Checks

Task agents run the fast checks in docs/WORKFLOW.md, "Checks". I check
each merged head with the race tests for its packages and the specs for
the pages its files load. Then I run the full `make verify` and
`make e2e` once on the epic head, and CI runs once on the epic pull
request. There is no real-game run.

Reviews: code-reviewer on every task, security-reviewer on A (sign-in,
sessions and secrets), devops-reviewer on the migrations in A and B,
and a11y-reviewer on A and B.
