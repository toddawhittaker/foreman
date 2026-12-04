# Epic 11b: Release and Gate C

Epic branch `epic/11b-release`, cut from `main` at `e2c9d523` on 2026-12-04. Serves SPEC
18.11b (publishing), 3.1 (the published image), 14.10 (the update check), 19.3 (Gate C) and
19.2 (Gate B, still owed, run on the published image). Builds on Epic 11a, whose task R1 made
`.github/workflows/release.yml` build-only. Its dry run passed on GitHub on `e2c9d523` (run
47396268586, amd64 and arm64, 1.5 minutes). Follow docs/WORKFLOW.md and the epic-run skill.

## Rulings

From 2026-11-19, still standing:

1. I push each `v*` tag myself, or tell the orchestrator to, only at that moment. A tag
   ruleset blocks updating or deleting `v*` tags.
2. Every review finding blocks `1.0.0-rc.1`. A fix wave follows the reviews.
3. `1.0.0-rc.1` comes first and Gate C runs on it. `1.0.0` is a fresh build from rc.1's commit,
   so About and the image label say `1.0.0`, and the two digests differ. Gate C vouches for the
   commit.
4. Exact version tags only, never `latest`, `1` or `1.0`. Each image gets a GitHub artifact
   attestation. Both amd64 and arm64; the arm64 game image is untested, and the guide says so.
5. The package goes public right after rc.1 is verified, at my go, so Gate B is an anonymous
   pull.
6. The live VPN test (4.13) goes to a GitHub issue. The guide says the sidecar is untried
   against a live VPN.
7. A final release never requires a release candidate. rc.1 before 1.0.0 is this epic's
   process, not a rule in the workflow.

New on 2026-12-04:

8. **Reviews.** One security run (S1) checks section 14 item by item on the base, plus the
   Unraid template and the code changed since `fec58b16`. Then the release workflow gets a
   devops review and a security review, and the new real-game test gets a code review. The
   code audit of 2026-11-30 (#1184) stands as this gate's whole-system review. This replaces
   the five reviews planned on 2026-11-19, which the audit and the review of `fec58b16`
   (#1326) already covered.
9. **GitHub Release page.** The update check reads GitHub's latest release, so the workflow
   creates a Release for each final tag (never an rc), in its own job with only
   `contents: write`. The body is short fixed text. Real upgrade notes are edited in by hand
   afterwards, as in my other projects.
10. **Unraid.** The template (`templates/foreman.xml`) is not run in Gate C. STATUS records it
    as a known limit: not yet run against a published image.
11. **The Epic 11a trial gate** is skipped. Gate C stands in for it, and the fold says so in
    STATUS.

## Why three landings

The release tag must sit on a commit on `main`, and the image is built from it. So every code
change is on `main` before `v1.0.0-rc.1`.

- **Part A**, the release candidate: P1, T1, the reviews and the fix wave, on
  `epic/11b-release`, merged to `main` by me.
- **Part B**, the tags and the gate: no code. A fix found here goes to `main` as its own pull
  request, and the next tag is `1.0.0-rc.2`. A tag is never moved or reused.
- **Part C**, the fold, on `epic/11b-fold`, docs only, after `1.0.0` is published. The image
  holds only `cmd/` and `internal/`, so docs changes never touch it.

## Tasks

No two tasks in a wave edit the same file. Only C1 edits SPEC, STATUS, STACK, WORKFLOW, the
ADRs, OPERATOR or README; every other task puts its proposed lines in its pull request body.
Agents run fast checks only, in the foreground. The orchestrator runs `make verify`, `make e2e`
and `make test-game`.

| Task | Owner, model | Files (plus their tests) | Serves | Depends on |
|---|---|---|---|---|
| P1 Publish workflow | builder, Sonnet high | `.github/workflows/release.yml`; `Dockerfile` (one new first line only) | 18.11b, 3.1, 14.10 | base |
| T1 Real-game bad update undone | tester, Opus medium | new `internal/game/realgame_badupdate_game_test.go` only | 19.3, 9.3, 9.4, 6.5 | base |
| S1 Security, section 14 | security-reviewer, Opus, read-only | none | 19.3, 14 | base |
| R6 Release review | devops-reviewer, Opus, read-only | none | 18.11b | P1 |
| R7 Release security | security-reviewer, Opus, read-only | none | new 14.21 | P1 |
| R8 Test review | code-reviewer, Opus, read-only | none | T1 | T1 |
| F*n* Fix wave | builder, Sonnet high (Opus medium for a design fix) | named per finding, grouped so no two fixes share a file | each finding | the reviews |
| C1 Fold | builder, Sonnet high | see C1 below | all | `1.0.0` published |

### P1: the publish workflow

- Three jobs. `dry-run` on `workflow_dispatch`, `contents: read`, pushes nothing. `publish` on
  a `v*` tag, with `contents: read`, `packages: write`, `id-token: write` and
  `attestations: write`. `release-page` after `publish`, only for a `vX.Y.Z` tag, with
  `contents: write` only. Top-level `permissions: {}`. `concurrency: release`, no cancel.
- `publish` refuses a commit not on `main`, a tag that is not exactly `vX.Y.Z` or
  `vX.Y.Z-rc.N`, and a version already in GHCR. Only a not-found answer counts as absent; any
  other error, such as a 401 or a timeout, stops the job.
- Every build sets `SOURCE_DATE_EPOCH` to the commit time with `rewrite-timestamp=true`,
  `provenance: false` and `sbom: false`, and pushes the one exact tag. Then
  `actions/attest-build-provenance` (pinned by commit) on the index digest, and
  `gh attestation verify` in the job.
- BuildKit is pinned by version and digest through `setup-buildx-action`'s `driver-opts`, so
  rc.1 and 1.0.0, built days apart, use the same BuildKit.
- The dry run builds `linux/amd64` twice and compares the digests, so reproducibility is shown
  before rc.1.
- `release-page` runs `gh release create "$TAG" --verify-tag --title "Foreman X.Y.Z"` with a
  body naming the image reference and digest, the verify command, and links to OPERATOR
  section 19 and STATUS at that commit. An rc gets no Release, so the latest release never
  names one.
- The job summary names the version, commit and digest.
- `Dockerfile`: add `# check=skip=InvalidDefaultArgInFrom` as the first line, which silences
  the dry run's one warning without naming the Go image in a second place.
- Tested before merge: `actionlint` and `zizmor` in pinned images, run by hand; the tag rules
  and the GHCR lookup rehearsed against a local `registry:2` container, with commands and
  output in the PR body; one dry run on GitHub from the PR branch. Nothing is pushed to GHCR
  before GO 1.
- The orchestrator lands P1 from linux-dev, whose GitHub token can push workflow files.

### T1: the real-game bad update

One Go real-game test in `internal/game`, run by `make test-game` with no Makefile change. On
`factoriotools/factorio:2.1.24`, with a fake portal serving a tiny mod at 1.0.0 (good) and
1.0.1 (its `data.lua` raises an error): install 1.0.0, start, reach in game; update to 1.0.1;
the start fails with a mod-error reason; restore the snapshot the update took; the game
reaches in game on 1.0.0, loading the save from before the update. It reuses `newFetcher`,
`probePortal` and `requireBackInGame`, and copies the few lines of the catalogue test's
`startFails`. The browser's one-click Undo stays proven by `e2e/tests/mods-undo.spec.ts` on the
fake game, and Gate C step 2 shows the whole path on the published image.

### The reviews

- S1, on the base, at the start: section 14 item by item, the Unraid template's socket
  guidance, and the diff since `fec58b16`. It states whether anything in section 14 is open.
- R6 (devops) and R7 (security) on P1; R8 (code) on T1.

Every finding blocks rc.1. The orchestrator groups them into fix tasks by file and runs the
fix wave. A finding that needs a spec change comes to me as a question. After the fix wave,
each reviewer checks the fixes to its own findings, once, on the fix commits only.

### C1: the fold

After `1.0.0` is published. Docs only.

- `docs/STATUS.md`: the Epic 11b section from the task PR bodies and the gate results; the
  header; "Known limits in 1.0.0" from the list below; the Epic 11a gate marked as skipped
  for Gate C (ruling 11); the Epic 10a line on snapshot audits corrected (a running Foreman
  always has Docker control, so the case cannot happen).
- `docs/SPEC.md`: 3.1 (published, no longer "publishes nothing"), 14.1, new 14.21 (the
  release), 18.11b (fresh 1.0.0 build, not the same digest; the Release page), 19.2 (drop
  "until Epic 11b publishes the image"), 19.3 (passed, with the date).
- `docs/STACK.md`: 1 (the attest action, the BuildKit pin, the current runtime image digest,
  `setup-go` v7.1.0), 10, 14 (release tooling).
- `docs/WORKFLOW.md`: a new "Releases" section: tags, the ruleset, the GHCR check, the Release
  page and its hand-edited notes, rc tags as optional.
- New `docs/adr/0043-release-tags-rebuild-and-attestation.md` and its line in
  `docs/adr/README.md`.
- `docs/OPERATOR.md`: drop the "until the first release is published" sentences, switch the
  verify command to `--repo toddawhittaker/foreman`, and say in section 16 that the sidecar is
  untried against a live VPN. `README.md`: drop its "until the first release" sentence.

## Waves

1. **Wave 0.** I add the tag ruleset (`refs/tags/v*`: block updates and deletions, no bypass).
   The orchestrator files the live VPN test issue with the steps from STATUS, Epic 9b.
2. **Wave 1, from the base, in parallel:** P1, T1, S1.
3. **Wave 2:** R6 and R7 after P1; R8 after T1.
4. **Wave 3:** the fix wave from every finding, then the reviewers' rechecks.
5. **Part A lands.** The orchestrator runs `make verify`, `make e2e` and `make test-game` on
   the epic head, opens the epic PR into `main`, and stops. I merge it.
6. **Part B, on `main`.**
   1. **GO 1:** at my go, `v1.0.0-rc.1` is pushed at the merge commit. The workflow builds,
      pushes the private package and attests it. The orchestrator checks the run, that the
      index lists `linux/amd64` and `linux/arm64`, and `gh attestation verify`.
   2. **GO 2:** at my go, the package is made public. Treat it as one-way.
   3. **Gate C and Gate B on `1.0.0-rc.1`** (below). A code fix found here goes to `main` as
      its own pull request with the same review rule, and Part B restarts at GO 1 with `rc.2`.
   4. **GO 3:** at my go, `v1.0.0` is pushed at the same commit as the passing rc, after the
      orchestrator checks that commit by hand. The workflow builds and attests `1.0.0` and
      creates the Release page. The orchestrator checks that About on the `1.0.0` image says
      `1.0.0` with rc.1's commit, that `gh attestation verify` passes, and that the latest
      release answers `v1.0.0`. I edit in the release notes.
7. **Part C:** C1 and its PR. I merge it.

## Gate C and Gate B on `1.0.0-rc.1`

1. **Gate B and the install path (19.2, 3.5, 3.7).** On a clean amd64 host with Docker and
   nothing of Foreman's, follow only OPERATOR.md from an anonymous `docker pull` to a running
   Space Age server with three portal mods, in under ten minutes. Leave
   `FOREMAN_HOST_DATA_DIR` unset, so host path discovery runs on a real daemon.
2. **A bad mod update undone in one click (19.3)**, by hand on that install with a real portal
   mod.
3. **Idle memory (16.2):** by STACK 11's method (a fresh container, empty data directory,
   `docker stats` after 90 seconds), under 70 MiB. The figure with a game running is recorded
   for information only.
4. **Image size (16.1):** under 30 MB compressed, for both platforms, read from the index.
5. **arm64:** the index has an arm64 image. If an arm64 host is at hand, Foreman starts there
   and serves the sign-in page. No game test.
6. **Section 14:** every finding of S1 and R7 is fixed and rechecked.
7. **A real player (7.6, 7.9, 8.5; me).** I join the rc install with my own client: chat both
   ways, a countdown stop shows the in-game warning, Cancel stop cancels it, and a switch warns
   me before the old game stops.
8. **On my trial deployment (3.8, 7.5; me).** With a game running, change Foreman's image to
   `ghcr.io/toddawhittaker/foreman:1.0.0-rc.1` and recreate only Foreman: the game keeps
   running and Foreman re-attaches. Then time a graceful stop of my largest world against the
   120-second timeout.
9. **Every P0 and P1** is built or shown, deferred with an issue, or listed below as a known
   limit.
10. **After GO 3:** `https://api.github.com/repos/toddawhittaker/foreman/releases/latest`
    answers `tag_name` `v1.0.0`.

## Known limits in 1.0.0 (the fold writes them to STATUS)

Each fails safe or is a risk the spec or a ruling already accepts. A review that raises one
again makes it a finding.

- 4.5: the RCON password is in the game's process arguments (OPERATOR covers hiding them).
- 3.6: `mod-list.json` is 0646 while the game runs; re-checked on every start.
- 6.8, 6.11: the running game can write its world's hard-linked mod zips; folder mod copies
  reserve no disk; a 1 GB mod download can fill a nearly full disk between space checks.
- 8.7, 8.9: a crash loop is not remembered across a Foreman restart; a crash that Docker
  restarts inside one stream reconnect gap is never read out.
- 7.4, 9.3: some pre-start edges refuse rather than offer a fix.
- 5.6, 11: the 2.1.13 to 2.1.17 save layouts are untested.
- 12.7: group membership is checked only at sign-in.
- 14.6: a fault reading an upload limit uses the default.
- 6.5, 17.5: a bulk Restore asks no typed confirmation.
- 5.14: a staged world file is not tied to its uploader.
- 5.1, 6.7: a `world.json` swapped by hand mid-rename, or a hand-edited snapshot sequence
  number, is not caught.
- 12.10: a token's scope is not checked against its owner's role; it matters only once a
  second role exists.
- 3.2: a non-ASCII public host is refused, not converted.
- 16.2: after a burst of requests, idle memory settles near 85 MiB.
- 14.10: an rc build never shows its own final as newer.
- DESIGN "no moving controls": the Server page buttons keep their place in English only.
- 3.9: the Generate map disclosure on a phone still waits on my decision.
- The Unraid template has not been run against a published image (ruling 10).
- 4.13, 14.16: the VPN sidecar is untried against a live VPN (ruling 6, with its issue).

## Left out on purpose

- `latest`, `1`, `1.0` and other moving tags.
- A Release page or notes for rc tags; generated notes listing every pull request.
- Binaries, SBOM publishing, GoReleaser, cosign; buildx's in-index provenance and SBOM.
- A `release` environment with required reviewers: the go is my answer at that moment.
- A Playwright real-game undo spec and the fake portal inside the Playwright container.
- Real-game tests on arm64, and a two-platform reproducibility proof.
- A digest pin for Foreman's own image in the guide or the Unraid template: tags never move.
