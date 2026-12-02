# Fix batch 23: the bugs Epic 13 left

Branch `epic/fix-batch-23`, cut from main 6105cffa (the go group bump,
#1254).

This batch takes the three bugs filed during Epic 13 (#1096): a second
click that can post again while `swap.js` loads another page (#1241), an
upload of unknown length that skips the free-space reserve (#1246), and a
refused whitelist name that leaves focus on Add (#1247).

## Rulings

- **#1246 is a backstop, not a live hole.** Every upload route wraps its
  handler in `guardUpload`, which answers 411 to a body with no declared
  length before `receiveInto` runs, so no request reaches the zero
  reserve today. `receiveInto` refuses such a body itself as well, with
  the same "no length" words, so SPEC 6.11 holds even for a route that
  forgets the guard. Reserving the route's limit instead was rejected: it
  would refuse small uploads on a nearly full disk for no reason. The
  misleading comment above the reserve goes.
- **#1247: the summary moves, it does not go.** The error summary for a
  player-name error is drawn outside the settings form, where it is
  visible on the Whitelist and Bans sections, and keeps its autofocus.
  `TestPlayerNameErrorsAreSummarised` still passes, and the
  `test.fail()` mark in `players-lists.spec.ts` comes off.
- **#1241: once `swap.js` decides to load another page, the form stays
  busy until the page goes.** The pressed button keeps its busy mark, the
  form refuses another submit, and a drop zone keeps its progress bar,
  until `pagehide`. If the browser comes back from the back-forward cache
  (`pageshow` with `persisted`), the marks clear.

## Tasks

Machines: linux-dev runs the orchestrator and the heavy checks.
Todd-Desktop-2 takes the two tasks with browser tests; pve1-dev takes the
Go-only task. Every task runs only checks that finish in under 3 minutes
(docs/WORKFLOW.md, "Checks"). All three start from the plan's merge
commit and touch separate files.

| Task | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|
| A. Busy until the next page | builder | Opus, medium | Todd-Desktop-2 | `internal/web/static/swap.js`, the drop zone script if its bar hides on its own, a new or existing e2e spec for in-place forms | #1241 | An e2e test that holds the next page's load shows a second click sends no second post, and fails without the fix. |
| B. Whitelist error summary takes focus | builder | Opus, medium | Todd-Desktop-2 | `internal/web/templates/settings.html`, `internal/web/templates/layout.html` only if the summary template needs a variant, `internal/web/players_test.go`, `e2e/tests/players-lists.spec.ts` | #1247 | The `test.fail()` mark is gone and the test passes; the ban-name summary test still passes; one summary per page, never two. |
| C. Unknown-length upload refused in `receiveInto` | builder | Sonnet, high | pve1-dev | `internal/web/upload.go`, `internal/web/upload_test.go` | #1246 | A unit test sends a body with `ContentLength = -1` to `receiveFile` and gets the refusal, with no temp file left; it fails without the fix. |

Reviews as each lands: code-reviewer on all three, a11y-reviewer on A
and B, security-reviewer on C (uploads). The closing task writes the
STATUS section and deletes this plan.
