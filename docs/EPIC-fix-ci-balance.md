# Fix batch: balanced e2e shards

Branch `epic/fix-ci-balance`, cut from main 4513696e. The batch makes the
end-to-end (e2e) CI run finish sooner and fail less often by chance. It
changes how the checks run, never what they check (docs/WORKFLOW.md,
"Checks"; STACK 13).

## Why

Measured over six green full runs on 2026-11-28 and 29, first attempts:

- A full run takes 15.5 to 18.7 minutes against the 15-minute target. The
  slowest e2e slice sets it (median 16.6 minutes); `report` and `ci` add
  about a minute after it.
- Playwright splits the slices by test count (about 362 tests each), not
  by time. At median test speed a slice holds 4.9 to 9.0 minutes of
  wall-clock test time, because slow spec files sit next to each other in
  file order (`generate`, `factory-map`, `generate-preview`: about 34
  test-minutes together).
- On top of that, one to three slices a run go 1.25 to 1.45 times slower
  than the same tests elsewhere: runner noise, which balancing cannot
  remove.
- Each slice spends about 4 minutes beyond the sum of its test durations
  divided by its three workers. Setup (build, image pull) is only about
  45 seconds of it.
- No job waits for a runner. A run uses 20 jobs at once, the plan's
  limit, so more slices are not an option.
- Of the last 200 runs, 37 full runs failed; 10 of those went green later
  on the same commit, so flaky tests cost about one rerun a day.

## Tasks

| Task | Owner | Model | Machine | Files it may touch | Done when |
|---|---|---|---|---|---|
| T1 Balance slices by measured time (TECHNIQUES C2) | builder | Opus, medium | pve1-dev | `Makefile` (the `e2e` target and a new timings target), new `e2e/shards.mjs`, new `e2e/shard-times.json`, `.github/workflows/ci.yml` (the e2e and report jobs only), `.github/ci-timing`, `docs/WORKFLOW.md` "Checks" | each slice runs a file list packed to equal measured time; every spec file runs in exactly one slice; unreadable timings fall back to `--shard`; a script refreshes the timings from a green run |
| T2 Find the 4 minutes per slice not spent in tests | debugger, diagnosis only | Opus, high | pve1-dev | none (report only) | a measured breakdown of where a slice's time goes, with the fix and its estimated saving |
| T3 Fix the flaky tests | debugger | Opus, high | Todd-Desktop-2 | `e2e/tests/` files named below and the product code they show is wrong; not `playwright.config.ts`, the Makefile or CI | each test's root cause found and fixed (or shown to be the code), one commit per test |

T3's tests, each of which failed and then passed on the same code in
the last week: `design.spec.ts:286` and `:325`, `a11y-batch.spec.ts:25`,
`mods-version-motion.spec.ts:194`, `mods-search.spec.ts:148`,
`recheck-fixes.spec.ts:30`.

The three tasks share no files and run at once in one wave. T2's findings
go into the epic pull request; a fix it proposes becomes an issue unless
it is small enough to land in this batch.

## Rulings

- Split by file, not by test: the largest file (`generate.spec.ts`, 12.7
  test-minutes) is about half a slice's share (23 test-minutes), so files
  pack evenly enough.
- A spec file missing from the timings gets the median file time, so a new
  file still runs.
- Slices stay at twelve and workers at three per slice.
- Left out: speeding up single slow tests (`generate-preview.spec.ts:497`,
  31 s in each of four projects), worth well under a minute.

## Checks

CI changes are checked by CI. Task pull requests into the epic run no CI;
after each merge I read the epic branch's run and set its job times beside
the numbers above. T1 is kept only if three runs on the epic branch show
the slowest slice faster and no new flaky test. The closing task writes
STATUS, folds the slicing rule into docs/WORKFLOW.md, and deletes this plan.
