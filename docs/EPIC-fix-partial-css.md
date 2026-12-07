# Fix batch: shared partials' CSS

Branch `epic/fix-partial-css`, cut from `main` at 37f67773. It finishes the
rule that a page part styles only its own page (SPEC 17.23, docs/WORKFLOW.md
"Where CSS goes", ADR 0038). The documentation pass found that some partials
shared by several pages keep their rules in one page's part, as the drop zone
did until #1506. The lanes build on #1506's head, since it moves the drop
zone into forms.css.

## Scope and rulings

- Every rule that styles a partial included by pages from more than one page
  part moves into a shared part: an existing one where the partial is that
  part's component, or a new part named for the component, added to
  `internal/web/stylesheet.go` in the components layer. Rendered pixels stay
  the same on every page that includes the partial, in every state, both
  themes, desktop and 320 px; a real visual change is reported, not made.
- The guard then catches it: a class that a partial shared by more than one
  page part uses may not be defined only in one page part.

## Tasks

| Task | Owner, model | Machine | Files it may touch |
|---|---|---|---|
| M. The mod portal partials (`modportal.html` and what it defines: the plan panel, the search hits) | ui-designer, Opus medium | Todd-Desktop-2 | `pages/mods.css`, a new or existing shared part for them, their templates' class names, one line in `stylesheet.go` |
| G. The map generation form and the Generate flow steps (`mapgenform.html`, `genflowsteps.html`) | ui-designer, Opus medium | Todd-Desktop-2 | `pages/generate.css`, a new or existing shared part for them, their templates' class names, one line in `stylesheet.go` |
| C. The guard, after M and G | builder, Opus medium | linux-dev | `internal/web/stylesheet_test.go`, DESIGN 11, WORKFLOW "Where CSS goes" |

M and G each add one line to `stylesheet.go`; I resolve that merge. The
closing task is mine: STATUS if it changes, and the plan.

## Checks

The capture tool compares main and each head for every page that includes
the partial. I run `make verify` and the full browser suite on the epic
head, and CI runs once on the epic pull request into `main`.
