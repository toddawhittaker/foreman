# 0044. Navigation: a top bar and tab rows at every width

- **Status**: Accepted
- **Date**: 2026-11-27
- **References**: SPEC.md sections 17.10 and 17.18; DESIGN.md section 6, "Shell". Supersedes ADR 0028.

## Context

ADR 0028 put the four areas and each area's pages in a product rail on
the start side from 64rem, with a status strip across the top, and tab
rows only below 64rem. So the same lists had two drawings and two places,
and a wide screen gave a column to navigation that a page could use.

## Decision

The shell is one top bar over `main` at every width: the wordmark as the
home link, the four areas (Server, Worlds, Snapshots, Settings) as tabs,
the live world and its state, and the user menu. An area's or a world's
own pages are a tab row (`nav.subnav`) under the page title, also at
every width. There is no side column. The rest of ADR 0028 stands: no
page has an in-page list of its own sections, a page too long to read
whole is split into sub-pages, and pages under Worlds open with a full
breadcrumb. The markup is in `layout.html` and the drawing in
`shell.css`; this changed in 28735d7b.

## Consequences

- Navigation has one drawing and one place on a phone and a wide screen,
  and every page gets the full width of `main`.
- The top bar must fit four tabs and the menu; below 64rem the menu wraps
  to a second row, and the bar is pinned only while it is one row.
- Below 40rem a tab row becomes an even grid of 44 px cells, so every
  label shows whole without a column beside the page.
- Rejected: keeping the rail from 64rem. It kept two layouts to test and
  left most of a wide page empty beside it.
