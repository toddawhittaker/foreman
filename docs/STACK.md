# Foreman: stack

*Approved 2026-11-02, changed 2026-12-07.*

docs/SPEC.md says what Foreman does. This file says what it is built with,
why, and what was rejected. Sections are numbered so prompts, commits and
pull requests can cite them. Changing a choice marked "hard to undo" needs
an ADR (decision record) in `docs/adr/`.

## 1. Versions

Every version is pinned exactly, and Foreman's own build, test and runtime
images are pinned by digest (CLAUDE.md, "Project rules"). The game images
the product runs are not pinned here: each world names an exact Factorio
version and runs `factoriotools/factorio:<version>` by tag (SPEC 4.2,
ADR 0005). The files named below are the source of truth; this list
is a copy and goes stale if they change without it.

- Go 1.27.5, set once as `GO_VERSION` in the `Makefile`. `go.mod` states
  only the language minimum, `go 1.27.0` (ADR 0001).
- Build image: `golang:1.27.5-trixie@sha256:523e75d7317f946a01ec5c2be132f9b54a7440a23c82cc1c05410652921e8001`.
- golangci-lint: `golangci/golangci-lint:v2.15.0@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481`.
- Runtime image: `gcr.io/distroless/static-debian13@sha256:4c2cd1dee442c9a99924a378c7c126fac8fef14771579ef567c3f2bdd7a5122a`,
  run as `USER 845:845`.
- Playwright image: `mcr.microsoft.com/playwright:v1.64.1-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f`.
- npm packages in `e2e/package.json`, with `e2e/package-lock.json`:
  `@playwright/test` 1.64.1, `@axe-core/playwright` 4.14.1, `typescript`
  7.0.2 and `@types/node` 26.6.11 (the test fixture starts the binary with
  Node's `child_process`).
- Node: the version inside the Playwright image. It runs only the
  end-to-end tests.
- htmx 2.0.11, vendored as `internal/web/static/vendor/htmx.min.js`; its
  SHA-256 is in `SHA256SUMS` beside it, and a test checks it.
- htmx-ext-sse 2.2.4 (the server-sent events extension for htmx 2.0.x),
  vendored as `internal/web/static/vendor/htmx-ext-sse.min.js`, with its
  SHA-256 in the same `SHA256SUMS`, checked by the same test.
- flag-icons 7.6.0 (MIT licence, npm tarball integrity
  `sha512-hir/PsXwr0EESyizKrXJzmkzpLIMf+1vlNKLqAfvdh+bsU94a7LYWTiubkHKqptGoCPzOUGcm6c4PfC9/BaGSQ==`),
  eight of its 4x3 SVG flags, seven copied unchanged and `es.svg` redrawn
  with a simplified coat of arms to keep it small, into
  `internal/web/static/flags/` for the user menu's language row (DESIGN 6):
  `gb`, `de`, `ru`, `cn`, `fr`, `es`, `pl` and `cz`, with its licence as
  `FLAG-ICONS-LICENSE.txt`. Each file's SHA-256 is in `SHA256SUMS` beside
  them, checked by a test. They are copied from the package, not installed
  as a dependency; nothing is fetched at build or start. The static
  handler serves `.svg` as `image/svg+xml` with a `sandbox` content
  security policy, and does not serve the licence or `SHA256SUMS`.
- Go modules in `go.mod`: `modernc.org/sqlite` v1.63.0,
  `golang.org/x/crypto` v0.59.0 and `golang.org/x/sys` v0.50.0 (direct
  since Epic 2: hardlinks into a snapshot folder, which the standard
  library cannot make relative to an open folder).
- `golang.org/x/text`, direct from Epic 6, for language matching, plural
  rules and number formats (SPEC 22), v0.44.0.
- `github.com/modelcontextprotocol/go-sdk` v1.9.0, direct from Epic 10a,
  for the MCP endpoint (section 8).
- `github.com/coreos/go-oidc/v3` v3.21.0, direct from Epic 11a, for OIDC
  sign-in (SPEC 12.7, section 7). It brings in `github.com/go-jose/go-jose/v4`
  v4.1.9 (indirect), which checks the ID token's signature.
  `golang.org/x/oauth2` v0.38.0 is now direct too (it was indirect): go-oidc
  v3.21.0 needs at least that version, and Foreman uses it for the
  authorization-code exchange and PKCE.
- `golang.org/x/image` v0.48.0, direct from fixes batch 2, to draw the
  demolisher territory labels into a downloaded map preview PNG (SPEC
  5.6): its `font/opentype` rasteriser and the Go Bold font, because the
  standard library cannot draw text. A committed subset of Noto Sans CJK
  SC Bold (OFL licence, 2.5 KB) covers the Chinese labels (ADR 0011).
- `github.com/prometheus/client_golang` v1.25.0, direct from Epic 14, for
  `/metrics` (SPEC 24). It brings in `prometheus/client_model` v0.6.3,
  `prometheus/common` v0.72.0, `prometheus/procfs` v0.22.0,
  `google.golang.org/protobuf` v1.36.12, `cespare/xxhash/v2` v2.3.0,
  `beorn7/perks` v1.0.1 and `munnerz/goautoneg`, all indirect.
  `klauspost/compress` is not compiled in: only the opt-in
  `promhttp/zstd` package imports it, and Foreman does not.
- govulncheck v1.9.0, run by `make vuln`.
- CI: GitHub Actions on the `ubuntu-24.04` runner. Every action is
  pinned to a full commit: `actions/checkout` v7.0.1,
  `actions/setup-go` v7.1.0, `actions/cache` v6.1.0,
  `actions/upload-artifact` v7.0.2
  (`cf430e030ddbb5b0abf93d22962f4752f3646cd9`),
  `actions/download-artifact` v8.0.2
  (`9000827ccba6bdab643e8b6fd33ac0654aef8333`),
  `docker/setup-buildx-action` v4.4.1 and `docker/build-push-action`
  v7.4.0. CI reads `GO_VERSION` and `GO_IMAGE` from the Makefile, so the
  Go pin stays in one place. The release workflow
  (`.github/workflows/release.yml`, Epic 11b, SPEC 14.21) uses the same
  pinned `docker/setup-buildx-action` and `docker/build-push-action`,
  plus `actions/attest-build-provenance` v4.2.2. BuildKit is pinned
  through the buildx driver options as
  `moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c`,
  so a release candidate and its final, built days apart, use the same
  BuildKit. A manual run builds both platforms and builds `linux/amd64`
  twice to show the digests match; it pushes nothing. A `v*` tag runs
  `publish`, `attest` and, for a final tag, `release-page` (ADR 0043).
  Dependabot proposes updates weekly (`.github/dependabot.yml`).
- Game test images, one per supported line (SPEC 10.8), each the line's
  latest patch release, pinned by digest. Earlier patches are not run
  against a real game (my decision, 2026-11-11).
  They are what `make test-game` and the end-to-end checks against a real
  game (`make e2e-game`) run, not what the product runs. The
  `GAME_IMAGE_1_1`, `GAME_IMAGE_2_0` and `GAME_IMAGE_2_1` variables in the
  `Makefile` are the source of truth:
  - `factoriotools/factorio:1.1.110@sha256:6fb9b7bfb12fb51bf668fce7e29cb1e98053f248201e64dfee870ef73b2f31cb`
    (the last 1.1 release);
  - `factoriotools/factorio:2.0.77@sha256:312341f29987b5a6b11f00ba8240192f7564936af9913384d13f7f4c535708ef`;
  - `factoriotools/factorio:2.1.24@sha256:a0c019b7608975a58f1694de54a2326e13a5aa2d123c18f48e5396181e366e28`.

  Foreman runs a world on the plain tag, so the tests run the plain tag too.
  Before a real-game run, `make test-game` and `make e2e-game` check that
  the plain tag on the host resolves to the pinned digest, and refuse with
  a `docker pull` and `docker tag` hint when it is missing or different.
  A tag can be rebuilt upstream (2.1.24 was), which is why the tests pin
  the digest, so a test run is repeatable. The product accepts that risk
  for a world's image (SPEC 4.2). Foreman never downloads an image at
  startup (SPEC 3.7).

## 2. Backend: Go

Hard to undo.

Go builds one static binary. The `1.0.0` image is 13.6 MB compressed on
amd64, and Foreman idles under 70 MiB of memory (62.61 MiB at Gate C). Its standard library covers HTTP, SQL, JSON, zip,
cryptography and structured logging, and handles hardlinks, file times and
atomic renames (SPEC 6.8, 6.9) and the save reader (SPEC 9.9) with no
extra dependencies.

Rejected:

- **TypeScript on Node**: one language for server and browser, but an
  image of 80 to 150 MB, more memory, and a large npm supply chain to pin.
- **Python with FastAPI**: an image of about 100 MB, more memory, and
  weaker type checking.
- **Rust**: the smallest at runtime, but slow builds and costlier changes
  for no need the spec has.

## 3. Frontend: server-rendered HTML with htmx

Costly to undo, but no user data depends on it.

Pages are rendered with Go's `html/template`. htmx updates parts of a page,
and server-sent events (SSE) drive the live pages (SPEC 16.3). htmx and its
SSE extension are vendored into the repository with their checksums and
embedded in the binary, so nothing loads from a CDN (SPEC 3.7). CSS is
hand-written and follows docs/DESIGN.md (SPEC 17.6). There is no build
step. The pages use no JSON API. The only one is the token API (SPEC 23),
which passes each call to the MCP tools (section 8), so its contract is
the MCP tool set.

A form whose result comes back to the same page is swapped in place (SPEC
17.24) by a targeted htmx post, one form at a time: `hx-post` equal to its
`action`, `hx-select="#main"`, `hx-target="#main"`,
`hx-swap="outerHTML"`, `hx-sync="this:drop"` and `data-in-place`.
`static/swap.js` handles every marked form: refusals, answers that land on
another page, failures, one post at a time, the busy button and focus.
Handlers keep their 303 redirect, which htmx follows. `inplace_test.go`
pins the pattern and keeps the other forms free of `hx-post`. A page
script whose elements sit in `<main>` sets them up through
`window.foremanEach(selector, setUp)` (`static/text.js`), which runs once
per element now and on each `htmx:load`, so a swapped-in element is set up
too. Every other form, and every link, loads a whole page, except the
links into the mods plan: over plain HTTP the review page works a plan out
at once only for an htmx request (SPEC 14.10), so each carries `hx-get`
equal to its `href`, swaps the whole `<body>`, so the top bar, status
strip, menus and title are the plan's own (SPEC 16.3), and pushes its
address (`hx-push-url`); the attributes come from one template written
inside the link's tag, `plan-link-attrs` (`components.html`), so
`html/template` escapes them in the tag's own context. A post that opens
the plan answers htmx with `HX-Location` (`goToPlan`), which swaps the
same way; its form's attributes come from `plan-post-attrs`. A page with such a
link also loads the plan page's scripts, and the layout's scripts find
the top bar's elements at each event, as htmx's Back and Forward bring
the whole `<body>` back too. A page script that sets itself up once, as
Generate's step 3 (`generate.js`) does, ties its listeners on `document`
and `window` to the page's form and drops them once the swap takes the
form away, and loads the page anew when Back brings it back.

Rejected:

- **A single-page app** (Svelte or Preact, built with Vite): a richer
  component model, but a Node build toolchain, an npm dependency tree, and
  a JSON API that would become a contract.
- **templ** (typed Go templates): the compiler would check templates, but
  it adds a code generator and generated files. A test that renders every
  template (section 9) covers most of the same ground.
- **hx-boost with the head-support extension** (ADR 0041): one switch
  would make every link and form swap pages, but it needed a server-side
  history helper, an audit of every handler that branches on htmx
  requests, a global swap hook, head merging and script re-runs on every
  page. Per-form swaps are explicit, and a targeted post adds no history
  entry.

## 4. Database: SQLite

The engine and schema are hard to undo; the driver is cheap to swap.

SPEC 3.1 (one container, no other service) leaves SQLite as the only
engine. It is used through plain `database/sql` with the pure-Go
`modernc.org/sqlite` driver, so the binary stays static, and with
write-ahead logging (WAL) on. Every transaction begins IMMEDIATE
(`_txlock=immediate`): one that read first and then asked for the write
lock would fail at once with a busy error instead of waiting for the busy
timeout. Migrations are numbered SQL files embedded in
the binary and tracked with SQLite's `user_version`. There is no ORM
(object-relational mapper). The schema keeps room for several worlds and
for roles (SPEC 5.3, 12.1).

Rejected:

- **mattn/go-sqlite3**: faster, but needs a C compiler and makes a static
  build harder.
- **ncruces/go-sqlite3**: runs SQLite as WebAssembly; newer and less proven.
- **goose** for migrations: kept as the fallback if hand-written
  migrations grow past about 60 lines.

## 5. Docker client: hand-written

Cheap to change.

A small client speaks HTTP to the Docker socket or to a socket proxy, and
allows only the endpoints in SPEC 14.3. A test fails on any call outside
that list. It agrees an API version with the daemon through `GET /version`
rather than hard-coding one; recent Docker Engine releases refuse old API
versions.

The client has two HTTP clients. The first has a total timeout and serves
queries. The second has none, because a log follow, an image pull or a stop
can last minutes; each of those calls sets its own deadline. Both refuse
redirects. Calls carry query strings and JSON bodies, and only the path is
checked against SPEC 14.3. It reads Docker's framed log output into separate
standard output and error lines, and reports an error that Docker sends
inside a 200 reply while pulling an image.

Rejected: **the official moby client package**. It is complete, but brings
a heavy dependency tree and can reach endpoints outside SPEC 14.3 without
anyone noticing.

## 6. RCON client: hand-written

Cheap to change.

RCON (the game's remote console protocol) is small: about 150 lines with
our own timeouts, tested against a fake server. Escaping commands built
from user text (SPEC 14.9) lives in our code either way. The client runs
one command at a time and reads one reply packet per command, up to
4 MiB, because the real game answers every non-empty command with exactly
one packet of any length and never answers an empty one.

Rejected: **gorcon/rcon**. It is fine, but one more dependency for little
saved.

## 7. Sign-in and secrets

- **Password hash (SPEC 12.4)**: argon2id from `golang.org/x/crypto`, with
  at least OWASP's minimum settings (19 MiB of memory, 2 passes), stored as
  a self-describing hash string so settings can be raised at the next
  sign-in. Hard to undo. Rejected: bcrypt, which is simpler but weaker
  against attackers using graphics cards.
- **Sessions (SPEC 12.8)**: hand-written server-side sessions. The cookie
  holds a random token; the database holds only its hash.
- **Cross-site request forgery (CSRF)**: Go's `http.CrossOriginProtection`
  plus SameSite=Lax cookies. Rejected: gorilla/csrf form tokens, a
  dependency the standard library now makes unnecessary.
- **OIDC sign-in (SPEC 12.7)**: `coreos/go-oidc` v3 (v3.21.0) with
  `go-jose/go-jose` v4 (v4.1.9) and `golang.org/x/oauth2` (v0.38.0),
  chosen in Epic 11a. go-oidc reads the provider's discovery document and
  checks an ID token's signature, issuer, audience and expiry. Foreman
  checks the nonce and the required group itself, and passes go-oidc an
  HTTP client that limits time, size and redirects (SPEC 14.10). Verifying
  signed tokens by hand is a security risk: the key set, the algorithm
  choice and the claim checks are each easy to get subtly wrong, and a
  maintained library gets them reviewed by many eyes. The three modules are
  the price. Matching a user by issuer and subject: ADR 0027. Rejected:
  zitadel/oidc, which is larger and mostly server-side features Foreman
  does not need; and writing the token check on `go-jose` alone, which is
  the by-hand route above.
- **Stored portal credentials (SPEC 9.11)**: AES-GCM from the standard
  library, with the key derived through HKDF from `FOREMAN_SECRET_KEY`.
  Each stored value starts with a version byte so the format can change.
  Hard to undo (ADR 0013).
- **Logging secrets (SPEC 14.8, 15.1)**: logs use `log/slog` in JSON, or
  text with `FOREMAN_LOG_FORMAT`. A wrapping handler cleans every value
  (SPEC 15.4). Secrets are held in a `Secret` type that always logs as "[redacted]".

## 8. MCP: the official Go SDK

The library is cheap to change; the `/mcp` path is hard to undo, because
AI clients are configured with it.

The MCP endpoint (SPEC 21) uses `modelcontextprotocol/go-sdk`, mounted at
`/mcp` on the main server, with bearer API tokens (SPEC 12.10). It runs
in the SDK's stateless mode with plain JSON answers (SPEC 21.1), and only
the `internal/web/mcp*.go` and `api*.go` files import it, so it stays
cheap to swap. The REST API (SPEC 23) passes each call through the same
SDK servers and adds no dependency; its OpenAPI document is built from
the tools' JSON Schemas with no OpenAPI library.

Rejected:

- **mark3labs/mcp-go**: popular, but community-maintained.
- **Hand-written JSON-RPC**: no dependency, but we would track protocol
  changes ourselves.

## 9. Tests

Cheap to change.

- **Unit tests**: `go test -race`, with no assertion library. One test
  renders every template. Local runs queue small batches of tests from
  `internal/web`, `internal/game` and `internal/world` for several worker
  processes, and so does CI.
- **End-to-end tests**: Playwright Test in TypeScript, with
  `@axe-core/playwright` for the accessibility scan SPEC 17.1 requires,
  run at desktop width and at 320 px. They run inside the pinned
  `mcr.microsoft.com/playwright` image, so browsers are never downloaded
  during a job. Node is used only here. Rejected: playwright-go and
  chromedp, which keep one language but are community projects and need
  axe injected by hand.
- **Fakes**: a test-only fake Docker Engine (`internal/docker/dockertest`)
  that serves only the SPEC 14.3 endpoints and fails on anything else, and
  a fake RCON server (`internal/rcon/rcontest`) that answers like the real
  game. On top of them, `internal/fakegame` is a fake game: a start replays
  the real log lines kept in `internal/game/testdata`, serves RCON on the
  container's own loopback address, and follows `unless-stopped`. With
  these, ordinary tests and the end-to-end tests need no game. The fake
  game is built by `make e2e` and is never in the image. It is not the real
  Docker: its restart delay is capped at 3 seconds (Docker backs off to a
  minute) and the `on-failure` restart policy is not modelled. The mod
  portal is faked the same way: `internal/modportal/modportaltest` serves
  recorded replies in Go tests, and `cmd/fakeportal`, built by `make e2e`,
  is an HTTPS proxy with its own test certificate authority that the
  browser tests reach through `HTTPS_PROXY` and `SSL_CERT_FILE`, so the
  product has no portal setting (ADR 0012). The same fake also answers as
  Docker Hub and as factorio.com's release API, for the release-notice tests.
- **Real game**: Go integration tests behind the `game` build tag run
  against a real `factoriotools/factorio` container (`make test-game`),
  and a Playwright scenario runs against the real 2.1 image (`make
  e2e-game`). An epic that touches server control, world switching,
  snapshots, mods or game versions runs its new real-game tests and `make
  e2e-game`; the full `make test-game` runs before each release
  (docs/WORKFLOW.md, "Real-game check"). None run on every task, because the images are
  large and each start takes tens of seconds.
- **In CI**: parallel jobs that together are `make ci`, with `make
  verify` split into `vet`, `lint` and three slices of `test`
  (`TEST_SLICE=1/3` and so on) so its slow parts do not wait on each
  other, since they grow with the code. A `coverage` job merges the
  slices' coverage and checks the floor (`make coverage-floor`). The end-to-end tests
  run as twelve shards (`make e2e SHARD=1/12` and so on; an empty `SHARD`
  runs them all). Go modules and build output are saved from each push
  to `main` and restored on branches and pull requests; the lint and npm
  caches, and the image's build layers, are cached between runs. Each job
  gets a fresh runner, so nothing needs cleaning up afterwards.

## 10. Image

The base image is cheap to change; the default user is hard to undo.

The image is built in stages from a pinned `golang` image with
`CGO_ENABLED=0 -trimpath`, onto `gcr.io/distroless/static-debian13`, pinned by digest. It runs as `USER 845:845` (SPEC
3.6). There is no shell, so the health check is a `foreman healthcheck`
subcommand. From Epic 11a the build stage runs on the build machine's own
platform and cross-compiles for `linux/amd64` and `linux/arm64`
(`TARGETOS` and `TARGETARCH`, with CGO off), so no emulation is needed,
and the image carries OCI labels (title, description, source, licence,
version, revision). A release build sets `SOURCE_DATE_EPOCH` to the
commit's time with `rewrite-timestamp=true`, and leaves out buildx's own
provenance and SBOM, so the same commit builds the same image; the GitHub
attestation stands in for provenance (ADR 0043). Published images are
`ghcr.io/toddawhittaker/foreman:<X.Y.Z>`, exact version tags only. `1.0.0`
is 13.6 MB compressed on amd64 and 12.5 MB on arm64 (SPEC 16.1: under 30).

Rejected:

- **scratch**: smaller, but CA certificates, time zone data and the user
  file must be copied in by hand.
- **Alpine**: a shell for debugging, but more to patch.

## 11. Size targets

- Image under 30 MB compressed (SPEC 16.1).
- Under 70 MiB of memory when idle, by `docker stats` on a fresh container
  with an empty data directory after 90 seconds (SPEC 16.2).

The `1.0.0` image is 13.6 MB compressed on amd64 and 12.5 MB on arm64
(section 10). Earlier, at the end of Epic 14, it measured 13.3 MB
compressed in CI (52.6 MB unpacked).

Memory, measured 2026-12-03 by the method above: a fresh container idles
at 62.5 MiB (88 MB resident). Before this, every page was parsed with
every partial template, which held about 65 MB of parse trees, and each
language a visitor used copied them again; the same container idled at
about 112 MiB. Now each page holds only the partials it calls, and
English is not copied. After a burst of requests, idle memory settles
nearer 85 MiB, because Go keeps heap room for the next burst.

The target was 50 MB. Foreman's live heap at idle is about 33 MB (parse
trees about 20 MB, the eight message catalogues about 6 MB), and Go's
default collector lets the heap grow to twice the live heap. A
`GOMEMLIMIT` of 40 or 45 MiB met 50 MB at idle, but under a load test of
the sign-in and setup pages it cost about ten times the processor time
and raised the median response from 0.5 ms to 2 ms, because the
collector ran almost without pause. Meeting 50 MB would mean one shared
template set for all pages, which needs every page's templates renamed;
70 MiB keeps Foreman small without that.

## 12. Smaller choices

- **Scheduled restarts (SPEC 7.12)**: a hand-written daily scheduler using
  `time.LoadLocation`. Rejected: robfig/cron, since the spec needs only
  "at HH:MM in time zone Z".
- **Languages (SPEC 22)**: a small in-repo package, `internal/i18n`, over
  JSON catalogues embedded in the binary. It uses `golang.org/x/text`,
  which the Go team maintains, for matching the browser's languages,
  CLDR (Common Locale Data Repository) plural rules and per-language
  number formats. Rejected: `gotext`, which cannot read templates and
  generates code; and `go-i18n`, a third-party copy of what `x/text`
  already does. Rules for writing and adding strings are in
  docs/I18N.md, and the reasons for the design are in ADR 0008.
- **Map exchange strings (SPEC 5.6)**: decoded in Go by
  `internal/mapexchange`, a port of rfvgyhn/factorio-exchange-string-parser
  (MIT licence). Rejected: a throwaway game container, which needs the image
  and a container start for each answer. Reasons and risk are in ADR 0009.
  The game data the Generate form needs (presets, planets, autoplace
  controls) is read from each image by `go generate ./internal/mapgen` and
  embedded.
- **Metrics (SPEC 24)**: `prometheus/client_golang` on Foreman's own
  registry, never the global default. Only `internal/telemetry` and
  `internal/web/metrics.go` import it. Rejected: a hand-written text
  format (no dependency, but OpenMetrics, compression and histograms would
  be mine to get right) and `VictoriaMetrics/metrics` (fewer dependencies,
  but not the reference library). Reasons for the scope and the read-only
  scrape are in ADR 0042.
- **Linting**: golangci-lint v2.
- **Vulnerability scan**: govulncheck.

## 13. Make targets

| Target | What it does |
|---|---|
| `make verify` | `check-go`, the format check, `go vet`, golangci-lint, `make test`, and a type check of the end-to-end tests. `make test` runs the slow packages' tests as batches on several processes, locally and in CI. The merge gate runs it. |
| `make verify-fast` | Everything in `verify` but the unit tests: `check-go`, the format check, `go vet`, golangci-lint and the type check. A coding agent's Stop hook runs it. |
| `make check-go` | Fails when the local Go, or the Go in the build image, differs from `GO_VERSION` (ADR 0001). |
| `make test` | Unit tests with `-race`. Fails when statement coverage across `internal/` is below 70%. `TEST_TIMEOUT` (default 30m) is the time limit, because the web package takes about 11 minutes under `-race` on a loaded machine in one process. `TEST_SHARDS` is how many worker processes run tests at once. The default, `auto`, is one per CPU, limited to the memory available at 3 GiB per process, because a race-enabled `internal/web` batch peaks near 3 GB (at 1.5 GiB, 26 workers on a 62 GB machine set off the out-of-memory killer) and agents sharing a machine run under a cgroup limit past which the kernel throttles allocations. The memory available is the smallest of `MemAvailable` and each cgroup v2 level's limit (`memory.high`, or `memory.max`) minus its `memory.current`. A number sets the count outright. When `CI` is set and nothing else sets it, the default is 1, the plain `go test ./...`; the CI workflow passes `TEST_SHARDS=auto` to use the pool. `make test` prints the count it chose. With more than one, the test binaries of `internal/web`, `internal/game` and `internal/world` (`POOL_PKGS`) are built once, and their tests are cut, in listed order, into batches of `TEST_BATCH` tests (default 8; small batches balance the workers better, large ones pay the per-process start-up cost less often). The batches form one queue, interleaved package by package so the long tests start early, and the workers take them one at a time, each batch in its own process. The other packages run beside them, and every process writes coverage to its own folder, merged before the floor check. The report has one line per pooled package with its slowest batch. A failing batch's output is printed in full. |
| `make test-pkgs` | Runs only the packages in `PKGS`, for example `PKGS="./internal/mods ./internal/web"`, with the race detector and no coverage floor: `internal/web`, `internal/game` and `internal/world` through the same queue as `make test`, the rest as plain `go test`. A task's check of the packages it changed (docs/WORKFLOW.md, "Checks"). |
| `make coverage-floor` | Merges the coverage every `make test TEST_SLICE=k/m` run left in `TEST_COVER_DIR` and checks the 70% floor, as a whole `make test` does. CI's `coverage` job runs it. |
| `make test-shards` | Prints how many worker processes `make test` would use and why, without running any tests. |
| `make vet` | `go vet ./...`. |
| `make lint` | golangci-lint, in its pinned image. |
| `make typecheck` | Type-checks the end-to-end tests with `tsc --noEmit`, in the pinned Playwright image, after `make e2e-slice-test`, which checks that a slice's file arguments match their own spec file. |
| `make fmt-check` | Fails when a Go file is not formatted. This is the only place format is checked. |
| `make fmt` | Rewrite formatting. |
| `make build` | The static binary, with frontend files embedded. |
| `make image` | Build the container image with a local tag. |
| `make deploy` | Builds the image from the checkout and recreates only the Foreman service in a local Compose stack (`docker compose up -d --no-deps`), so the proxy, the outpost and a running game stay up. `DEPLOY_DIR` (the stack folder) has no default, because nothing in the repository names a deployment: pass it or set it in the untracked `local.mk`. `DEPLOY_SERVICE` (default `foreman`), `DEPLOY_IMAGE` (default `IMAGE`) and `DEPLOY_TIMEOUT` (default 120 s, as the image's health check runs every 30 s) can be set the same way. It refuses a checkout with uncommitted changes unless `FORCE=1`, waits for the container to report healthy and fails if it does not, then prints the image ID and the commit. |
| `make run` | Run Foreman from source against `./.dev-data` (also set as `FOREMAN_HOST_DATA_DIR`), with your own user and group as the game's. It contacts Docker at `DOCKER_HOST` (the default socket unless you set it) to show and control the game. If Docker cannot be reached the Server page shows "Unknown" with the reason and the other pages work. |
| `make e2e` | Playwright and axe against the built binary and the fake game, at desktop width and 320 px, in dark and light. A test that needs Docker points `DOCKER_HOST` at the fake game's Unix socket, so no real Docker or game is used. `E2E_ARGS` passes specs or flags to Playwright, for example `make e2e E2E_ARGS="tests/large-view.spec.ts --repeat-each 5"`. |
| `make test-game` | The game controller against the real Docker daemon and the game test images (`GAME_IMAGE_*`, section 1), one after another, because they share the game port. It first checks that each image's plain tag on the host is the pinned digest. It checks start to InGame with RCON, the newest-save and chosen-save rules, players, the console, graceful and forced stop, a corrupt save crash loop, no password in relayed lines, the save reader on a save the game wrote, and re-attach to a running game, update and rollback with the real game: 2.0.77 to 2.1.24, reaching InGame and rolling back to a byte-identical save, and Generate (a preset, custom settings and real exchange strings, each reaching InGame with the chosen seed; map previews; a settings save on a running game) and the first settings save; reading a copy of a save for its players and its factory map, with a hostile write to the save that must fail (a played save for the map and the player list is named in `FOREMAN_TEST_CHARTED_SAVE_2_0`, `FOREMAN_TEST_CHARTED_SAVE_2_1` and `FOREMAN_TEST_PLAYERS_SAVE`, and skipped when unset); and a world file exported, imported into a second data folder and started. `TAG=1.1`, `2.0` or `2.1` runs one line, and checks only the images that line's tests use (`2.0` and `2.1` include the update test). It runs the resource count's tests last, as `make test-game-resources` does. Containers are named `foreman-e3test-*` and removed afterwards. Nothing is downloaded: an image must already be on the host. |
| `make test-game-resources` | The resource count's real-game tests alone (`TestRealGameD2Resources` and `TestRealGameD2ResourceInvariants`, SPEC 5.6), with their own time limit, after the same image check. `TAG` works as for `make test-game`. |
| `make game-images` | Checks that each game test image a `make test-game` run needs (all, or the ones `TAG` uses) is on the host with its pinned digest. `make test-game` runs it first. |
| `make e2e-times` | Refreshes `e2e/shard-times.json`, the test times that balance CI's e2e slices, from the blob reports of the green CI runs named in `RUNS` (fetched with `gh`), then checks the split. |
| `make e2e-report` | Merges the blob reports CI's e2e slices left in `e2e/blob-reports` into one HTML report in `e2e/playwright-report` and the test times in `e2e/report.json`. CI's `report` job runs it. |
| `make e2e-game` | The vision's phone scenario at 320 px against the real 2.1 image, and a switch from one world to another and back: Playwright in its pinned image, with the host's Docker socket, runs `bin/foreman`, which starts the game on a Docker network made for the run; the target removes the game container and the network on exit. It refuses, with a `docker pull` hint, when the image is missing or is not the pinned digest. For milestone gates and epic pull requests; run it only on a development machine (docs/WORKFLOW.md). |
| `make demo-check` | Runs the product demo's storyboard (`e2e/demo/demo.spec.ts`) the way `make e2e-game` runs its scenario, against the pinned 2.1 and 1.1 images and the real mod portal, and saves a screenshot after each scene in `.cache/demo/shots`. Mods download with the factorio.com account in `DEMO_FACTORIO_USERNAME` and `DEMO_FACTORIO_TOKEN_FILE`, set in `local.mk`. It refuses while any container holds the game port, UDP 34197. Run it after a UI change the demo shows, before `make demo`. |
| `make demo` | The same run, recorded: `e2e/demo/build.sh` turns it into `.cache/demo/foreman-demo.mp4` (1920 × 1080, 60 fps) with an intro and an outro card, and `.cache/demo/foreman-demo-sheet.png`, one frame every two seconds. Waits a scene wraps in `fast` play eight times faster. Needs `ffmpeg` on the host. |
| `make demo STORY=long` | The three-minute storyboard, also with `make demo-check`: it adds Vulcanus's demolisher territories, a mod added to a running world, a favorite, an API token, and a real Claude Code that makes a world from the favorite through MCP. Claude Code is pinned in `e2e/demo/claude`, and runs in a browser terminal (ttyd, pinned by checksum in the Makefile) signed in with a token from `claude setup-token` in the file `DEMO_CLAUDE_TOKEN_FILE`, set in `local.mk`; each run uses a little of that Claude plan. Writes `.cache/demo/foreman-demo-long.mp4`. With `DEMO_MUSIC` set to an audio file in `local.mk`, the build mixes it in at −16 LUFS. The track is made with ElevenLabs Music from the composition plan in `e2e/demo/music-plan.json`, whose sections are timed to one cut, so the build warns when the lengths differ by more than half a second. The tracks stay out of the repository. |
| `make test-catalogue` | Created in Epic 9. Re-runs the crash reason catalogue's scenarios (SPEC 8.8) against one game test image, named by `VERSION`: `1.1.110`, `2.0.77` or `2.1.24`; any other version is refused. It checks the image's pinned digest first, as `make test-game` does, and downloads nothing. |
| `make vuln` | govulncheck. It needs the network, so it stays out of `make verify`. |
| `make ci` | `verify`, then `e2e`, then `image`: everything CI checks, in one local run. CI runs the same checks as parallel jobs. |
| `make tidy` | `go mod tidy`. |
| `make design-export` | Writes the component page as a static bundle, one file per group, to `dist/design` (docs/WORKFLOW.md, "Local development"). |
| `make i18n-hash` | After every language has a new or changed key, records the short hash of the English each translation was made from, in `internal/i18n/translated/<area>.json` (SPEC 22.5, ADR 0008). |

## 14. Left out on purpose

- No JSON API for the pages. The only one is the token API (SPEC 23, section 8).
- No ORM, CSS framework or state-management library.
- No release tooling such as GoReleaser, no binaries, no SBOM and no
  cosign: the image is the only artifact, and GitHub's attestation signs
  it. No moving tags such as `latest`, `1` or `1.0` (ADR 0043).
- Nothing for running several worlds at once, beyond the schema leaving
  room for it (SPEC 5.3).
