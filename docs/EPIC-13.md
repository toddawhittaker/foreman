# Epic 13: answers swap in place (#1096)

Branch `epic/13-boost`, cut from main
38e39f3edc1edbc8171fc0324e3e42a909c099f4. This plan lives only on the
epic branch; the closing task folds its lasting rules into SPEC.md,
STACK.md, DESIGN.md and an ADR, then deletes it.

## Goal

Every same-origin form and link swaps its answer into the page through
htmx's `hx-boost`, instead of loading the whole page again. A result on
the same page adds no back-button entry; a new page adds exactly one.
Toasts on screen stay. Without script, every page works exactly as
today (the 33 no-script spec files stay as they are).

## Rulings

1. **Cross-page answers swap in place** through htmx's head-support
   extension 2.0.5 (`dist/head-support.min.js`, SHA-256
   `86e59ae1048bf02fb31a5842b4b559a1058b4c3ff190c258530ecb94f9fa6d56`),
   vendored and pinned beside htmx 2.0.11 and the SSE extension. Not
   rejected lightly: an `HX-Redirect` full load for cross-page answers
   was smaller, and loading every page script from `layout.html` needed
   no new dependency.
2. **Forms and links are boosted.** `<body hx-boost="true">`; anything
   that must load the whole page carries `hx-boost="false"` with a
   comment that says why.
3. **The whole body swaps**, not only `#main`. `#announcer` and `#alerts`
   are kept with `hx-preserve`. Every boosted answer is normalised in
   `htmx:beforeSwap`: target `body`, no select, `innerHTML`, settle 0,
   so an inherited `hx-target` or `hx-select` (`modplan.html:79`) cannot
   leak into it, and scripts set up before the first paint.
4. **The server decides history at render time.** A helper in `htmx.go`,
   called from `Renderer.Render`, answers a boosted GET with
   `HX-Replace-Url` when its path equals the path of `HX-Current-URL`,
   and with `HX-Push-Url` otherwise. A page drawn by a POST answers
   `HX-Push-Url: false`. A GET filter or search form on the same page
   replaces, so a search adds no entry. None of the 74 redirect sites
   changes.
5. **`isHTMX` ignores boosted requests**: it returns false when
   `HX-Boosted` is set. Each of its 20 call sites is checked. The
   expired-session `HX-Redirect` in `identity.go` stays for every htmx
   request.
6. **Back is a full load.** `historyCacheSize: 0` and
   `refreshOnHistoryMiss: true` in the `htmx-config` meta tag, so no
   page HTML is kept in session storage.
7. **Scripts run once per document.** `htmx:removingHeadElement` is
   cancelled for scripts, so a script that leaves and comes back is not
   run twice. Per-element set-up goes through one helper,
   `window.foremanEach(selector, setUp)` in `text.js`, which runs on load
   and on each `htmx:load`, once per element. Document listeners look
   elements up when the event fires. Nothing waits on
   `DOMContentLoaded`. Anything that polls or streams stops when its
   element leaves the page.
8. **Head merges only for boosted swaps** (`htmx:beforeHeadMerge`), so
   the full-page answers of targeted forms add no head elements.
9. **Toasts are carried in memory.** The session-storage carry in
   `toast.js` is removed. On a same-page answer the live toast nodes go
   back into the new `#toasts` under the page's new toasts, timers
   intact; a cross-page answer drops them, as today. A boosted submit
   that cannot reach the server shows an error toast from a template in
   `layout.html` (one new catalogue key in all eight languages) and is
   never resent.
10. **Error answers swap** for boosted requests only: status 400 and up
    sets `shouldSwap` and clears `isError` in `beforeSwap`. The global
    `responseHandling` is unchanged, because the targeted forms rely on
    it.
11. **Focus and scroll.** `[autofocus]` wins. Same page: the scroll stays
    and focus returns to the control with the same id, else `#main`
    without scrolling. Cross page: scroll to the top and focus `#main`
    without scrolling.
12. **Busy and double submits.** While a boosted request runs, the
    pressed button shows the existing turning ring
    (`buttons.css`) with `aria-busy` and keeps its label;
    `hx-sync="this:drop"` drops a second submit.
13. **Uploads are boosted** and show a progress bar from htmx's upload
    progress events, in the form's own space, styled per DESIGN.md.
14. **Live pages reconnect once per swap.** The SSE extension closes the
    old stream and opens the new page's; `log.js` closes its own
    `EventSource` when its frame leaves.
15. **Whole-page loads stay** for: the language and theme forms (they
    change `<html>`), sign-out, both sign-in forms and the OIDC start,
    `setup.html`, the world export POST (it streams a zip), every link
    or form that answers with a file, and links that leave Foreman. A
    Go test pins this list.
16. **The Generate leave dialog** listens in the capture phase, so htmx
    cannot send a boosted submit before it asks.

## Tasks

| # | Task | Agent, model | Files it alone edits | Wave |
|---|---|---|---|---|
| 1 | Server: history helper, `isHTMX` and its call sites, the opt-out pin test | builder, Opus medium | `internal/web/htmx.go`, the one call in `render.go`, `identity.go`, the `isHTMX` call sites it changes, their Go tests | 1 |
| T | The invariants as end-to-end tests, marked expected to fail where the code is not there yet | tester, Opus medium | `e2e/tests/boost.spec.ts` (new) | 1 |
| 2 | Client core: vendor head-support, `boost.js`, boost on, opt-outs, toasts in memory, unreachable toast | builder, Opus high | `static/vendor/htmx-ext-head-support.min.js`, `static/vendor/SHA256SUMS`, `layout.html`, `static/boost.js` (new), `text.js`, `toast.js`, `menu.js`, `subnav.js`, `about.js`, the opt-out attributes in the templates of ruling 15, the new catalogue key in `internal/i18n` locales, STACK.md 1 and 3, the `toasts-carry`, `shell-toast` and `toasts-once` specs; removes T's marks it makes pass | 1 |
| 3 | Generate scripts | builder, Opus xhigh | `generateshared.js`, `generate.js`, `preview.js`, `largeview.js`, `viewer.js`, the Generate templates if needed, `generate*.spec.ts` and the preview specs | 2, from task 2's verified head |
| 4 | Other page scripts | builder, Opus medium | `copy.js`, `schedule.js`, `settingsdraft.js`, `settingsraw.js`, `flowmodsettings.js`, `ticks.js`, `design.js`, `modsearch.js`, `toggletip.js`, `factorymap.js`, `log.js`, `listmotion.js`, and the specs of their pages | 2, from task 2's verified head |
| 5 | Uploads: boosted, with a progress bar | ui-designer, Opus medium | `dropzone.js`, `import.js`, the upload form templates (`favorites.html`, `import.html`, `mods.html`, `modplan.html`, `saves.html`), the progress bar's CSS in its shared component file, its catalogue keys, the upload specs | 2, from task 2's verified head |
| 6 | Look and feel: no shift on a first arrival, busy mark, DESIGN.md | ui-designer, Opus medium | DESIGN.md sections 5, 6 ("Toasts") and 7.1; CSS other than task 5's file | 3, after 3, 4 and 5 |
| 7 | Closing task | builder, Opus medium | SPEC.md (new 17.24 "Answers swap in place" and the Epic 13 entry in 18), ADR 0041, REVIEW.md, STATUS.md, `e2e/shard-times.json`; deletes this plan | last |

A failing existing spec goes to the task that owns its page's script; a
failing spec for a page whose script did not change goes to task T's
agent as a fix task.

## Checks

- Per task: docs/WORKFLOW.md, "Checking a task pull request", with the
  e2e specs for every page that loads a changed script. Tasks 1 and 2
  also get security-reviewer (sign-in headers, the request headers the
  server now trusts); every UI task gets a11y-reviewer, including a
  screen-reader pass on focus after a swap.
- New end-to-end checks: `history.length` unchanged after a same-page
  submit and one more after a cross-page one; `page.goBack()` shows the
  earlier page, loaded fresh; a mark set on `window` survives a submit
  (no reload); field errors swap and the summary takes focus; toasts
  stay on a same-page submit; the opt-outs still load the whole page;
  Generate's last step lands on the new world's page with its scripts
  run once; no layout shift on a first cross-page arrival.
- Real-game check: Start, Stop with a countdown, Switch and Snapshot now
  submit through boost and land with an SSE reconnect, so run the
  browser tests that drive them against a real `factoriotools/factorio`
  container (docs/WORKFLOW.md, "Real-game check").
- Hand test on the trial deployment before the epic pull request.

## Left out

- Upload progress for anything but the upload forms.
- Animating list changes on boosted swaps.
- Keeping SSE connections open across same-page swaps.
- View Transitions.
- Converting more forms to targeted answers.
