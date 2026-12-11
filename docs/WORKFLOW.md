# Branching, review, and checks

This file began as the shared agent team's starter
(`templates/docs/WORKFLOW.md` in coding-agent-setup) and is now Foreman's
own. The agents cite it by section name, so it keeps every heading the
starter has. "Updating the shared team", at the end, says which sections
are Foreman's own and how to bring a newer team in.

## Where the code lives

The repository is on GitHub: `origin` is
`https://github.com/toddawhittaker/foreman` (public). Use `gh` for pull
requests, issues and releases. Add `--json` with a field list for
machine-readable output, and use `gh api repos/toddawhittaker/foreman/...`
for anything `gh` has no command for, such as a PR's changed files.

## Checks

The local check that gates a merge depends on the pull request. A task
pull request into an epic gets the per-task check in "Checking a task
pull request" below. The epic head gets the full `make verify` before its
pull request into `main`, and so does any other pull request into `main`
that changes code. The CI workflow in `.github/workflows/ci.yml` runs on every
pull request into `main`, every push to `main`, and every push to an
`epic/` branch. It can also be run by hand on any branch, from the
Actions tab or with `gh workflow run ci.yml --ref <branch>`; that is the
way to retry a run that failed to start, which GitHub will not re-run.
Such a run tests everything unless a green run already tested the same
tree. A task pull request into an epic branch runs no CI; the
push its merge makes does, and a failure there becomes a fix task at
once. Its jobs run in parallel and
together check the same things as `make ci`, plus the image size limit:
`make verify` is split into a `vet` job (with the Go version and format
checks), a `lint` job and three `test` slices, and a `coverage` job then
merges the slices' coverage and checks the floor. The type check runs
with `e2e`, and `image` builds the container. The `e2e` job runs the
Playwright tests in twelve slices side by side, three workers each, so
the whole run stays under the free plan's limit of 20 jobs at once. Each
slice has a 30-minute time limit. On a push to `main` only, a `go-cache`
job compiles what the tests compile and saves Go's build cache for later
runs to restore; it runs no tests.
`e2e/shards.mjs` packs whole spec files into the slices so each holds
about the same measured time, from each file's median time over a few
green runs in `e2e/shard-times.json`. The slices stay at twelve with
three workers each. A file is packed whole, so a file that outgrows a
slice's share is split into several files, as `i18n.spec.ts` was. A new
spec file counts as the median file and still runs. `e2e/sliceargs.mjs`
prints each slice file as an exact, anchored `/pattern/` argument
(`/\/e2e\/tests\/<escaped path>$/`), so a name never matches another
file or breaks as a regular expression; `make e2e-slice-test` tests it,
and `make typecheck` runs that test, so `make verify`, `make verify-fast`
and CI's e2e job all do. In CI, slice 1 also fails unless every spec
file is in exactly one slice and the files packed are those that
`playwright test --list` finds over all of `tests/`, so a `testMatch` or
`testIgnore` that hides a file shows. If the timings file cannot be
read, the slices fall back to Playwright's own `--shard` split by test
count: locally the slices together still run every test, but in CI
slice 1 fails its check, so an unreadable timings file turns the run
red (slices 2 to 12 alone would run the fallback). When spec files are added, split or grow,
refresh the timings with `make e2e-times RUNS="<run id> <run id> <run
id>"`, from three green full runs (every slice passed, none a partial
re-run of failed jobs; each run's latest attempt is read), within a week
of the runs, while their blob reports are kept. The timing report
below shows each slice's summed test time, so a drifting split shows, and
it warns, never fails, when a spec file has no entry in the timings or,
once each slice's runner speed is allowed for, the heaviest slice runs more
than 20% above the mean of the twelve. A
test
tagged `@looks` runs in all four projects (both themes, at desktop and at
320 px); any other test runs once, in desktop-dark (DESIGN 10).
Each end-to-end test has 30 seconds (`e2e/tests/cap.ts`). A test that
truly needs longer, for example one that waits for the real clock's next
minute, is tagged `@slow` and calls `test.slow()` or sets its own time
limit, with a comment beside the tag that says why. A test that raises
its limit without the tag fails. Split a long test before reaching for
the tag.

After the tests, a `report` job merges the slices' Playwright reports into
one HTML report, the `e2e-report-<attempt>` artifact on the run's page,
kept 14 days. Download it and open `index.html` to see every test, its
time, and the trace of any failure. The same job writes a timing report
to the run's summary page (`.github/ci-timing`): each job's time, the
fastest and slowest e2e slice, each slice's summed test time over its
three workers, and the 20 slowest tests. When the run
takes longer than its 15-minute budget, it adds a warning to the run; it
never fails it. The `ci` job does not wait for it.

A final `ci` job passes
only when every other job passed or was skipped for a reason below. A ruleset on `main` blocks direct
pushes, force pushes and deletion, and requires a pull request whose
branch is up to date with `main` and whose `ci` job passed. Adding a job
never needs a ruleset change. Read a failing run's log with
`gh run view --log-failed`.

A first `changes` job decides whether the build and test jobs (`verify`,
`e2e` and `image`) run. It skips them in three cases. First, when a pull
request or a push to an epic branch changes only files that nothing in the build, the tests or CI
reads: anything under `docs/`, `.claude/` or `.githooks/`, and Markdown
files anywhere outside `.github/`. A pull request is compared with the
base it merges onto. A push is compared with the nearest commit behind it
that a green run tested, not with the previous push, whose run this push
may have cancelled; with no tested commit among the 40 behind it,
everything runs. Second, when an earlier green run
already tested the same git tree, on a pull request or a push. So the
epic pull request into `main` reuses the run on the epic branch's head.
Third, once an epic branch has an open pull request into `main`, a push to it
skips them too: the same push starts the pull request's run, which tests
the branch merged onto `main` and is the run the ruleset reads.
Every full green run records its tree as an artifact named
`tested-tree-<tree hash>`, kept 30 days, so a tree is re-tested on a fresh
runner now and then. Markers from forks' pull requests are ignored. A push
to `main` is never skipped for being documentation only. If the lookup
fails, everything runs; if `changes` itself fails, `ci` fails.

A `trailers` job runs on every pull request into `main`, even when the rest is
skipped. It fails when a commit in the pull request, or its title or body,
credits an AI assistant as co-author, and names the commit. Editing the
title or body does not rerun CI, so an edit is checked at the next push.
GitHub lists
every co-author as a contributor, and a squash merge copies those lines
onto `main`. The job runs `.github/ai-trailer-check`, which reads the same
pattern file as the commit-msg hook (see "Commit messages and pull
requests"), after `.github/ai-trailer-check-test` has tested it.

CI runs on GitHub-hosted `ubuntu-24.04` runners, so the job's operating
system changes only when we change it. A push to a pull request cancels
that pull request's older run. Each job has a time limit: 25 minutes for
the `verify` checks, 30 for each `e2e` slice and 15 or fewer for the
rest.

The repository is public. CI runs whatever code a pull request brings,
so a pull request from anyone outside the repository waits for a
maintainer's approval before its CI runs. The workflow's token can only
read, and pull requests from forks get no secrets.

Dependabot opens weekly pull requests for GitHub Actions, Go modules,
the end-to-end npm packages and the Dockerfile's base image. The
Makefile's tool images, and `@playwright/test` with them, are updated by
hand. GitHub's secret scanning and push protection are on, beside the
local gitleaks hook.

The CI time target is 15 minutes for a full run, the same budget the
`report` job warns about.

### Checking a task pull request

A task agent runs fast checks only. Every command it runs must finish in
under 3 minutes, in the foreground:

- `make verify-fast` (the Go version, format, vet, lint and type
  checks);
- `go test` for the packages it changed, each under `timeout 170`;
- only the end-to-end spec files it edited or added, as `make e2e
  E2E_ARGS="tests/a.spec.ts ... --workers=4"`, split so each run is
  under 3 minutes.

A task agent never runs the full `make verify`, the full `make e2e`,
`make test-game` or `make e2e-game`. The orchestrator runs those, CI
runs the full suite, and failures come back to the agent.

The coding agents' Stop hook runs `make verify-fast` when they finish, so
an agent cannot stop with a format, lint or type error.

The orchestrator then checks the task's head merged with the epic head,
in its own background runs: `make verify-fast`, the race-enabled tests of
the changed packages (`make test-pkgs PKGS="..."`, no coverage floor),
and the browser tests chosen by file, not by task. This stands in for the
full `make verify` because CI runs the whole suite on every push to the
epic branch: check that run for each merge commit, and a failure becomes
a fix task at once. For the browser tests, run every spec that loads a
page using each changed file:

- a template: its handler's page, and the specs that visit that page;
- a script: every page that loads it;
- a locale file: the i18n specs, plus the pages that show its keys.

Find the specs with `grep -l` over `e2e/tests` for the route, template
or element ids, and pass them as `make e2e E2E_ARGS="tests/a.spec.ts
tests/b.spec.ts"`. A change to a file every page uses (`foreman.css`,
`layout.html`, `live.js`, `time.js`, `render.go`, `server.go`, the e2e
helpers) runs the specs for the pages the change is aimed at; CI covers
the rest. Never run the full browser suite for one task.

Heavy runs share the machine with other work. Run one heavy job at a
time, at most two `make e2e` runs at once, and four Playwright workers
each. Wait until the load average is under 20 and 12 GB of memory is
free before starting one.

### Real-game check

An epic that touches server control, world switching, snapshots, mods or
game versions is checked against a real `factoriotools/factorio`
container before its epic pull request: the game must reach "InGame"
with the expected save and mods. The epic's check has two parts:

- **The real-game tests the epic adds or changes.** New game behaviour
  gets a new real-game test, and the epic runs those tests on the images
  they cover, for example `go test -tags game -count=1 -p 1 -v -timeout
  30m -run 'TestRealGameModSettingsApply' ./internal/game/`, with the
  image variables the Makefile's `GAME_GO_TEST` sets.
- **The smoke run, `make e2e-game`.** It drives the real 2.1 image from a
  phone through start, players, restart, stop, and a switch to another
  world and back, then runs the flows in `e2e/game/flows.spec.ts`:
  Generate, Clone, a game setting, `set_new_map`, and a 1.1 world, each
  started and checked over RCON. It needs the pinned 1.1 and 2.1 images
  and takes a few minutes. `E2E_GAME_ARGS` passes Playwright arguments,
  so `make e2e-game E2E_GAME_ARGS=flows.spec.ts` runs one spec.

The full `make test-game` (about an hour, with the resource tests) runs
once before each release instead (see "Releases"). Re-running the
existing real-game tests on every epic stopped finding product bugs after
Epic 9: the bugs the check found came from new tests and from first
contact with an image. A regression in older game code is therefore found
at the release, not at the epic. Run `make test-game` on an epic as well
only when it changes how Foreman starts, stops or reads the game
everywhere (for example the Docker settings of the game container, or the
save reader).

## Local development

You need Go 1.27.5, Docker and `make`. golangci-lint and Playwright run
in pinned images, so you do not install them. `make verify` refuses to
run when your Go differs from `GO_VERSION` in the Makefile, which also
names the build image, so install exactly that version:

```sh
curl -fsSLo /tmp/go.tgz https://go.dev/dl/go1.27.5.linux-amd64.tar.gz
echo "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840  /tmp/go.tgz" | sha256sum -c -
mkdir -p ~/.local/go1.27.5 && tar -C ~/.local/go1.27.5 --strip-components=1 -xzf /tmp/go.tgz
export PATH="$HOME/.local/go1.27.5/bin:$PATH"   # add this line to your shell profile
```

The Makefile sets `GOTOOLCHAIN=local`, so Go never downloads another
toolchain behind your back. Tool caches live in `.cache/` and the
end-to-end packages in `e2e/node_modules/`; both are ignored.

The targets (STACK.md, section 13):

- `make verify`: the Go version check, the format check, `go vet`,
  golangci-lint, the unit tests with the race detector and the 70%
  coverage floor across `internal/`, and a type check of `e2e/`. Run it
  before every commit.
- `make test`: the unit tests and the coverage floor alone. Locally it
  runs the web, game and world packages' tests as small batches on
  `TEST_SHARDS` worker processes (default: one per CPU, limited by available
  memory at 3 GiB each; `TEST_SHARDS=1` runs one process). `make
  test-shards` shows the count without testing.
  Under `CI` the default is one process, but the CI workflow passes
  `TEST_SHARDS=auto`, so CI uses the same pool.
- `make test-pkgs PKGS="./internal/mods ./internal/web"`: the race-enabled
  tests of the named packages only, without coverage or the floor. The
  web, game and world packages among them use the same queue as `make test`.
- `make lint` and `make fmt`: check or rewrite formatting, and lint.
- `make build`: the static binary at `bin/foreman`.
- `make run`: serve locally on port 8080, with data in `.dev-data/`. It
  runs with `FOREMAN_HOST_DATA_DIR` set, and your own user
  and group IDs as the game's. It talks to Docker through `DOCKER_HOST`
  (the default socket if unset), so you need a Docker socket you can use to
  start a game. Without one the Server page shows "Unknown" with the
  reason, and the other pages work.
- `make e2e`: build the binary and the fake game, and run the Playwright
  and axe tests in the Playwright image. No real Docker or game is used.
- `make design-export`: write the component page (`/design`) as one
  standalone HTML file per group, with the stylesheet, fonts and a README,
  to `dist/design/`, which git ignores. It renders the same templates
  in-process, so no server needs to run.
- `make image`: build the container image as `foreman:dev`.
- `make deploy`: build the image from your checkout and restart only the
  Foreman service in a local Docker Compose stack. Nothing in the
  repository names a stack, so set `DEPLOY_DIR` to its folder, either as
  `make deploy DEPLOY_DIR=/path/to/stack` or once in `local.mk` in the
  repository root (git ignores that file):

  ```make
  DEPLOY_DIR = /path/to/stack
  ```

  The service is `foreman` and the image `foreman:dev` unless you set
  `DEPLOY_SERVICE` or `DEPLOY_IMAGE` there too. Only Foreman is
  recreated, so the proxy and a running game keep going. The target waits
  up to `DEPLOY_TIMEOUT` seconds (120) for the container to report
  healthy, fails if it does not, and prints the image ID and the commit.
  It refuses a checkout with uncommitted changes unless you pass
  `FORCE=1`, so what runs matches a commit.
- `make vuln`: govulncheck. It needs the network, so it is not in
  `verify`.
- `make ci`: `verify`, `e2e` and `image` in turn: everything CI checks,
  in one local run.
- `make tidy`: `go mod tidy`.
- `make test-game`: run the real-game tests in `./internal/game/` and
  `./internal/web/` against the real Docker daemon and the game test
  images (STACK.md, section 1), one package at a time (`-p 1`), because
  both bind the game's UDP port.
  `TAG=1.1`, `2.0` or `2.1` runs one. It does not download the game
  images: pull each one first with the `docker pull` command in the error
  it prints. It starts containers named `foreman-e3test-*` and removes
  them, with their data under `.cache/test-game/`. The tests run the
  latest patch of each line only (1.1.110, 2.0.77 and 2.1.24), and the
  target checks that each image it needs is on the host before any test
  starts. It runs everything but the resource count's tests within 75
  minutes, then those tests as `make test-game-resources` does. The
  resource tests run even when the rest fail, and the target ends with
  the first failure's status.
- `make test-game-resources`: run only the resource count's real-game
  tests (SPEC 5.6), with their own limit of 90 minutes, after the same
  image check. `TAG` works as for `make test-game`. They take most of a
  full run: about 44 minutes for the three lines, against about 14 for
  the rest.
- `make e2e-game`: run the phone scenario against the real 2.1 game image.
  It needs that image on the host (it prints the `docker pull` to run) and
  a Docker socket (`DOCKER_SOCK`, `/var/run/docker.sock` by default).
  **Run it only on a development machine.** It gives the Playwright
  container the host's Docker socket, which is root on that host, and it
  runs on a Docker network of its own that it creates and removes. Do not
  run it in CI or on a shared or production host.

The first `make verify` or `make e2e` pulls the pinned images and runs
`npm ci` in `e2e/`; later runs reuse them. An epic that touches server
control, world creation (Generate, Clone), game settings, world switching,
snapshots, mods or game versions gets the real-game check ("Real-game
check") before its pull request; the full `make test-game` runs before
each release.

Every end-to-end test fails when its Foreman process writes an ERROR log
line the test did not declare. A test that causes an error on purpose
declares the line with `foreman.expectError(text or regexp)`, and a
declaration that matches no line fails the test, so declarations cannot go
stale. Foreman stops when the test ends and the check then reads its whole
output, but an error written by background work after the last assertion
can still be missed, so a test waits for what its action sets running
(a download, a switch) to finish before it ends.

## Branches

- `main` is always releasable. It changes only through a pull request.
- A change to the vision, the spec, the stack, `CLAUDE.md` or this file
  that is not part of an epic goes on a short-lived branch named
  `docs/<slug>` and reaches `main` by a pull request. An epic that depends
  on the change is cut after that merge.
- Each epic in the SPEC.md epic list gets a long-lived branch named
  `epic/<n>-<slug>`, for example `epic/1-server-control`. It also changes
  only through a pull request.
- Work happens on short-lived task branches cut from the epic branch,
  named `<epic-slug>/<task>`. A task branch is merged into its epic by
  pull request, squash merge. The orchestrator merges it with `gh pr
  merge --squash` once the per-task check ("Checks") passes; no person
  reviews a task pull request.
- A one-off change that belongs to no epic goes on a short-lived branch
  cut from `main`, named `fix/<slug>` (or `chore/<slug>` when it changes
  no product behaviour), and reaches `main` by a pull request.
- When an epic's acceptance criteria are met and its epic-level review is
  done, the epic branch is merged into `main` by pull request with a merge
  commit, so the epic's history is kept.
- To bring `main` into an epic branch, cut a short-lived branch from the
  epic, merge `main` into it, and open a pull request back into the epic.
- Branches are deleted on merge.

## Epic plans

An epic's detailed plan, `docs/EPIC-<n>.md` or `docs/EPIC-<slug>.md` for
a fix batch (its rulings, task table and
check steps), lives only on the epic branch, so every agent working from a
checkout can read it.

- Code comments, tests and other docs cite SPEC.md sections or ADRs, never
  the plan, because the plan goes away.
- The epic's last task folds the plan's lasting rules into SPEC.md in a
  sentence or two each, puts any "why" a later reader will ask into an
  ADR, and deletes the plan.
- Parallel task pull requests do not edit `docs/STATUS.md`, because they
  would all conflict on it. Each one puts the gaps and known limits it
  leaves, and the ones it fixed, in its pull request body instead. The
  closing task (the fold) updates STATUS's current-state lists from those
  bodies: it adds the epic's new known limits and gaps to their areas,
  removes the ones it fixed, and updates the header and the gates. It
  never adds a per-epic section. This overrides the shared `epic-run`
  skill's wording for this repository.
- The closing task also refreshes `e2e/shard-times.json` with `make
  e2e-times` from the epic branch's green full runs when the epic added,
  split or grew spec files, and commits it (see "Checks").
- So `main` never holds a plan at a merge. Git history keeps it.

Before a feature epic's plan is written, the architect agent designs it
(not for small fix batches). It reads wide: docs/VISION.md, the epics
still to come and the open issues for the area. For each significant
choice it gives the smallest change and the shape the area should have,
recommends the smallest change unless the choice is hard to undo, and
brings large gaps to me to decide.

At each milestone gate in SPEC.md, the architect also reviews the whole
system, one area per run, for layers and boundaries that local decisions
have bent. I pick which findings become an epic.

The shared `epic-run` skill calls the epic's last task the closing task;
here it is also called the fold. A fix batch's branch is named
`epic/fix-<slug>`, for example `epic/fix-last-seven`.

## Agents on other machines

In T3 Code the orchestrator can start agents on my other linked
machines. Each gets its own git worktree there, so several can work on one
machine at once without touching each other's files.

### Finding the machine and the project

- `t3_environment_links` lists the linked machines. Use only those with
  `status: "reachable"`, and note each one's `environmentId`.
- `t3_project_list` with that `environmentId` lists its projects. Pick the
  one whose `repositoryIdentity.canonicalKey` is
  `github.com/toddawhittaker/foreman`; its `id` is that machine's
  `projectId`. The ids differ per machine, so never reuse one machine's.
- The orchestrator's own address goes in every prompt: `t3_environment_read`
  gives its `environmentId`, and `orchestrator_capabilities` gives its
  thread id as `parentThreadId`.

### Starting the agent

`delegate_task` on another machine runs in that machine's main checkout:
only one agent can run there at a time, and it can clobber uncommitted
work. For a worktree, call `t3_thread_launch` with:

```json
{
  "environmentId": "<that machine>",
  "projectId": "<that machine's project id>",
  "title": "<short task name>",
  "workspaceStrategy": {
    "type": "worktree",
    "baseRef": "<a branch name that exists on origin>",
    "branch": "<new branch for this agent>",
    "startFromOrigin": true
  },
  "modelSelection": {"provider": "claudeAgent", "model": "<model id>",
                     "options": [{"id": "effort", "value": "<low|medium|high>"}]},
  "runtimeMode": "full-access",
  "clientRequestId": "<unique id; reuse it only to retry this same launch>",
  "message": "<the full prompt>"
}
```

- `baseRef` is a branch name, never a commit hash. That machine's checkout
  usually has not fetched the commit, and the launch fails at once ("git
  worktree add failed"). To start at an exact commit, name the branch and
  tell the agent to run `git fetch origin && git reset --hard <commit>`
  (or `git checkout --detach <commit>`).
- To stack on unmerged work, use that work's branch as `baseRef`, and tell
  the agent to merge the real base branch in before it opens its PR.
- The worktree appears at `~/.t3/worktrees/foreman/<branch>` there.
- A failed launch leaves a thread with `status: "failed"`. Read it with
  `t3_thread_read` (`view: "activity"`), fix the cause, and launch again
  with a new `clientRequestId`.

### What every remote prompt contains

The agent knows only what the prompt says. No scratchpad file, session
memory or local path reaches that machine, so everything goes inline:

- The branch, the base commit, the files the agent may touch, what done
  looks like, and the agent file to follow (`.claude/agents/<role>.md`).
- Machine setup. Tools may not be on PATH in a non-interactive shell, so
  say how to get them. If a prerequisite (browsers, a CLI) is missing, the
  agent installs it when that is quick and harmless, or else reports at
  once.
- Quiet waits: "Run long test suites in the background with output to a
  log, wait with one Monitor or until-loop, and post nothing while
  waiting." If the agent tends to end its turn while waiting: "Wait in one
  foreground command (`until ...; do sleep 20; done` with a long timeout).
  Never end your turn while checks are still running."
- No needless stops: "Settle small choices yourself and list them in the
  report. Stop only for a choice the plan cannot settle."
- The report step, always last. A remote thread's end does not wake the
  orchestrator, so the report must arrive as a message:

  > LAST STEP, required: send your report to the orchestrator with
  > `mcp__t3-code__t3_thread_send` (load it with ToolSearch first if
  > needed): environmentId "<orchestrator's environmentId>", threadId
  > "<orchestrator's threadId>", mode "queue", message = your report.
  > Then end your turn.

  The report says what was checked or built and on which commit; the PR
  number and head commit if it opened or pushed one; the exact commands
  run, with pass and fail counts and the first error line of each failure;
  and anything left undone or any choice it stopped on. It stays under
  about 25 lines.

### While agents run

- Do not poll. Reports arrive as messages to the orchestrator's thread.
- To redirect or stop a running agent, `t3_thread_send` with its
  `environmentId` and `threadId`: `mode: "steer"` while its turn runs,
  `"auto"` or `"queue"` otherwise. A stopped agent kills only the processes
  and containers it started, sends its report by the same step, and ends.
- Keep a backstop: a recurring CronCreate at off-minutes (for example :13
  and :43) that reads only threads whose report is overdue, with
  `t3_thread_read` at `limit: 1` and `afterPosition: 10000` for the status.
  A thread that is `completed` or `failed` with no report and no PR has
  stopped on a question, a blocker or an error. Read its last message
  (`afterPosition` = `itemCount - 2`, `maxCharsPerItem` 2500), rule on it,
  and send the ruling.

### Cleanup

When an agent's PR has merged, or its work is abandoned, remove its
worktree and branch on that machine. Never remove a worktree before its PR
merges: the agent may be needed again for a CI fix.

## Code style

- Comments say why, never history. Do not write issue or PR numbers, epic
  or task names, review codes, "ruling N", or pointers into epic plans.
  Cite a SPEC.md section or an ADR instead.
- Do not copy a helper. Search for one that does the job and import it; if
  two places need the same code, move it into a shared module.
- A value that must match in two files or processes is one exported
  constant, not two values and a comment.

## Where CSS goes

The stylesheet's parts sit under `internal/web/static/css/` (DESIGN 11).
Tokens, base, buttons, tables, plates, forms, messages, controls,
flowsteps, shell, modportal and modsettings are shared parts: they say how
a component looks everywhere. The files under `pages/` are page parts.

- To change how a shared component looks, I edit its shared part. I don't
  add a page rule that overrides it, even when only one page shows the
  problem today.
- A page rule is only for something only that page has. It carries a
  one-line comment saying why the page needs it.
- No page rule restyles a shared component. A shared class is one a
  shared part's selector ends on. A page rule that sets a property (a
  custom property counts only when a shared part reads it) restyles one
  when its selector ends on a shared class, or ends on an element with
  no class or id of its own that it reaches from a shared class through
  child or descendant combinators, past any unnamed compounds, as in
  `.card > p`, `.field [hidden]` or `.card dd code`. A sibling of a
  shared class (`.card + p`), a `:not()` or `:has()` of one, and htmx's
  state classes are not restyles.
- A partial (a `{{define}}` in a template) that pages of more than one page
  part include is a shared component, so its rules go in a shared part, an
  existing one or a new one named for it.
- The Console's and Chat's log lines sit in a shadow root, which
  `foreman.css` does not reach, so their rules go in `static/log.css`
  (DESIGN 8.5, 11).
- This holds in a UI hill climb too. The climb may change what the spec
  asks for, but not this structure, and its brief cites this section.

`TestPagePartsDoNotRestyleSharedComponents` in
`internal/web/stylesheet_test.go` enforces it, with no exceptions.
`TestSharedPartialsAreStyledInSharedParts` fails on a class that a partial
writes and only page parts name, when pages of more than one page part
reach that partial; a page belongs to each page part whose own classes its
template writes, or, when it writes none, whose own classes it and the
partials it reaches write, so there is no table to keep.
`TestStylesheetHasNoDeadSelectors` fails on a class or id
selector that no template, script or Go string literal uses; a name built at
run time goes in `builtNames` with where it is built. It also reads
`log.css`, and fails on a custom property that nothing reads with `var()` or
`getPropertyValue`.

## Pull requests

Every pull request cites the SPEC.md and STACK.md sections it serves and
says how it was verified. The template, in
`.github/pull_request_template.md`, asks for both. The check "Checks"
names for its kind must pass. An epic pull request must be up to date with `main` before it is
merged. Task pull requests into an epic need not be; they are updated only
when GitHub reports a conflict.

There are four kinds of pull request:

- A **task pull request**, from a task branch into its epic, is squash
  merged by the orchestrator once the per-task check passes. Its reviews
  start as it lands, and one more pass covers the epic head (`epic-run`,
  step 9).
- An **epic pull request**, from an epic branch into `main`, is opened
  only after every task pull request has landed, the reviewers named in
  the `epic-run` skill have run over the epic head, every required finding
  is fixed or explicitly deferred, and the full local checks are green.
  Only I merge an epic pull request into `main`.
- A **documents pull request**, from a `docs/<slug>` branch into `main`,
  changes only the vision, the spec, the stack, `CLAUDE.md` or this file.
  Only I merge it.
- A **one-off pull request**, from a `fix/<slug>` or `chore/<slug>` branch
  into `main`, makes one small change that belongs to no epic. Only I
  merge it.

Group small related changes into one pull request, or put them on the
current epic branch. I merge every pull request into `main` myself. The
team opens it, brings it up to date with `gh pr update-branch` when
`main` has moved, reports, and stops; it never turns on auto-merge for
one.

The merger agent lands a list of task pull requests, or one that
conflicts. It reruns the merge check its prompt names (`make verify` when
it names none) at most twice when a failure looks like a flake, and
escalates anything else. It never edits code to make a check
pass.

## Writing as the author

Everything the team writes into this repository reads as if its author
wrote it: commit messages, pull request titles and bodies, issues, and
every document, such as the vision, the spec, the stack, decision records,
epic plans, `docs/STATUS.md` and `HANDOFF.md`. Write in the first person
("I chose one server because…") or state the thing itself ("Move the
check so…", "The product runs on one server because…"). Never refer to
the author in the third person: not "the user", "the owner", "the
maintainer" or their name as the one who asked, decided or approved, and
not "as requested". A person who uses the product is still "a user"; this
rule is about the author. A squash merge copies a pull request body into
the history on `main`, so the body is history too.

## Commit messages and pull requests

Write a commit message in plain English: what changed and why, in
complete sentences, and in the author's voice ("Writing as the author").

A commit message credits no AI assistant: no co-author line that names
one (Claude, Anthropic, Copilot, ChatGPT, OpenAI, Gemini, Cursor or
Codex, as a whole word) and no line that starts "Generated with" or
"Generated by" and then names one. A quoted mention of such a line
passes. The person who commits owns the change, whatever helped write
it. The `commit-msg` hook in `.githooks/` refuses a message that has such
a line. Agents write commit messages themselves, so the empty
`attribution` in `.claude/settings.json`, which stops Claude Code adding
its own line, is not enough; the hook is. The hook reads its pattern from
`.githooks/ai-credit.pattern`. The CI `trailers` job checks every commit,
title and body of a pull request against the same file (see "Checks"),
so the two cannot drift apart.

## Secret scanning

A pre-commit hook runs gitleaks on staged changes. Enable it once per
clone:

```sh
git config core.hooksPath .githooks
```

Install gitleaks from https://github.com/gitleaks/gitleaks/releases or
your package manager. Files that legitimately contain secret-shaped
strings are allowlisted in `.gitleaks.toml`.

## Dependencies

Versions are pinned exactly and the lockfile is committed. Each world
records its exact game version and runs the game image by that version tag
(ADR 0005), per the vision's "Pinned, never drifting" principle. The game
test images are pinned by digest (STACK.md, section 1).

## Releases

A release is a `v*` tag on a commit on `main`. The workflow
`.github/workflows/release.yml` builds, pushes and attests the image
(SPEC 14.21, ADR 0043). Only I push a release tag.

To try the workflow without publishing, run it by hand
(`workflow_dispatch`, from the Actions tab or `gh workflow run
release.yml`). Only the `dry-run` job runs: it builds both platforms,
builds `linux/amd64` twice to show the digests match, and pushes
nothing.

1. **Run the full real-game check.** `make test-game` on the commit to
   be tagged must pass (about an hour; it binds UDP 34197, so stop any
   game on the host first). A failure is fixed on `main` before the tag.
2. **Pick the version.** `vX.Y.Z` for a final, `vX.Y.Z-rc.N` for a
   release candidate. A release candidate is optional: use one when a gate
   or a hand check should run on the published image first, as Epic 11b
   did. The version must be higher than every earlier tag and its commit
   must descend from the highest one's.
3. **Push the tag.** `git tag vX.Y.Z <commit> && git push origin vX.Y.Z`.
   The tag ruleset ("release tags", `refs/tags/v*`) then forbids moving or
   deleting it.
4. **Approve the run.** The `publish` job waits in the `release`
   environment for my approval. I approve only after checking that the tag
   is on `main` and is a higher version than the last one. Approve in a
   browser: the GitHub mobile app has no "Review deployments" button.
   Approve or reject promptly, because a run waiting for approval holds
   the release queue (for up to 30 days), and a third tag pushed meanwhile
   cancels the second waiting run.
5. **Check the result.** The run's summary names the version, commit and
   digest. Check that the index lists `linux/amd64` and `linux/arm64`,
   that an anonymous pull works, and that the verify command in
   docs/OPERATOR.md passes for the new tag. After the first publish of a
   new package, check on GitHub that the GHCR package is public; a package
   linked to this public repository inherits its visibility, and only the
   web page can change it.
6. **For a final,** the `release-page` job creates the GitHub Release with
   a short fixed body: the image with its digest, the verify command, a
   note that `gh` must be signed in and that `--format json` shows the
   commit in `sourceRepositoryDigest`, and a link to the upgrade steps in
   docs/OPERATOR.md. I edit the real upgrade notes in by hand afterwards. Check that
   `https://api.github.com/repos/toddawhittaker/foreman/releases/latest`
   answers the new tag, since the update check (SPEC 14.10) reads it.

When something goes wrong:

- **The workflow refused a well-formed version tag above the current
  highest,** because its commit is not on `main`, it does not descend
  from the highest tag, or I rejected the approval. That tag stays the
  highest and would refuse every later tag. Delete it before the next
  release: lift the ruleset briefly, delete the tag locally and on
  GitHub, and put the ruleset back. A malformed or lower tag needs
  nothing, since it never becomes the highest.
- **A transient failure,** such as a registry 401 or timeout or a failed
  tag fetch, needs only "Re-run failed jobs".
- **`attest` failed after the image was pushed.** Use "Re-run failed jobs"
  only. "Re-run all jobs" stops at the already-published check and leaves
  the image unattested.
- **A fix is needed after a release candidate.** It goes to `main` as its
  own pull request, and the next tag is the next rc number. A tag is never
  moved or reused.

## Updating the shared team

The agents, skills, hooks, output style and process rules under `.claude/`
are a copy of the shared team in
`https://github.com/toddawhittaker/coding-agent-setup`.
`.claude/team-version` records the commit they were copied from. To bring
a newer team in, on a branch cut from `main`:

```sh
cd ../coding-agent-setup && git pull
scripts/sync.sh ../foreman
```

Read the diff, then open a one-off pull request. The sync treats files in
two ways.

It replaces everything under `.claude/agents/`, `.claude/skills/`,
`.claude/hooks/`, `.claude/output-styles/` and `.claude/team/`. Never edit
those here. A rule only Foreman has goes in CLAUDE.md, "Project rules", in
this file, or in docs/REVIEW.md under the heading for its role. A rule
every project should have is changed in the shared team, then synced.

It never replaces a starter file, which is Foreman's own. For each one
that differs from the starter it prints `kept`, with what the starter
gained since the last sync. Bring that over by hand, under the heading
of the same name:

| Starter file | How Foreman's copy differs |
|---|---|
| `docs/WORKFLOW.md` | Every starter heading is kept and filled in. Foreman's own sections are "Checking a task pull request", "Real-game check", "Agents on other machines", "Where CSS goes", "Releases" and this one. "Epic plans" keeps the starter's heading but overrides `epic-run` on STATUS: the fold updates its current-state lists and never adds a per-epic section. |
| `docs/REVIEW.md` | Every starter heading is kept and filled in. |
| `.claude/settings.json` | The starter's hooks and `attribution`, plus `gh pr merge` and the two `gh api` permissions, the model and the effort level. |
| `.githooks/pre-commit`, `.githooks/commit-msg`, `.githooks/ai-credit.pattern`, `docs/adr/0000-template.md` | The same as the starter, so the sync says nothing about them. Keep them that way: change the shared team instead. `.github/ai-trailer-check` and its test read the pattern file; run the test after the pattern changes. |

CLAUDE.md follows `.claude/skills/project-setup/CLAUDE-FORMAT.md`: it
points to `.claude/team/RULES.md` and never copies from it. After a sync,
check that each section name the shared files cite still exists here:

```sh
grep -rhoE '(WORKFLOW|REVIEW|CLAUDE)\.md`?,? "[^"]+"' .claude/agents .claude/skills .claude/team | sort -u
```
