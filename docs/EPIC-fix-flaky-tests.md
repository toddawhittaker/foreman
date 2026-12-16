# Fix batch: flaky tests

Branch `epic/fix-flaky-tests`, cut from main d21cef3e4c74651c9c22d6c0c737fc072e5ef35f.
Two Go tests fail rarely in CI and pass on a rerun. A test that fails
that way is often a real race, so each task finds the cause first and
fixes the code when the code is wrong, not just the test.

## Rulings

- Each task starts by reproducing the failure (under `-race`, with
  `-count` and CPU pressure such as `GOMAXPROCS=2` or a parallel load),
  and names the root cause with file and line before it changes anything.
- When the code is wrong, fix the code and keep the test as strict as it
  is. Never raise a timeout or loosen an assertion to make a run pass.
  A timeout may change only when the cause is shown to be a slow runner
  and nothing else, and the report must say so with the timings.
- No SPEC change is expected. If a fix changes behaviour that SPEC 12.7,
  12.9 or the map overlay rules describe, the task reports it.

## Tasks

| # | Task | Agent, model | Machine | Files | Issue |
|---|------|--------------|---------|-------|-------|
| 1 | Concurrent first OIDC sign-ins never fail with a 500 | debugger, Opus 5.5 medium | pve1-dev | `internal/web/identity.go`, `internal/web/oidc_test.go`, `internal/store/users.go`, `internal/store/users_test.go` (and `internal/store/store.go` only if the cause is in how connections or transactions open) | #1533 |
| 2 | `DrawOverlay` stops at the entity limit without hanging | debugger, Opus 5.5 medium | Todd-Desktop-2 | `internal/factorymap/*` | #1534 |
| 3 | Fold: delete this plan | orchestrator | linux-dev | `docs/EPIC-fix-flaky-tests.md` | |

Tasks 1 and 2 share no files and run at once. The fold runs after both
land and after their reviews' fixes.

## Checks

Per task: `make verify-fast`, `make test-pkgs PKGS="./internal/web ./internal/store"`
(task 1) or `PKGS="./internal/factorymap"` (task 2), and the reproduction
loop from the task, which must now pass where it failed before. No page
changes, so no browser tests per task. Reviews: code-reviewer on both,
security-reviewer on task 1 (sign-in). `make verify` on the epic head
before the epic pull request; CI runs the full suite on it.
