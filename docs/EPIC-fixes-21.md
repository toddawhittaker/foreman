# Fixes batch 21: hand-test findings on the fixes-20 trial

Branch `epic/fixes-21`, cut on 2026-11-28 from `epic/fixes-20` at `23a2f008` (fixes-20's PR #1044 is not merged yet; `main` is merged in once it is). The fold task (F) deletes this file.

The play-time loss after a restart is fixed inside fixes-20 (a likely regression from #1061), not here.

## Decisions (2026-11-28)

1. **Deleted worlds: "Delete for good" is a red danger button, with a trash icon and its words, at the end of each world panel's title row**, so it reads as acting on the whole world, not on one snapshot.
2. **Bulk actions on Deleted worlds.** Tick worlds, then act on all ticked: **Restore** brings each back from its newest remaining snapshot (normally "Before delete"); **Delete for good** removes each. One confirmation page lists them all; one failure does not stop the others, and each result is listed.
3. **Back where you started.** An action that today lands on another page returns to the page it started from: a restore from Deleted worlds returns to Deleted worlds; Undo of a mod change returns to the Mods tab or Server page it was pressed on. Other such cases are to be found and fixed the same way (task B audits every redirect).
4. **The way onward goes in the toast, as a link** ("Restored Second. Open Second"), not in a message in the page header. Every success toast, with or without a link, now stays **15 seconds** before it closes itself (was 8), and still waits while the pointer or keyboard focus is on it, so a keyboard user who reaches the link keeps it. Error toasts still stay until closed. This changes DESIGN 6's "no action slot" rule for links only; buttons stay out of toasts.
5. **Toasts:** a new toast appears under the ones already shown; when one closes, those below it slide up into its place. The slide is skipped under `prefers-reduced-motion`.
6. **Nothing moves** (standing rule): ticking an optional or recommended mod must not shift the review page's right column, even for a frame.

## Tasks

| Task | Owner, model | Machine | Files it may touch | Fixes |
| --- | --- | --- | --- | --- |
| **Wave 1** (from `23a2f008`) | | | | |
| A. Toasts: slide-up and link toasts | ui-designer, Opus, medium | pve1-dev | `static/toast.js`, `templates/toast.html`, `css/shell.css` (toast rules only), DESIGN 6 "Toasts", `e2e/tests/shell-toast.spec.ts`, `internal/web/toast*.go` and tests | decisions 4, 5 |
| B. Back where you started | builder, Opus, medium | linux-dev | the restore and Undo handlers (`internal/web/snapshots*.go`, `restore*.go`, `serverresults.go`, `mods.go` Undo paths), any other handler whose redirect leaves the starting page (listed in the PR), their toasts' words in `internal/i18n/locales/*/` (new keys only), their specs; not `deleted.go`/`deleted.html` (task C) | decision 3 (single restore and Undo), audit |
| D. Mod review flicker; Generate step 2 cards | ui-designer, Opus, medium | Todd-Desktop-2 | `templates/modplan.html`, `templates/mods.html` (layout of the search and plan cards only), `static/modplan*.js` / the plan redraw script, `css/pages/mods.css`, `css/forms.css` (confirm layout rules only), DESIGN 8.11, `e2e/tests/mods-review-layout.spec.ts`, `generate-mods-step.spec.ts`, `mods-layout.spec.ts` | decision 6; Generate step 2 with no mods: "Mods matching" and Plan cards the same size, their blue parts aligned |
| E. Import upload radio scrolls to the bottom | builder, Sonnet, high | pve1-dev (after A) | `templates/import.html` (upload form only), `static/import.js`, `e2e/tests/import.spec.ts` | choosing "Turn Space Age off" must not scroll the page |
| **Wave 2** (from the epic head after A and B) | | | | |
| C. Deleted worlds: red button, bulk Restore and Delete for good | builder, Opus, medium | linux-dev | `templates/deleted.html`, new bulk confirmation template(s), `internal/web/deleted.go` and tests, `internal/world` only if a bulk helper is needed, `css/pages/worlds.css` (deleted page rules), `internal/i18n/locales/*/worlds.json` (new keys), `e2e/tests/delete.spec.ts` or a new `deleted-bulk.spec.ts`, SPEC 5.10, DESIGN for the page | decisions 1, 2, 3 (restore from Deleted worlds returns there, with a link toast) |
| **Last** | | | | |
| F. Fold | orchestrator | linux-dev | `docs/STATUS.md`, SPEC/DESIGN cleanup, delete this file | |

Reviews per task as it lands (code-reviewer always; a11y-reviewer for A, C, D, E; security-reviewer for C, since it deletes files). Real-game check: restore paths (B, C) with `TestRealGame*Restore*`/snapshot tests on 2.1.

## Left out

- Hover highlight on "Details" rows (declined).
- Telemetry (#1058) and the console test near its time cap (#1063): separate.
