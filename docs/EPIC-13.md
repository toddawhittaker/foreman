# Epic 13: results without a reload (#1096)

Branch `epic/13-boost`, cut from main
38e39f3edc1edbc8171fc0324e3e42a909c099f4. This plan lives only on the
epic branch; the closing task folds its lasting rules into SPEC.md,
STACK.md, DESIGN.md and an ADR, then deletes it.

## Goal

A form whose result comes back to the same page swaps that page's
`<main>` in place instead of reloading: no flash, no new back-button
entry, and the toasts on screen stay. Each form is converted on its own,
in its template. Handlers keep their 303 redirect; htmx follows it, takes
the page it lands on, and swaps `#main`. A form whose answer is another
page stays a plain post with a full load, because a new page should add a
history entry. Without script, every form works exactly as today.

## Rulings

1. **Per form, not hx-boost.** Boost (with head-support for cross-page
   swaps, a server history helper and boosted links) was planned and
   dropped: it needed machinery on every page to make one switch work
   everywhere. Converting forms one by one is explicit, and a targeted
   `hx-post` pushes no history entry.
2. **One pattern for every converted form:**
   `hx-post="X" hx-select="#main" hx-target="#main" hx-swap="outerHTML"
   hx-sync="this:drop" data-in-place`, where `X` equals `action`. A
   converted form holds no other `hx-` element, or carries
   `hx-disinherit="*"`. A Go test pins the pattern and keeps the plain
   forms free of `hx-post`.
3. **`#main` is the region** for every converted form. Few pages have
   smaller region ids, and on the Server page swapping `#main` reconnects
   its live stream with the new page's toast sequence, as a reload does.
4. **Toasts survive the swap through `toast.js`.** `#toasts` sits inside
   `<main>`, so `hx-select-oob` cannot be used with a `#main` swap (htmx
   applies it first, then the swap removes the live region). Instead,
   `htmx:beforeSwap` notes the toasts still showing and `htmx:afterSwap`
   appends them to the new `#toasts` after the answer's own, marked
   `data-carried`, timers intact. One de-duplication function (by key or
   words) serves this and the session-storage carry.
5. **The session-storage carry stays** for the full loads that remain
   (theme switch, uploads still plain, GET filters, live.js's reload
   after a switch). The closing task decides whether it can go.
6. **Answers that are not 2xx swap for marked forms only.** A new
   `static/swap.js` handles forms with `data-in-place`: status 400 and up
   swaps (field errors, refusals, error pages show in place); an answer
   redirected to another path does `location.assign` instead; an answer
   missing `#main`, or no answer at all (`htmx:sendError`), shows an
   error toast from a `<template>` in `layout.html` (one new catalogue
   key in eight languages) and is never resent. The global
   `responseHandling` is unchanged, so the existing targeted users
   (`generate.js`, `log.js`, `modsearch.js`, `listmotion.js`, `toast.js`)
   behave as before.
7. **Server changes, three:** `worlds.go` (and `mods.go` when uploads
   convert) answer the activity poll's fragment or `HX-Refresh` only for
   the poll itself, through a new `activityPoll(r)` in `htmx.go`
   (`HX-Trigger` equals the polling element's id); `apitokens.go` stops
   skipping the token banner for htmx requests. `identity.go`'s
   expired-session `HX-Redirect` stays.
8. **Page scripts set up per element.** `window.foremanEach(selector,
   setUp)` in `text.js` runs `setUp` once per element, now and on each
   `htmx:load`. Scripts inside a swapped `<main>` that set up only once
   today use it: `copy.js`, `ticks.js`, `schedule.js`,
   `settingsdraft.js`, `factorymap.js`, `viewer.js`.
9. **Focus, double submits, busy.** htmx returns focus to the element
   with the same id, and a later `[autofocus]` (the error summary) wins;
   if focus ends on `body`, `swap.js` focuses `#main` without scrolling.
   Every converted submit button gets a unique id. While the request
   runs, the pressed button has `aria-busy="true"`, which draws the
   existing ring (`buttons.css`), and stays enabled so it keeps focus.
10. **Uploads convert, with a progress bar.** The four same-page uploads
    (`favorites.html:83`, `saves.html:79`, `mods.html:233`,
    `modplan.html:258`) convert last, with a `<progress>` fed by
    `htmx:xhr:progress`, because a background upload otherwise shows no
    progress at all. Uploads whose answer is another page stay plain.
11. **Stay plain:** language, theme, sign-out, sign-in and setup; the
    token banner's Renew (it is on every page, including Generate, whose
    unsaved edits a `#main` swap would lose); the zip export; GET filter
    and search forms; every confirm page and review page; forms that
    create a world or go to the next step; the failure-fix forms; the
    design page demos.

## Tasks

| # | Task | Agent, model | Files it alone edits | Wave |
|---|---|---|---|---|
| T0 | Shared pieces and the pilot (World page Rename) | builder, Opus medium | `static/swap.js` (new), `layout.html`, `toast.js`, `text.js`, `copy.js`, `htmx.go`, `worlds.go`, `apitokens.go`, the new key in the eight locales, `inplace_test.go` (new), `world.html:193` only, `e2e/tests/inplace.spec.ts` (new) | 1 |
| B1 | Server, World and the worlds list | builder, Opus medium | `server.html`, `world.html`, `worlds.html` | 2, from T0's verified head |
| B2 | World tabs: saves, snapshots, factory map | builder, Opus medium | `saves.html:38`, `snapshots.html`, `allsnapshots.html`, `factorymap.html`, `ticks.js`, `factorymap.js`, `viewer.js` | 2, from T0's verified head |
| B3 | Foreman settings: tokens, schedule, general, public mods, users, account | builder, Opus medium | `apitokens.html`, `schedule.html`, `generalsettings.html`, `publicmodssettings.html`, `users.html`, `account.html`, `schedule.js` | 2, from T0's verified head |
| B4 | Game settings and favorites | builder, Opus medium | `settings.html`, `favorites.html:49`, `settingsdraft.js` | 2, from T0's verified head |
| B5 | Same-page uploads with a progress bar | ui-designer, Opus medium | `favorites.html:83`, `saves.html:79`, `mods.html:233`, `modplan.html:258`, `dropzone.js`, `mods.go`, the progress bar's CSS in its shared component file, its catalogue key | 3, after B2 and B4 |
| C | Closing task | builder, Opus medium | SPEC.md (new 17.24, Epic 13 in 18), DESIGN.md 5, 6 ("Toasts") and 7.1, STACK.md 3, an ADR on why hx-boost was rejected, STATUS.md, `e2e/shard-times.json`; deletes this plan | last |

Each batch also owns the e2e specs for its pages. B1 to B4 touch
different files and run in parallel from T0's head. B1 lands first,
because Start is in the setup of about 25 specs; the others merge the
epic branch in after it. A failing spec for a page no batch changed is
a fix task of its own.

## Checks

- Per task: docs/WORKFLOW.md, "Checking a task pull request", with the
  specs for every page whose template or script changed.
- `inplace.spec.ts` (T0, extended by each batch): `history.length`
  unchanged after a converted submit; a mark set on `window` survives it
  (no reload); toasts on screen stay; a 4xx answer swaps and the error
  summary takes focus; the pressed button is busy during the request; a
  send error shows the error toast. The 33 no-script spec files stay as
  they are and must pass.
- Reviews: code-reviewer on every task; a11y-reviewer on every task
  (focus after a swap, the busy mark, with a screen reader on T0 and
  B1); security-reviewer on T0 (`htmx.go`, `apitokens.go`, the headers
  the server reads).
- Real-game check: B1 converts Start, Snapshot and Cancel stop on the
  Server page, so the browser tests that drive them run against a real
  `factoriotools/factorio` container (docs/WORKFLOW.md, "Real-game
  check").
- Hand test on the trial deployment before the epic pull request.

## Left out

- hx-boost, boosted links, and swaps across pages.
- Animating rows that a swap now changes in place (unarchive, unban,
  token rows); a follow-up issue.
- The failure-fix forms on the Server page.
- Removing the session-storage toast carry, unless the closing task finds
  nothing left uses it.
