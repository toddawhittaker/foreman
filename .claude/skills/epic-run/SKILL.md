---
name: epic-run
description: Use when the orchestrator starts or continues an epic (a feature epic or a batch of fixes) and must take it from a new branch to a green epic pull request ready for the user to merge.
---

# Running an epic end to end

An epic is one deliverable slice of the product, built as several small
tasks. The main session orchestrates; agents do the work
(`.claude/team/RULES.md`, "How work gets done"). Plans and the closing
task follow docs/WORKFLOW.md, "Epic plans".

Keep the run's place in `HANDOFF.md` at the repository root, so it
survives a context reset (`.claude/team/RULES.md`, "Keeping your place").
Its first line names the epic branch (`Branch: <name>`). Record every
ruling there and add a dated line to its log as each step finishes. Append
that line in the same batch of tool calls as the next real action, never
as a step by itself.

## Steps

1. **Branch.** `git fetch origin`, then cut `epic/<n>-<name>` from the
   current `origin/main` commit, and write that commit down. A fix batch
   has no number in the SPEC.md epic list: name its branch
   `epic/fix-<name>` and its plan `docs/EPIC-fix-<name>.md`, and use
   those two names wherever the steps and the template below say
   `epic/<n>-<name>` and `docs/EPIC-<n>.md`.
2. **Design (feature epics only).** Run architect before writing the plan.
   Fix batches skip this.
3. **Plan.** Write `docs/EPIC-<n>.md` (tasks, owner agent, model, files
   each task may touch, issues it closes), in the author's voice
   (docs/WORKFLOW.md, "Writing as the author"), and land it on the epic branch
   through a plan PR. In the first epic there is no `make verify` yet,
   so that plan PR's check is a read of its diff. In that epic, give the
   task that creates the `Makefile` the commands and local development
   parts of docs/WORKFLOW.md to fill in as well, so later tasks and
   merger can read them. Ask the user plan questions with AskUserQuestion,
   a few to a round as the `interview` skill says, never in a block of
   text: the recommendation listed first, and each alternative with what
   it gains and costs.
   **Then stop for the user's approval.** Show the plan itself, not just a
   link: each task with its owner agent, model, files and issues, the
   waves, and the rulings made. Spawn no task agent until the user
   approves, unless the request already said to run the epic through
   without stopping. Record the approval in `HANDOFF.md`. The epic head
   once the approved plan's PR has merged is the base for every wave-one
   agent; write it down too.
4. **Split tasks** so no two agents edit the same files. When files must
   overlap, chain them: the later task starts from the earlier task's
   head as soon as that head passes step 7, without waiting for its
   merge or its review. After the earlier PR squash-merges, the later
   agent merges the epic branch in (or merger rebuilds its branch by
   diff-apply), so its PR shows only its own change.
5. **Pick models** per `.claude/team/RULES.md`, "Orchestration rules":
   Haiku for mechanical work, and otherwise the model and effort in the
   agent's file, unless CLAUDE.md, "Project rules", says otherwise.
6. **Write the shared rules file** in the scratchpad (template below) and
   point every task prompt at it. Each prompt adds the task row, the base
   commit, the files in scope, and what done looks like.
7. **Verify each report** before merging: read the diff, check that the
   files it claims are in the PR (`gh pr view <n> --json files`), and
   rule on anything it did outside its file list. A test it marked as
   expected to fail is a finding, not a pass: the task that fixes the
   code removes the mark. Then run the per-task
   check in your own background runs: the repo-wide fast checks (format,
   lint, typecheck), the unit tests for the changed packages or modules
   only, with the race detector or its equivalent on and no coverage
   floor, and the end-to-end tests for the pages the task touched (see
   `ci-speed` TECHNIQUES.md, A5). The fast checks and the unit-test
   subset stand in for `make verify` only when continuous integration
   (CI) runs the full suite on each push to the epic branch and you read
   that run after each merge; otherwise run `make verify` in their
   place. The end-to-end tests for the touched pages run either way. The
   cost of the subset: a change that breaks code importing it is caught
   by CI after the merge, not before. Where CI runs on the epic branch,
   check the run for each merge commit (`gh run list --branch
   epic/<n>-<name> --commit <merge commit>`) when it finishes, not just
   the newest run; a failure becomes a fix task at once. Note its total time
   and slowest job, or take them from merger's report. When a full run
   is over the CI time target in docs/WORKFLOW.md, "Checks", tell the
   user in your next report and suggest the `ci-speed` skill. Do not
   start it inside the epic.
8. **Land with gh.** Once a task PR passes step 7, run `gh pr merge
   --squash --match-head-commit <the commit you checked> <n>`, so a push
   made since the check cannot land unchecked. Confirm it merged, and
   delete its branch unless another open PR is based on it. A task PR
   into the epic has no human review; the user reviews
   once, at the epic level. Never merge a PR into `main`; that is the
   user's. A PR that brings `main` into the epic needs a merge commit,
   so merge it yourself, never through merger. Hand merger a list of
   task PRs when there are several to land, or a stacked branch to
   rebuild (step 4). Give it the per-task check as the commands to run,
   say whether to wait for CI on each PR (only when
   CI runs on task PRs), and give it the 30-minute limit from Gotchas.
   Merge only after reading the check result: never chain `gh pr merge`
   after a wait in one command.
9. **Reviews, per task as it lands.** As soon as a task PR merges, start
   its reviews in the background on a read-only worktree at that merge
   commit, scoped to the task's diff, while the next tasks run:
   - code-reviewer always;
   - security-reviewer when the task touches sign-in, sessions,
     permissions, file paths or uploads, requests to addresses a user
     chose, webhooks, database queries built from input, or secrets;
   - a11y-reviewer when it touches the web UI;
   - devops-reviewer when it touches a Dockerfile or compose file, a CI
     workflow, a shell script, a Makefile, config or environment
     variables, or a database migration, or adds a dependency or a
     service.
   After the last task before the closing task lands, run one integration
   review on the epic head: code-reviewer for how the tasks fit together
   and for code the epic left dead, plus a11y-reviewer for flows that
   cross tasks. Land its fixes before the closing task starts.
10. **Fix round, per task.** Rule on each finding as its review returns:
    fix now, or record as a STATUS gap. A fix goes into the next task of
    the same lane when one is still to run, otherwise into a small fix
    task started at once, not saved up for the end. Land fixes the same
    way, then have the reviewer confirm its findings are closed.
11. **Real-system check**, when CLAUDE.md, "Project rules", names one (a
    real database, a deployed preview, an outside service). Size it to
    what the epic touched; skip it when the epic reaches that system only
    through code that did not change.
12. **Closing task** (last task PR, after every fix has landed): write
    the epic's STATUS section from the task PR bodies, move the plan's
    lasting rules (docs/WORKFLOW.md, "Epic plans"), and delete the plan.
    A rule it moves into SPEC.md takes the next free requirement number,
    renumbers nothing, and adds `changed <date>` to the status line. In
    the first epic, it also deletes "Where the project stands" from
    CLAUDE.md and the "(to come)" mark on `docs/STATUS.md`, and fills in
    what docs/WORKFLOW.md still has in angle brackets: where the project
    has CI, how it runs and its time target, set from the epic's green
    full runs plus about a fifth. Paste the rulings from `HANDOFF.md`
    and those run times into its prompt; a worktree agent cannot see
    that file.
    In the first epic, once the closing task lands, protect `main` on
    GitHub yourself: require a pull request and the CI job that
    docs/WORKFLOW.md, "Checks", names, so a pull request whose check
    fails cannot be merged by mistake. Use `gh api -X PUT
    repos/<owner>/<repo>/branches/main/protection` with a JSON body.
    GitHub requires all four of `required_status_checks`,
    `enforce_admins`, `required_pull_request_reviews` and
    `restrictions`; send `null` for the ones not used, and leave
    `enforce_admins` off so the user can still merge. If GitHub refuses
    because the account's plan does not offer protection on a private
    repository, tell the user in one sentence and carry on.
13. **Check the epic head yourself.** If `main` has moved, bring it into
    the epic (docs/WORKFLOW.md, "Branches"). Run `make verify` on the
    epic head, and the full end-to-end suite too when no CI run covers
    it. Open no PR into `main` while either fails.
14. **Epic PR into main.** Cite the SPEC.md and STACK.md sections and how
    it was verified (WORKFLOW.md, "Pull requests"), list any SPEC.md
    change the closing task proposed, for the user to approve, and carry
    a `Fixes #N` line for each issue the epic closes: GitHub closes an
    issue only from a PR into the default branch. Write it in the
    author's voice (WORKFLOW.md, "Writing as the author"). Keep the
    body in the scratchpad and create the PR with `gh pr create --base main
    --body-file <path>`. Where the project has CI, read its full run on
    the PR yourself; a failure becomes a fix task.
15. **Stop.** Report the PR and, where the project has CI, the time of
    its full run against the target, and wait. If SPEC.md marks a milestone gate after this
    epic, offer the architect's whole-system review and the `doc-check`
    skill (WORKFLOW.md, "Epic plans"). The user merges `main`. After the
    merge, delete `HANDOFF.md`.

## Gotchas

- A task PR stuck for more than 30 minutes (a flaky or failing test,
  a conflict, a slow diagnosis) becomes its own task: hand the failure to
  debugger, time-boxed, with the failing output, and keep the chain
  moving from the last verified head. Do not hold a lane on it.
- Worktree agents start at `main`. Always give the exact base commit and
  tell them to `git reset --hard` to it.
- Keep an agent's worktree until its PR merges, so the agent can be
  resumed for a fix. After the merge, delete the worktree, and the
  branch too unless another open PR is based on it.
- Tell reviewers never to switch branches in the main checkout.
- Agents share the scratchpad; give each its own subfolder.
- Tell running agents not to wait for their PR to land; waiting on a
  merge can deadlock.
- Run at most two end-to-end test runs on the machine at once. More than
  that loads it so heavily that every run slows and timing tests flake.
  Tell agents which tests to run.
- A background job's time limit counts time spent waiting in a queue.
  Start each check as its own job when the one before it ends, rather
  than chaining waits into one long job.
- An agent that reports "waiting on its own background work" for more
  than ten minutes has usually stalled on a monitor. Resume it with
  SendMessage and tell it to finish its runs in the foreground.
- A test that fails, passes on rerun, and fails again is a bug to fix
  now, in a task of its own: it is often a real race in the code.
- Never echo "merged" without checking the PR's state
  (`gh pr view <n> --json state`, `"state": "MERGED"`).

## Shared rules file template

```markdown
# Epic <n> shared rules for task agents

Epic <n>, branch `epic/<n>-<name>`, cut from main <commit>. The plan is
docs/EPIC-<n>.md on the epic branch; read your task's row.

- In your worktree: `git fetch origin && git reset --hard <base from your
  prompt>`, then `git switch -c <epic-slug>/<task>`.
- Scratchpad <path> is shared; use a subfolder named after your task.
- Tests first: a bug fix starts with a failing test. Design tests from the
  SPEC.md invariant. Anything a user can see ships with end-to-end tests.
- A failure near your code is yours until it is shown to fail the same way
  on the base without your change.
- Before the PR (fast checks only): every command you run must finish in
  under 3 minutes, in the foreground. Run <the fast checks, from
  docs/WORKFLOW.md "Checks">, the unit tests for what you changed, and
  <the end-to-end tests docs/WORKFLOW.md "Checks" gives a task agent;
  when it names none, the tests for the pages your files touch>. The
  Stop hook's check is the one exception to the 3-minute limit. Never
  run the full end-to-end suite: the orchestrator runs its checks, CI
  runs the full suite, and failures come back to you. Report the
  commands and counts.
- Unless yours is the closing task, do not edit docs/STATUS.md, the
  plan, or the SPEC.md epic list. Put a proposed STATUS line (delivered,
  gaps left) in the PR body.
- Never `git add -A`. Never force-push; merge the epic branch in to catch
  up.
- PR into `epic/<n>-<name>`, not main, with `gh pr create --base
  epic/<n>-<name> --body-file <path>`. Body: `Refs #N`, the SPEC.md
  and STACK.md sections served, how it was verified, the STATUS line.
  Do not merge.
- Write commit messages, the PR body and any document in the author's
  voice (docs/WORKFLOW.md, "Writing as the author"), never "the user",
  "the owner" or the author's name.
- Stay inside your listed files; name any exception in the report.
- Never touch a real deployment or a container you did not create.
- If a choice is left open, stop and report it rather than guessing.
- Report: PR number, head commit, what was built and left out, test
  commands with results.
```
