# Fix batch: the spec leftovers

Branch `epic/fix-spec-leftovers`, cut from main 785edb55 (the VPN-check
note, #1412).

After the 1.0.0 release I sorted the old STATUS gap lists into issues
#1370 to #1411, plus #1365 and #1367 from the doc check and Gate C. This
batch takes 38 of them: every bug and every enhancement that fits the
spec as it stands.

## Left out, on purpose

- **#1394, #1396, #1404, #1405** reverse or extend spec rulings: a block
  list (12.12 says there is none), provider sign-out and token refresh
  (12.7 reads only the ID token), events kept across a restart (8.10 says
  events while Foreman is down are not sent), and restart days (7.12).
  Each needs a spec change and design first, so they go to a feature epic.
- **#1409 and #1410** are open-ended checklists (test gaps, code debt).
  They get their own batch.

## Rulings

- **#1408: the rename keeps the scroll.** The rename swaps in place, so
  the page stays where it was, and the `test.fixme` in
  `e2e/tests/worlds-steady.spec.ts` comes off.
- **#1384: a preset replaces Custom edits, with Undo.** Custom starts
  from the chosen preset's full settings, map settings included. Picking
  another preset after editing replaces the edits and shows a short note
  with an Undo button that puts the edits back. No confirmation, so the
  common path costs no extra click. A preset chosen during the settings
  redraw is kept, not lost.
- **#1371: one event, an outcome field.** `scheduled-restart` keeps its
  id and gains the outcomes failed, cancelled and missed beside ran and
  skipped. No new toggle appears on existing webhooks, and every preset
  words each outcome. Telemetry counts each outcome, and the Server page
  shows a "Restarted on schedule" Done message.
- **#1367: an exact match.** Foreman refuses to start when the secret key
  equals the operator guide's placeholder, or the Unraid template's if it
  has one. The error says to replace it and shows `openssl rand -hex 32`.
- **#1372: offline players through the game.** Ban, unban and admin work
  on offline rows. While the game runs, through the game's own commands;
  while it is stopped, through its server-side lists, written only with
  the snapshot SPEC 6 requires. A real-game test shows which commands
  accept an offline name.
- **#1373: a confirmed drop is remembered once.** Confirming a drop on a
  stopped world records it for that world, and the next Start honours it
  and then clears it. A drop that is not a mod problem, such as a Space
  Age mismatch, can be confirmed the same way.
- **#1377: check the token only if factorio.com allows it cleanly.** If
  there is no check that uses the username and token without side
  effects, the task ships the confirmation on remove and reports, rather
  than guessing.
- **#1398: select-all is a rule.** "Select all automatic" posts the rule,
  not a list of names, and every bulk post answers with a redirect.

## Tasks

Machines: linux-dev runs the orchestrator, the heavy checks and two
browser lanes. Todd-Desktop-2 takes two browser lanes. pve1-dev takes the
Go-mostly lanes; the orchestrator runs their browser tests. Every task
runs only checks that finish in under 3 minutes (docs/WORKFLOW.md,
"Checks"). All lanes start from the plan's merge commit. Locale files are
split by area; a lane that must add to a locale file another lane owns
adds its keys and names the file in its report, and the merge resolves
it.

| Task | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|
| A. Generate | builder | Opus, medium | linux-dev | `internal/web/generate*.go`, `genpreview*.go`, `genresources.go`, `mapgen*.go`, `mapsettingsform.go`, `previewstore.go`, `internal/mapgen/`, `internal/resource/`, `templates/generate*.html`, `genflowsteps.html`, `mapgenform.html`, `static/generate*.js`, `static/preview.js`, `locales/*/mapgen.json`, their tests and e2e specs | #1378 #1384 #1386 #1387 #1388 | No GET starts a run and the no-script path still works; the 1384 ruling holds; Continue reads the world; the preview refusal offers the download; the fluid note shows. Each with a test that fails without it. |
| B. Server page and shared chrome | ui-designer | Opus, medium | Todd-Desktop-2 | `templates/layout.html`, `server.html`, `chat.html`, `world.html`, the breadcrumb partial, `serverpage.go`, `serverresults.go`, `live.go`, `chat.go`, `toast.go`, `static/live.js`, `toast.js`, `countdown.js`, the header and Server page stylesheets, `locales/*/common.json`, their tests and e2e specs | #1374 #1375 #1379 (Server page part) #1381 #1382 #1383 #1400 #1402 | Each fix has a test; no control moves in any of the eight languages; header holds at 320 px in Russian and 40 to 50rem in German. |
| C. Mods and favorites | builder | Opus, medium | linux-dev | `internal/mods/`, `internal/world/precheck.go`, `internal/world/modversion.go`, `internal/world/favorite.go`, `internal/web/mods*.go`, `modplan*.go`, `favorites.go`, `templates/mods.html`, `modplan.html`, `favorites.html`, the mods stylesheet, `locales/*/mods.json`, `favorites.json`, their tests and e2e specs | #1365 #1373 #1379 (mod review part) #1380 #1403 | The zip warning names the mod and both versions; the 1373 ruling holds; Mod tools stay in view; the review's version row does not jump; favorites match the review page and are audited. |
| D. Worlds, saves and import | builder | Opus, medium | pve1-dev | `internal/world/world.go`, `reads.go`, `import.go`, the autosave tidy, `internal/web/saves.go`, `import.go`, `worldimport.go`, `templates/saves.html`, `import.html`, `locales/*/worlds.json`, their tests and e2e specs | #1370 #1376 #1397 #1399 | A save can be deleted, after a snapshot, never the running one; names over 100 characters or with control characters are refused on every path; Import shows field errors and drops the staged file; the tidy credits the user. |
| E. Snapshots and rename | builder | Opus, medium | Todd-Desktop-2 | `internal/web/snapshots*.go`, `restore*.go`, `worlds.go`, `templates/snapshots.html`, `snapshotbulkdelete.html`, `restore.html`, `worlds.html`, `locales/*/snapshots.json`, their tests, `e2e/tests/worlds-steady.spec.ts` and the snapshot specs | #1398 #1401 #1408 | Bulk select works past 1,500 snapshots with no resend prompt; the restore page's size matches the lists; the rename keeps the scroll and its test passes. |
| F. MCP, API and telemetry | builder | Opus, medium | pve1-dev | `internal/web/mcp*.go`, `apiopenapi.go`, `newmap.go`, `settings.go`, `settingsform.go`, `internal/telemetry/`, their tests | #1385 #1389 #1390 #1391 #1392 | `set_new_map` takes every setting the page does; detached work shows until it ends; tool faults count as errors; the OpenAPI document has `servers` and a license; a half-saved confirmation names the saved file. |
| G. Players, accounts, schedule, audit, startup | builder | Opus, medium | pve1-dev | `internal/web/players.go`, `serverplayers.go`, `playeraction.html`, `internal/saveplayers/`, `account.go`, `internal/factorioaccount/`, `templates/account.html`, `internal/schedule/`, `internal/notify/`, `internal/web/auditlog.go`, `templates/auditlog.html`, `internal/config/`, the Unraid template, `locales/*/players.json`, `account.json`, `audit.json`, `notify.json`, their tests and e2e specs | #1367 #1371 #1372 #1377 #1395 | Each ruling above holds with a test; the audit log exports CSV and sorts its menu by the shown words. |
| H. Test and asset upkeep | builder | Sonnet, high | linux-dev | `internal/fakegame/`, `internal/web/undo_failed_mods_test.go`, the e2e slicing in `Makefile` and `e2e/`, `internal/web/static/flags/` | #1406 #1407 #1411 | The crash loop is armed by a hook, not a poll; slice files match exactly; the Spanish flag is near the others' size and still looks right. |

Reviews as each lands: code-reviewer on all; a11y-reviewer on A, B, C, D,
E and G; security-reviewer on A (#1378 GET to POST), D (save delete,
names, import), F (MCP) and G (startup secret, account token, webhooks);
devops-reviewer on H (Makefile). Then one integration review on the epic
head, the real-game check (mods, saves, offline players), and the closing
task, which updates STATUS's lists, folds the rulings into SPEC.md and
deletes this plan.
