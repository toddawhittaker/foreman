# CI speed techniques

The `ci-speed` skill goes through these in order. Each technique says
when it applies, how to build it, how to check that it worked, and what
to watch for. Name the project's own tools when you apply one; this file
names none.

## A. Don't run what doesn't need running

These are usually the cheapest wins: a skipped run takes a minute
instead of the whole suite.

**A1. Skip the build and tests for files nothing reads.**
- Applies when: documentation or editor files change on their own.
- Build: a first job lists the changed files and sets an output that the
  build and test jobs check. Keep a short list of paths that cannot
  affect the build or the tests. Anything else, including the workflow
  files themselves, means a full run. Do not use path filters on the
  workflow trigger: a workflow that never starts never reports its
  required check.
- Check: a docs-only pull request skips the build and tests, and its
  required check still passes.
- Watch for: docs that tests read, such as a spec a test parses.

**A2. Don't test the same code twice.**
- Applies when: the same tree gets tested again, such as a push after
  its pull request's run, or a merge commit whose content was already
  tested.
- Build: after a fully green run, record the git tree hash
  (`git rev-parse HEAD^{tree}`), for example as a small artifact named
  after it. The first job looks for that record and skips the rest if it
  is there. Ignore records from forks. Let records expire after about a
  month, so code is retested on a fresh machine now and then.
- Check: rerun a workflow on an unchanged tree. It skips, and the
  required check passes.
- Watch for: recording a run that was itself a skip.

**A3. One run per change.**
- Applies when: a workflow triggers on both push and pull request for
  the same branch, so two runs start at once, or a new push leaves the
  old run going.
- Build: set `concurrency` with `cancel-in-progress` for every branch
  except `main`. On a push to a branch with an open pull request, skip
  the build and tests, because the pull request's run covers them. Look
  the pull request up through the API, and run everything if the lookup
  fails.
- Check: a push to such a branch shows one full run, not two.
- Watch for: branch protection must read the pull request's check, not
  the push's.

**A4. Run full CI where it decides something.**
- Applies when: work lands through small pull requests into an epic
  branch before reaching `main`.
- Build: gate the small merges with a local check (`make verify`, or A5),
  and run full CI on pushes to the epic branch and on its pull request
  into `main`. A CI failure on the epic branch becomes a fix task at once.
- Check: `main` only ever receives fully tested code.
- Watch for: with many people merging at once, CI on every pull request
  may be needed instead.

**A5. Per-task local checks on a subset.**
- Applies when: A4 is in place and the full local run before each small
  merge is slow, or must run one at a time on a shared machine.
- Build: check the changed packages' unit tests only (`epic-run` step
  7). If the full run spreads slow packages across parallel workers, add
  a target that sends named packages through that runner; one process
  loses most of the saving, as the slowest package is often the one
  most tasks touch.
- Check: a dry run of the full test target (`make -n test` or the
  equivalent) prints the same commands before and after.
- Watch for: safe only while CI runs the full suite on each epic push
  and that run is read after each merge.

## B. Run fewer tests, each once

**B1. Check behaviour once; check looks in every variant.**
- Applies when: the browser tests run once per browser, screen size or
  theme, and every test runs in each.
- Build: tag the tests that check how a page looks or reads: layout,
  small screens, theme colours, focus visibility, accessibility scans.
  Run only those in the extra variants. Flows, saves, errors and calls
  to the server run once. When unsure, tag the test; that costs only
  time.
- Check: count the test runs per variant before and after. Every page
  still gets its accessibility scan in every variant.
- Watch for: this changes what is tested, so it needs the user's
  approval and a change to any written testing rule. A bug that breaks
  behaviour only on phones, with no looks test there, can slip through.

**B2. Never wait on the real clock.**
- Applies when: a test sleeps, or waits for a timer, a schedule or a
  countdown.
- Build: use the test framework's fake clock for the browser, and a
  short interval or a clock passed in for the server. Wait for a state
  to appear, never for a fixed time.
- Check: the test is faster and still fails when the behaviour breaks.
- Watch for: a fake clock that skips the edge case the test exists for.

**B3. Split the giant tests.**
- Applies when: one test loops over many pages or languages and runs for
  minutes.
- Build: generate one test per case in a loop, so the cases spread
  across workers and slices and a failure names its case.
- Check: the same cases are covered, and no single test is over the cap
  (D2).
- Watch for: setup that ran once now runs once per case. Share costly
  setup.

**B4. Fix costly test setup at its source.**
- Applies when: each test server or fixture is slow or memory-heavy to
  start.
- Build: profile one test's startup. Common causes are parsing every
  template or translation for each server, slow password hashing, and
  rebuilding data that never changes. Share read-only work across the
  process, and use cheap settings that only tests can turn on.
- Check: startup time and memory per test drop, and production settings
  are unchanged.
- Watch for: a test-only setting that production could turn on.

## C. Spread the work evenly

**C1. Make every test independent, then split by test.**
- Applies when: tests in a file share state, or slices are split by
  whole file, so one slow file holds up its slice.
- Build: give each test its own server, data folder and port, so order
  never matters. Then let the runner split by test instead of by file.
- Check: run the suite in a shuffled order and get the same results.
- Watch for: hidden shared state, such as a fixed port, a shared temp
  folder or a cache file.

**C2. Balance slices by measured time.**
- Applies when: slices are split by count and their times differ by more
  than the machine noise.
- Build: keep each test file's time in a file in the repository,
  refreshed by a script from the newest green run that ran every slice.
  Pack slices so each gets about the same total.
- Check: the slices finish close together over three runs.
- Watch for: stale timings. Refresh them when the suite changes a lot.

**C3. Match workers to the runner.**
- Applies when: always. Test runners often use half the cores by
  default.
- Build: raise the worker count by one and measure. Browser tests mostly
  wait, but each worker runs a browser and often the app too, so expect
  less than a linear gain.
- Check: two or three green runs with no new flaky tests.
- Watch for: tests that time out under load. Back off by one, and fix
  the tight waits (B2).

**C4. Size the slices to the job limit.**
- Applies when: tests run as a matrix of slices.
- Build: count every job in one run. Choose a slice count that fits
  beside the other jobs under the plan's limit on jobs running at once.
  Aim for each slice to take about as long as the slowest other job.
- Check: no job waits for a runner, and the slices finish close
  together.
- Watch for: each slice repeats its setup. Past a point, more slices
  only add setup.

**C5. Split the unit tests when they become the slowest job.**
- Applies when: once the browser tests are fast, the unit test job is
  the slowest.
- Build: split the unit tests by package or by test into several jobs,
  each writing its own coverage file. Merge the files in a final job
  that checks the coverage floor.
- Check: the merged coverage matches an unsplit run, and the floor still
  fails when coverage drops.
- Watch for: each job counts toward the job limit (C4).

## D. Make the cost visible

**D1. Put a timing table on every run.**
- Applies when: always.
- Build: a last step writes each job's time, the spread between slices,
  and the 20 slowest tests to the run's summary page. It warns, without
  failing, when the run is over the target in docs/WORKFLOW.md,
  "Checks".
- Check: the table appears, and the warning fires when the target is set
  low on purpose.
- Watch for: a failing budget fails at random, because machines vary.
  Keep it a warning.

**D2. Cap each test's time.**
- Applies when: the suite has browser or integration tests.
- Build: set a per-test time limit generous enough for a slow machine. A
  test that needs more is tagged slow on purpose, with the reason in a
  comment.
- Check: before turning it on, list the tests over the cap and split or
  fix them first.
- Watch for: machines vary by about half, so a tight cap fails at
  random.

**D3. Merge the slices' test reports into one.**
- Applies when: tests run in more than one slice.
- Build: each slice uploads its machine-readable report. A final job
  that runs even when a slice failed merges them into one report.
- Check: one report lists every test with its time and its slice. This
  is also the data for D1.
- Watch for: give each slice's upload a unique name, or they overwrite
  each other.

## E. Build once, cache what repeats

**E1. Build the app once and share it.**
- Applies when: several jobs each build the app or its bundle.
- Build: one job builds and uploads the result, and the test jobs
  download it.
- Check: setup time per job falls, and every job tests the same build.
- Watch for: the test jobs now wait for the build job, and the download
  takes time. This pays off when the build takes longer than the
  download, or with many jobs.

**E2. Cache downloads, keyed on the lockfile.**
- Applies when: every run downloads packages, tools or browsers.
- Build: cache them, keyed on the file that pins their versions. Save
  the cache only on `main` and restore it everywhere. Install only what
  the tests use, such as the one browser they run.
- Check: a run after the change shows a cache hit in its log, and the
  step's time drops.
- Watch for: a tool that ignores the cached copy and downloads anyway.
  Caching a whole downloaded container image can be slower than pulling
  it, so measure.

**E3. Cache test results where the language supports it.**
- Applies when: unit tests rerun for code the change did not touch.
- Build: save the test cache from `main` and restore it on branches.
- Check: a rerun shows cached results in the test output.
- Watch for: a value that changes every run, such as a commit hash in
  the environment, makes every result miss.

**E4. Cache container image layers.**
- Applies when: CI builds a container image.
- Build: use the image builder's layer cache in the CI cache store.
- Check: a rebuild with no changes takes seconds.

**E5. Pull images through a mirror.**
- Applies when: jobs pull public images and the registry limits
  anonymous pulls.
- Build: pull through a mirror that has no such limit, or sign in.
- Check: no job fails on a pull limit over a busy day.

## Usually not worth it

- Rebalancing slices when the spread between them is machine noise.
- Bigger or self-hosted runners without a measured trial. They cost
  money or upkeep, and the same jobs can take just as long.
- A merge queue with one or two people merging. It adds a second run per
  change.
- Automatic retries to hide flaky tests. With retries off, flaky tests
  stay visible and get fixed.
- Running only the tests for changed test files as the CI gate. It
  misses the tests that a change to other code breaks. (A5 is a local
  check only; CI still runs everything.)
