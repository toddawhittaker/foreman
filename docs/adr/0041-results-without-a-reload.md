# 0041. Results without a reload: per-form targeted htmx, not hx-boost

- **Status**: Accepted
- **Date**: 2026-12-01
- **References**: SPEC.md sections 17.21 and 17.24; STACK.md section 3;
  DESIGN.md sections 5, 6 ("Toasts"), 7.1 and 7.10; issue #1096

## Context

Every form posted and redirected, so its result loaded the whole page
again, even when the result came back to the page it was sent from. Each
such post added a history entry, so Back stepped through results instead
of pages. The toasts on screen were thrown away, and only came back
through a session-storage carry. The page flashed while it loaded, and
focus started again at the top. Forms had to keep working without script,
and handlers had to keep their 303 redirects.

I weighed three ways to update a same-page result in place:

1. **hx-boost with the head-support extension.** Boost every link and
   form, and swap whole pages, head included. It needed a server-side
   helper for history, an audit of every handler that answers htmx
   requests differently, a global swap hook, head merging, and re-running
   each page's scripts on every page. That is machinery on every page to
   make one switch work everywhere.
2. **A smaller boost**, of forms only, with `HX-Redirect` for answers that
   are another page. Less machinery, but still a global switch, with every
   form opted in at once and the cross-page answers handled by a header
   each handler would have to send.
3. **Per-form conversion.** Mark each same-page form with a targeted
   `hx-post` that swaps `<main>`, and leave every other form and link as a
   plain load.

## Decision

Forms are converted one by one. A form whose answer is the same page
carries `hx-post` equal to its `action`, `hx-select="#main"`,
`hx-target="#main"`, `hx-swap="outerHTML"`, `hx-sync="this:drop"` and
`data-in-place`. Its handler keeps its 303 redirect; htmx follows it and
swaps `#main` from the page it lands on. `static/swap.js` handles every
marked form: a refusal swaps in place, an answer on another page loads
that page, an answer that is not a page shows an error toast, and only one
in-place post runs at a time. `toast.js` moves the toasts on screen into
the swapped page. A form whose answer is another page stays a plain post.

I chose this because it is explicit: each converted form says so in its
template, and a test can check it. A targeted post pushes no history
entry, so no history helper is needed.

## Consequences

- Each new same-page form must follow the pattern; `inplace_test.go`
  fails on a form with `hx-post` that is neither marked nor on its list of
  forms that redraw one part of their page.
- A page whose scripts were written for full loads needs to set up its
  elements through `window.foremanEach`, or they stop working after the
  first swap.
- A GET handler must not answer every htmx request with a fragment, since
  an in-place form now asks for the whole page with htmx too; it tests the
  trigger, as `activityPoll` does.
- Links and cross-page forms still load whole pages, with their history
  entries, and the session-storage toast carry stays for them. A later step
  toward an app that never reloads would boost them, building on the
  pieces here (`swap.js`, the toast move, `foremanEach`) rather than
  replacing them.
