# Fix batch: code audit follow-ups

Branch `epic/fix-audit-followups`, cut from main f428c9c2 (the code audit
batch's merge, #1184).

The code audit batch left 30 issues: 23 defects and questions (#1149 to
#1172, #1181, #1182), five debt lists (#1175 to #1179) and the leftover
`mode=exchange` (#1174). This batch takes all of them, plus two older ones
that fit: #1109 (the Server stream's reconnect gap) and #1111 (e2e tests on
the real clock). As in the audit batch, a task never mixes kinds:

- **Defects** change wrong behaviour. Each starts with a failing test.
- **Rulings** (#1158, #1160, #1168) settle a question, pin the answer with
  a test, and fix the code where the answer says it is wrong.
- **Refactorings** change how the code is built and nothing else. Each
  pins the behaviour with tests first.

Left out: #1017 (CSS slim-down) needs a capture comparison I review by eye
and touches the same templates as T12; it runs as its own batch after this
one. #1058 (telemetry) and #1096 (htmx forms) are features, not audit
follow-ups.

## Rulings

- **#1158, Stop racing Start: Stop wins.** A Stop asked while a Start is in
  progress ends with the game stopped, whichever reaches the controller
  first, and the start reports that it was stopped. Fail safe: the operator's
  latest wish to have no game running is never lost.
- **#1160, a crash-looping game counts as may be up.** Settings refuses file
  edits, restore stops first, and force stop is offered, because Docker may
  restart the container between loops (`MayBeUp` already counts a crashed
  game; the task finds the states that still slip through and pins them).
- **#1168, the four reset differences.** The task judges each against SPEC
  7, 8.7 and 8.9, fixes the ones that show wrong data on the Server page,
  and lists each judgment in its PR body for me to confirm.
- **#1165, origins.** Drop a default port (`:443` on https, `:80` on http)
  from `FOREMAN_PUBLIC_URL` before the origin check. A Unicode host name is
  refused at startup with a message that names the punycode form to write,
  instead of adding `golang.org/x/net/idna`. Cost: an operator types the
  punycode form by hand, a rare case.
- **#1169, snapshot order.** Each snapshot gets a sequence number that only
  grows, kept beside its timestamp; Rollback and retention order by it.
  Snapshots written before the change sort by timestamp, below every
  numbered one. An ADR records why.
- **#1182** is fixed in `world.RestoreHeld` itself (refuse an unreadable
  live `world.json`), not by waiting for T15's removal of the web
  fallbacks, so the fix does not depend on the debt work.

## Tasks

Machines: linux-dev runs the orchestrator, the heavy checks and at most one
task agent. pve1-dev takes tasks whose checks are Go tests only.
Todd-Desktop-2 takes at most two tasks, those with browser tests. Every task
runs only checks that finish in under 3 minutes (docs/WORKFLOW.md,
"Checks").

### Wave 1: defects (all start from the plan's merge commit)

| Task | Kind | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|---|
| T1 Game controller records and stop intent | defect + rulings | builder | Opus, medium | pve1-dev | `internal/game/controller.go`, `launch.go`, `states.go`, `actions.go`, `monitor.go`; their tests | #1153 #1154 #1158 #1160 #1168 | the controller has a `ForgetWorld` that drops a run record (T9 calls it from the delete handler, which `worlds.go`'s owner holds); a failed clear of the chosen save fails the start's follow-up visibly and the next start loads the latest save; the Stop-wins race and the crash-loop states are pinned by tests |
| T2 Restore and snapshot safety | defect | builder | Opus, medium | pve1-dev | `internal/world/snapshot.go`, `update.go`, `restore.go`, `recover.go`; `internal/game/live.go` (`restoreRefusal`); their tests; one ADR | #1164 #1169 #1170 #1181 #1182 | a snapshot from another operation or manager is refused; Rollback picks the right snapshot after the clock moves back; the marker put-back is exercised by a test hook; a missing folder with a `.restore-old-*` beside it is refused, not recreated; an unreadable live `world.json` refuses the restore |
| T3 Save and newer-format guards in the world layer | defect | builder | Opus, medium | pve1-dev | `internal/world/saves.go`, `import.go`, the players record and RCON password writers, the autosave tidy; `internal/game/saveplayers_seed.go`; `internal/web/saves.go` and `import.go` (checks removed, calls kept); their tests | #1156 #1162 #1163 | `AddSave` and `ImportSave` run the entry name and size checks themselves; each newer-format guard reads `world.json` under the write it guards; a corrupt mod list on a stopped newer world is remembered, not retried per page view |
| T4 Tokens, webhooks, origins | defect (security) | builder | Opus, medium | pve1-dev | `internal/auth/apitokens.go`, `internal/store/webhooks.go` (+ migration if a revision column is needed), the webhook edit handler's conflict message, the public URL parsing in `internal/config` or `cmd/foreman`; their tests | #1155 #1159 #1165 | a token's scope is capped by its owner's current role; a stale webhook edit is refused with "changed since you opened it"; `https://host:443` passes the origin check; a Unicode host refuses startup with the punycode hint |
| T5 Small web defects and the last `mode=exchange` | defect | builder | Opus, medium | Todd-Desktop-2 | `internal/web/genpreview.go`, `genpreviewpage.go`, `generate.go`, `mcpadmin_worlds.go`, `mcpnewmap.go`, `mapexchangeexport.go`, `mods.go` (`builtinTitle` and the upload check only), `internal/game/baselocale.go`, `templates/generatepreview.html`, the locale files; their tests and the generate specs | #1149 #1150 #1152 #1157 #1167 #1172 #1174 | the no-script preview shows "none" and the gone-controls notice; the recycler title is translated; favorite read failures are logged and worded as failures, not "gone"; an upload named like a built-in mod is refused; `get_new_map` uses the page's messages; the MCP tools post the current form and `mode=exchange` is gone |
| T6 Server page: refusals, stream, rename, failed pull | defect | builder | Opus, medium | Todd-Desktop-2 | `internal/web/live.go`, `serverpage.go`, `serverresults.go`, `worlds.go` (`handleRename` only), the server templates and `static/server*.js`, `internal/fakegame` (failed pull hook), new e2e specs | #1109 #1151 #1161 #1166 #1171 | a failure during a reconnect gap is read out with its reason; a corrupt admin list is logged and the page says it cannot be read; a rename refreshes the name on an open Server page; a refused restart, switch or update lists its steps; an e2e test covers a failed update download |
| T7 E2E tests on a fake clock | refactoring (tests) | tester | Sonnet, high | linux-dev | the eight spec files #1111 names, nothing else | #1111 | the four `@slow` tests lose the tag; each converted test fails once with its behaviour broken; `e2e/shard-times.json` is refreshed at the fold |

### Wave 2: debt (each starts from the wave-1 heads it names)

| Task | Kind | Owner | Model | Machine | After | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|---|---|
| T8 Mods pages split | refactoring | builder | Opus, medium | pve1-dev | T5 | `internal/web/mods*.go` (new files from the split), `modsettings.go`, `flowmodsettings.go`; their tests | #1175 (mods split, mod-settings save checks, busy state on `mods.go`) | `mods.go` is split by page; the two mod-settings save handlers share one check; tests unchanged and green |
| T9 Server actions and handler shape | refactoring | builder | Opus, medium | Todd-Desktop-2 | T6 | `internal/web/server.go`, `serverpage.go`, `serverresults.go`, `live.go`, `toast.go`, `worlds.go`, `routes` and the world URL builders; their tests | #1175 (action table, route table test, toasts, `NewHandler` state, `?from=`/`?return=`, busy state on `worlds.go`), the `ForgetWorld` call for #1153 | deleting a world drops its run record; one Server action table replaces the seven switches; a table test keeps each world route and its builder in step; one return-to query name |
| T10 MCP and REST shape | refactoring | builder | Opus, medium | pve1-dev | T5 | `internal/web/mcp*.go`, `api*.go`; their tests | #1175 (two-step skeleton, `mcpNewMapSaveFail` rename, text built once), #1179 (all eight items) | the 17 two-step handlers share one skeleton with `two_step` read from the schema; one countdown rule, access switch, `Retry-After` helper and settings error list; MCP replies unchanged (golden tests) |
| T11 Generate and preview shape | refactoring | builder | Opus, medium | Todd-Desktop-2 | T5 | `internal/web/generate.go`, `newmap.go`, `mapgenform.go` (+ its JSON writer split out), `genpreview*.go`, a new `previewstore.go`; their tests | #1175 (`MapGenForm.file()`, `previewStore` with a byte cap, `fillFromFiles`, step 1 reads its favorite once) | the preview store has one eviction rule and a byte cap on the star map |
| T12 Scripts and templates | refactoring | ui-designer | Opus, medium | linux-dev | T6, T7 | `internal/web/static/*.js`, `internal/web/templates/*.html`, the template scan test | #1176 #1177 | one `foremanText` and one `foremanSay`; one "newest request wins" helper; every message box through the `message` partial; identical pixels on a capture of the touched pages |
| T13 Domain, part 1 | refactoring | builder | Opus, medium | pve1-dev | T1 T2 T3 | `internal/mapgen`, `internal/modsettings`, `internal/store` (transaction helper), `internal/world` (`Reason` type, data layout), `cmd/foreman/main.go`; their tests | #1178 (GameLine facts, `world.Reason`, data layout, workers, transaction helper, Space Age rule, import cycle) | the icon index reads mapgen's built-in list and the guard test is gone; one Space Age rule; one transaction helper |

### Wave 3

| Task | Kind | Owner | Model | Machine | After | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|---|---|
| T14 World reads through the manager; no controller fallbacks | refactoring | builder | Opus, medium | pve1-dev | T8 to T13 | the 24 `OpenWorld` call sites in `internal/web` and `internal/game`, the web fallbacks for a missing controller; their tests | #1178 (last two items) | `OpenWorld` is not called outside `internal/world`; web code always has a controller |
| T15 Fold | docs | builder | Sonnet, medium | linux-dev | all | `docs/STATUS.md`, `docs/SPEC.md`, the ADR from T2, `e2e/shard-times.json`, this plan (deleted) | — | STATUS written from the PR bodies; the rulings folded into SPEC 7.6, 6.6, 12.3 in a sentence each |

## Checks

Per task: the fast checks (format, lint, vet), `go test -race` for the
changed packages, and the e2e specs for the touched pages. CI runs the full
suite on each merge into the epic branch. Reviews per task as it lands:
code-reviewer always; security-reviewer on T3, T4 and T10 (uploads,
tokens, webhooks, origins); a11y-reviewer on T5, T6 and T12. The real-game
check runs on pve1-dev after wave 1, sized to restore, snapshots, stop and
start (T1, T2, T3). The epic head gets `make verify` and a full e2e run
before its PR into main.
