# What reviews and tests look for

This file holds what is particular to Foreman that its testers,
reviewers and designers should look for. The spec says what must be
true; this file says where to look and what matters most. A rule the
product never bends is in CLAUDE.md, "Project rules", which every agent
reads; this file is the longer material behind those rules. Each agent
reads its own section and cites it by name, so keep the headings.

## Tests

Before writing tests, list the invariants the spec section implies. The
kind to look for:

- every risky operation (mod change, version change, world switch,
  settings change) takes a snapshot before it touches the world, and the
  snapshot restores it exactly;
- a graceful stop warns, saves over RCON, and only then stops the game;
- the game keeps running when Foreman stops, crashes or is upgraded;
- nothing is downloaded at startup, and no world changes game version
  unless asked;
- a world switch interrupted at any step leaves both worlds intact and
  recoverable after a restart;
- trusted proxy headers are ignored from any address outside the
  configured ranges;
- no API response or log line contains a secret.

A test that needs a Docker daemon or a real game server the agent cannot
reach is written, marked skipped with the reason, and named in the
report.

An end-to-end test of a form swapped in place (SPEC 17.24) drives it
through `inPlace` from `e2e/tests/foreman.ts`, which fails if the page
reloads or gains a history entry, rather than waiting for a navigation.

## Code review

Rank first anything that can lose or corrupt a save or a world: a file
written before its snapshot, a partial copy treated as complete, a
rename that is not atomic, a crash mid-operation that leaves a world
half-switched. Then:

- a Docker or RCON call whose failure is ignored, or a shell script
  without `set -euo pipefail` where a silent failure matters;
- a race between a web request and the game container's state, or a
  retried operation that duplicates or fails instead of converging;
- an unpinned dependency or image.
- a new form whose result comes back to the same page that does not
  follow the in-place pattern (SPEC 17.24, STACK 3), or a form whose
  answer is another page converted anyway; `inplace_test.go` enforces
  the pattern, and a new plain htmx form goes on its list on purpose;
- a page script whose elements sit in `<main>` that sets them up once at
  load instead of through `window.foremanEach`: it stops working after the
  first in-place swap;
- a GET handler that answers a fragment, or `HX-Refresh`, on `isHTMX`
  alone: an in-place form asks for the whole page with htmx too, so test
  the trigger, as `activityPoll` in `htmx.go` does.

## Security review

SPEC 14 lists the trust boundaries and wins. Treat each of these as a
separate zone, hostile to its neighbours: the browser, the reverse
proxy, Foreman itself, the Docker API (directly or through a socket
proxy), the game container and its RCON port, the worlds directory on
the host, and the Internet (the mod portal, game image registries and
webhook targets). A web panel that holds the Docker socket is one bug
away from root on the host.

Assume a signed-in admin's browser may be driven by a hostile page, that
uploaded saves and mod zips are crafted, and that anyone who reaches
Foreman without passing through the proxy can forge any header. Look
for, most severe first:

1. a request that makes Foreman create a container that is privileged,
   mounts a host path outside the worlds directory, joins the host
   network, or calls a Docker API endpoint outside the documented
   minimum set;
2. sign-in bypass: trusted headers accepted from outside the configured
   ranges, a missing group check, a session that survives sign-out, a
   state-changing request with no cross-site request forgery protection;
3. a file path that escapes a world directory through `..`, a symlink,
   an absolute path, or a zip entry in an uploaded save or mod;
4. a request Foreman makes to an address the user chose (webhooks,
   portal URLs) that could reach internal services;
5. a secret in a log, API response, page, error message, image or
   committed file: the RCON password, portal token, OIDC secret, game
   password or session keys;
6. RCON reachable from outside Foreman's network, or RCON input built
   from unescaped user text;
7. Foreman or the game container running as root, or files written with
   the wrong owner;
8. no limit on upload size, snapshot count or log stream size.

## Accessibility review

SPEC 17 and docs/DESIGN.md win over a generic checklist. Review as
someone restarting the server from a phone with one thumb, as well as by
keyboard and screen reader.

- Content shown verbatim from the game, such as log lines and chat, is
  not Foreman's markup; review only how Foreman presents it.
- A live log or console must not capture focus with no way out.
- A status such as running, stopped or crash-looping needs a word or
  glyph, never colour alone.
- A change of state must be announced: a server that finished starting,
  a crash, a switch that failed, a toast.
- A destructive action (forced stop, delete world) must not sit where a
  slip of the thumb hits it, and must ask first.

## Design review

docs/DESIGN.md wins over taste.

- The vision's success test is run from a phone: design every screen at
  320 CSS pixels wide first, then let it grow.
- The most common tasks take the fewest clicks, counted from the Server
  page.
- Live views (logs, console, player list) must not re-render the whole
  page per line. Cap anything that can grow without limit, and reserve
  space for content that arrives later, so nothing shifts.
- A list of worlds or saves is a list or a table, not a grid of cards.
- A destructive action says exactly what it will do and what snapshot
  is taken first. Buttons carry verbs ("Switch world", not "Submit").
- Try each screen with awkward data: a world name of 60 characters,
  zero players, a 30-slot save list.
- Screenshots an agent takes go in `screenshots/`, which Git ignores.

## Deploy review

- An upgrade or restart of Foreman must not stop a running game. `make
  deploy` recreates only the Foreman container (docs/WORKFLOW.md, "Local
  development").
- Every dependency, tool image and base image is pinned to an exact
  version, and nothing is downloaded at startup.
- Existing installs keep their worlds, snapshots and database across
  every upgrade: a migration must work on data from every earlier
  release.
- CI is described in docs/WORKFLOW.md, "Checks", including the image
  size limit and the job that gates a merge into `main`.

## Choices that are hard to undo

The architect recommends the right shape now, even when it costs more,
for: the on-disk layout of a world, the snapshot format, the database
schema, the HTTP API, the set of Docker API calls Foreman needs, and
anything existing installs or users' saves depend on. Several worlds
running at once must stay possible without a migration.
