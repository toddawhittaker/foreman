# Branching, review, and checks

## Where the code lives

The repository is on GitHub: `origin` is
`https://github.com/toddawhittaker/foreman` (public). Use `gh` for pull
requests, issues and releases. Add `--json` with a field list for
machine-readable output, and use `gh api repos/toddawhittaker/foreman/...`
for anything `gh` has no command for, such as a PR's changed files.

## Checks

`make verify` run locally on a PR's head commit is the check that gates
every merge, and the orchestrator or the merger agent runs it before
merging. The CI workflow in `.github/workflows/ci.yml` runs on every
pull request into `main`, every push to `main`, and every push to an
`epic/` branch. A task pull request into an epic branch runs no CI; the
push its merge makes does, and a failure there becomes a fix task at
once. Its jobs run in parallel and
together check the same things as `make ci`, plus the image size limit:
`make verify` is split into `vet`, `lint` and `test` jobs, the type check
runs with `e2e`, and `image` builds the container. The `e2e` job runs the
Playwright tests in twelve slices side by side, three workers each, so
the whole run stays under the free plan's limit of 20 jobs at once. A test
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
fastest and slowest e2e slice, and the 20 slowest tests. When the run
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
onto `main`. The pattern lives in `.github/ai-trailer-check`, which the
commit-msg hook also runs (see "Secret scanning").

CI runs on GitHub-hosted `ubuntu-24.04` runners, so the job's operating
system changes only when we change it. A push to a pull request cancels
that pull request's older run. Each job has a time limit: 25 minutes for
the `verify` checks and 15 or fewer for the rest.

The repository is public. CI runs whatever code a pull request brings,
so a pull request from anyone outside the repository waits for a
maintainer's approval before its CI runs. The workflow's token can only
read, and pull requests from forks get no secrets.

Dependabot opens weekly pull requests for GitHub Actions, Go modules,
the end-to-end npm packages and the Dockerfile's base image. The
Makefile's tool images, and `@playwright/test` with them, are updated by
hand. GitHub's secret scanning and push protection are on, beside the
local gitleaks hook.

## Local development

You need Go 1.27.4, Docker and `make`. golangci-lint and Playwright run
in pinned images, so you do not install them. `make verify` refuses to
run when your Go differs from `GO_VERSION` in the Makefile, which also
names the build image, so install exactly that version:

```sh
curl -fsSLo /tmp/go.tgz https://go.dev/dl/go1.27.4.linux-amd64.tar.gz
echo "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840  /tmp/go.tgz" | sha256sum -c -
mkdir -p ~/.local/go1.27.4 && tar -C ~/.local/go1.27.4 --strip-components=1 -xzf /tmp/go.tgz
export PATH="$HOME/.local/go1.27.4/bin:$PATH"   # add this line to your shell profile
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
  starts. It runs everything but the resource count's tests within 30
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
`npm ci` in `e2e/`; later runs reuse them. Run `make test-game` and `make
e2e-game` before an epic pull request that touches server control, world
creation (Generate, Clone), game settings, world switching, snapshots, mods
or game versions.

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
- Each epic in the SPEC.md epic list gets a long-lived branch named
  `epic/<n>-<slug>`, for example `epic/1-server-control`. It also changes
  only through a pull request.
- Work happens on short-lived task branches cut from the epic branch,
  named `<epic-slug>/<task>`. A task branch is merged into its epic by
  pull request, squash merge. The orchestrator merges it with `gh pr
  merge --squash` once it has checked the work and `make verify`
  passes; no person reviews a task pull request.
- When an epic's acceptance criteria are met and its epic-level review is
  done, the epic branch is merged into `main` by pull request with a merge
  commit, so the epic's history is kept.
- To bring `main` into an epic branch, cut a short-lived branch from the
  epic, merge `main` into it, and open a pull request back into the epic.
- Branches are deleted on merge.

## Epic plans

An epic's detailed plan, `docs/EPIC-<n>.md` (its rulings, task table and
check steps), lives only on the epic branch, so every agent working from a
checkout can read it.

- Code comments, tests and other docs cite SPEC.md sections or ADRs, never
  the plan, because the plan goes away.
- The epic's last task folds the plan's lasting rules into SPEC.md in a
  sentence or two each, puts any "why" a later reader will ask into an
  ADR, and deletes the plan.
- Parallel task pull requests do not edit `docs/STATUS.md`, because they
  would all conflict on it. Each one puts its proposed STATUS line (what it
  delivered, gaps left) in its pull request body instead. The fold task
  writes the epic's STATUS section once, from those bodies.
- So `main` never holds a plan at a merge. Git history keeps it.

Before a feature epic's plan is written, the architect agent designs it
(not for small fix batches). It reads wide: docs/VISION.md, the epics
still to come and the open issues for the area. For each significant
choice it gives the smallest change and the shape the area should have,
recommends the smallest change unless the choice is hard to undo, and
brings large gaps to the user to decide.

At each milestone gate in SPEC.md, the architect also reviews the whole
system, one area per run, for layers and boundaries that local decisions
have bent. The user picks which findings become an epic.

## Agents on other machines

In T3 Code the orchestrator can start agents on the user's other linked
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
Tokens, base, buttons, tables, plates, forms, messages, controls and shell
are shared parts: they say how a component looks everywhere. The files
under `pages/` are page parts.

- To change how a shared component looks, I edit its shared part. I don't
  add a page rule that overrides it, even when only one page shows the
  problem today.
- A page rule is only for something only that page has. It carries a
  one-line comment saying why the page needs it.
- No page rule restyles a shared component: a rule in a page part whose
  selector ends on a shared class and sets a property is a restyle.
- The Console's and Chat's log lines sit in a shadow root, which
  `foreman.css` does not reach, so their rules go in `static/log.css`
  (DESIGN 8.5, 11).
- This holds in a UI hill climb too. The climb may change what the spec
  asks for, but not this structure, and its brief cites this section.

`TestPagePartsDoNotRestyleSharedComponents` in
`internal/web/stylesheet_test.go` enforces it. The restyles that predate the
rule are listed there in `pageRestylesToFix`, owned by issue #1017; that
list only shrinks.

## Pull requests

Every pull request cites the SPEC.md and STACK.md sections it serves and
says how it was verified. The template, in
`.github/pull_request_template.md`, asks for both. `make verify` must
pass. An epic pull request must be up to date with `main` before it is
merged. Task pull requests into an epic need not be; they are updated only
when GitHub reports a conflict.

There are two kinds of pull request, merged by different people:

- A **task pull request**, from a task branch into its epic, is squash
  merged by the orchestrator once it has checked the work and `make verify`
  passes. Review happens once, later, over the whole epic.
- An **epic pull request**, from an epic branch into `main`, is opened
  only after every task pull request has landed, the reviewers named in
  the `epic-run` skill have run over the epic head, every required finding
  is fixed or explicitly deferred, and the full local checks are green.
  Only the user merges an epic pull request into `main`.

Group small related changes into one pull request, or put them on the
current epic branch. Auto-merge is on for the repository, so merge on
green is `gh pr merge <n> --auto --squash --delete-branch`, after
`gh pr update-branch` when `main` has moved.

The merger agent lands a list of task pull requests, or one that
conflicts. It reruns `make verify` up to twice when a failure looks like a
flake, and escalates anything else. It never edits code to make a check
pass.

## Secret scanning

A pre-commit hook runs gitleaks on staged changes. Enable it once per
clone:

```sh
git config core.hooksPath .githooks
```

Install gitleaks from https://github.com/gitleaks/gitleaks/releases or
your package manager. Files that legitimately contain secret-shaped
strings are allowlisted in `.gitleaks.toml`.

The same hooks folder holds a commit-msg hook. It refuses a commit message
that names an AI assistant as a co-author (a `Co-authored-by:` line for
Claude or Anthropic, or a "Generated with Claude Code" line). Agents write
commit messages themselves, so Claude Code's own attribution setting cannot
stop such a line; this hook does. CI runs the same check on every pull
request (see "Checks").

## Dependencies

Versions are pinned exactly and the lockfile is committed. Each world
records its exact game version and runs the game image by that version tag
(ADR 0005), per the vision's "Pinned, never drifting" principle. The game
test images are pinned by digest (STACK.md, section 1).
