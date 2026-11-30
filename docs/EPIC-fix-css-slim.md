# Fix batch: CSS slim-down and the last debt items

Branch `epic/fix-css-slim`, cut from main f5aa87e7 (the code audit
follow-up batch's merge, #1218).

This batch takes #1017 (slim the stylesheet by at least 10% without
hurting the design) and the three items the follow-up batch left open:
the last item of #1175 (three texts written twice), the last item of
#1176 (the large view out of `preview.js`) and the rest of #1111 (three
e2e tests on Foreman's own clock). Every task here is a refactoring: it
changes how the code is built, not what it does, except that parts 2 and
3 of #1017 may move things by a few pixels.

The stylesheet has 15,871 lines today. Done means at most 14,271 (10%
fewer, #1017).

## Rulings

- **Heading icons go.** Section titles inside a page ("Players", "Game
  log", "Installed mods", "Saves") stand on type alone, as they have since
  the v3 design climb. The 20 heading `--icon` rules, the heading mask and
  the `content: none !important` override that hides them are deleted,
  and DESIGN.md stops naming icons before section headings. Icons in the
  top bar, tabs, buttons, row kinds and empty states stay. No pixels
  change.
- **#1111: the three server-clock tests keep `@slow`.**
  `server-live-ops.spec.ts` 248 and 262 and `server-invariants.spec.ts`
  99 wait on Foreman's restart scheduler and monitor, which the browser's
  fake clock cannot move. A test hook for the server's clock would put a
  test-only path in the shipped binary (the e2e suite runs that binary)
  to save about 2 test-minutes and about 15 s of CI wall time. Not worth
  it. Their `@slow` comments already give the reason; the issue closes
  with this ruling.
- **How the CSS is checked.** One capture script takes full-page
  screenshots of every page in both themes at 1920 and 390 px, in the
  main states, always on Todd-Desktop-2 so fonts render the same. Part 1
  (tasks A and D) must show a pixel diff of zero against the baseline
  taken at the plan's merge commit. Parts 2 and 3 (tasks E and F) get a
  side-by-side page with a "Look at:" note per page, which I review
  before the epic pull request.

## Tasks

Machines: linux-dev runs the orchestrator and the heavy checks, and no
task agent. pve1-dev takes tasks whose checks are Go tests only.
Todd-Desktop-2 takes the tasks with browser tests and every capture.
Every task runs only checks that finish in under 3 minutes
(docs/WORKFLOW.md, "Checks").

### Wave 1 (all start from the plan's merge commit)

| Task | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|
| A. CSS part 1a: dead rules, and a check that keeps them out | builder | Opus, medium | Todd-Desktop-2 | `internal/web/static/css/**`, `internal/web/static/factorymap.css`, `internal/web/stylesheet_test.go`, DESIGN.md lines that name heading icons; the capture script in the shared scratch folder, not the repository | #1017 | Baseline captures taken at the plan commit. A new test in `stylesheet_test.go` fails on a class or id selector that no template, script or Go file uses, with a short documented list for names built at run time (`state--`, `lamp--` and the like). Every rule it finds is deleted, plus the old page-header rules (`.page-head`, `.page-head--row`, `.title-row` and children, in `shell.css` and `pages/worlds.css`) and the heading icons (ruling above). Pixel diff zero. |
| B. #1175: build three texts once | builder | Opus, medium | pve1-dev | The Go files and templates that write the General trim lines, the settings preview notes and force stop's "disconnected" sentence, and the tests that pin them (#1143); the PR lists them | #1175 | Each text is built in one Go function that both the page and the MCP tool use; the template prints it. The pins from #1143 still pass unchanged apart from their call sites. Every language renders the same text as before. |
| C. #1176: the large view in its own file | builder | Opus, medium | Todd-Desktop-2 | `internal/web/static/preview.js`, a new `internal/web/static/largeview.js`, the templates that load `preview.js`, and any Go file that lists the scripts | #1176 | One shared state object replaces the about 40 names the large view shares with the rest of `preview.js`; the large view moves to `largeview.js` and talks to `preview.js` only through that object and named functions. The Generate preview, large view and star map specs pass unchanged. |

### Wave 2: the rest of the CSS, one after another (each starts from the verified head of the one before)

| Task | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|
| D. CSS part 1b: one copy of each repeated rule | builder | Opus, medium | Todd-Desktop-2 | `internal/web/static/css/**`, `internal/web/stylesheet_test.go`, templates only to add a shared class where a page copied its recipe | #1017 | One shared visually-hidden rule replaces its about 13 copies; `pages/mods.css`'s copy of `.row-menu__item` goes; rules that repeat the same declarations for the same thing merge (not those that only look alike; watch the cascade order). Comments that restate the code or cite issue numbers go; comments that say why stay, citing DESIGN sections. Pixel diff zero. |
| E. CSS part 2: pages stop restyling shared parts | ui-designer | Opus, medium | Todd-Desktop-2 | `internal/web/static/css/pages/*.css`, `internal/web/stylesheet_test.go` (`pageRestylesToFix`), and the shared part files only where a variant becomes a named modifier | #1017 | Page rules that restyle buttons, `.actions`, fields, hints, badges and row menus without a real design difference are deleted, and each one fixed deletes its line in `pageRestylesToFix`. The deliberate variants #1017 names stay. Small pixel moves only, listed per page for the side-by-side. |
| F. CSS part 3: four shared layout pieces | ui-designer | Opus, medium | Todd-Desktop-2 | `internal/web/static/css/**`, the templates that use the classes it replaces, and the specs that select by those classes | #1017 | One shared wrapping row, one title-and-actions row, one preview-beside-settings layout and one sticky foot bar (`.form-foot`) replace the copies #1017 lists. Small pixel moves only, listed per page. |

After F lands: the side-by-side for Todd, then the integration review
(code-reviewer for how the tasks fit and for dead code left behind,
a11y-reviewer on the CSS changes in both themes and at 320 px), then its
fixes.

### Closing task

| Task | Owner | Model | Machine | Files it may touch | Issues | Done when |
|---|---|---|---|---|---|---|
| G. Close the batch | builder | Sonnet | pve1-dev | `docs/STATUS.md`, `docs/DESIGN.md`, `docs/WORKFLOW.md`, this plan | #1017, #1175, #1176, #1111 | STATUS has the batch's section from the task PR bodies, with the final line count and the #1111 ruling; the plan's lasting rules move to DESIGN or WORKFLOW; this plan is deleted. |

## Left out

- One shared page grid and one shared phone-table layout: #1017 leaves
  them out on purpose, because unifying them would move breakpoints and
  side-column widths.
- Page-only visuals (Generate's map, large view and star map; the Server
  terminal, log and gauges; the Mods plan steps; the Worlds dropzone and
  import cards).
- #1096 (htmx boost) and #1058 (telemetry): features, each its own epic.
