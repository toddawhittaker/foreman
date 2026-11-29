---
name: ci-speed
description: Use when continuous integration (CI) runs take too long, when merger reports a run over the time target in docs/WORKFLOW.md "Checks", or when the user asks to make CI faster. Measures the recent runs, ranks the waste, and lands the approved changes as a fix batch, keeping only what a measured run shows helped.
---

# Making CI faster

CI gets slower one test at a time, so the cause is rarely the last
change. This skill measures where the minutes go, ranks what could save
them, and hands the approved changes to the `epic-run` skill as a batch
of fixes. The main session orchestrates; agents read and edit
(`.claude/team/RULES.md`, "How work gets done").

The techniques are in [TECHNIQUES.md](TECHNIQUES.md), grouped by kind of
waste. Each one says when it applies, how to build it, how to check it,
and what to watch for.

## Steps

1. **Measure before changing anything.** Take the last five green runs
   in which every build and test job ran, on their first attempt. Some
   small jobs run only on some events; ignore those. A run where the
   test jobs show `skipped` was a skip, not a full run, so leave it out
   of the timings. Count it as a waste finding instead if it should
   have run. A rerun's times span every attempt, so leave reruns out
   too. Use these commands, one call each:

   ```sh
   gh run list --workflow <file> --status success --limit 30 \
     --json databaseId,event,headBranch,attempt
   gh run view <id> --json attempt,startedAt,updatedAt,jobs --jq '
     (.startedAt|fromdate) as $s |
     "attempt \(.attempt), total \((((.updatedAt|fromdate)-$s)/6|round)/10) min",
     (.jobs[] | select(.conclusion != "skipped") |
      "\((((.completedAt|fromdate)-(.startedAt|fromdate))/6|round)/10) min, started at +\((((.startedAt|fromdate)-$s)/6|round)/10)  \(.name)")'
   ```

   For each run, record:
   - the total time;
   - each job's time and the slowest chain of jobs;
   - how long jobs waited for a runner: a job that starts well after the
     jobs it depends on ended was waiting in a queue;
   - the 20 slowest tests, from the merged test report if the project
     uploads one (`gh run download <id> -n <artifact>`), or from the
     run's summary page. If neither exists, D1 and D3 in TECHNIQUES.md
     apply, and the list waits for them.

   Also count over the last 200 runs how many were cancelled, failed and
   then passed on a rerun, or ran the full suite on a commit that
   another full run had already tested. `gh run list --limit 200 --json
   headSha,event,conclusion,attempt,startedAt,updatedAt` gives this;
   use each run's length to tell full runs from skips. Note how much
   the same job's time varies between runs of the same code. That
   spread is machine noise, and a difference smaller than it proves
   nothing.
2. **Map.** Read docs/WORKFLOW.md, "Checks", docs/STACK.md, and the
   testing rules in `.claude/team/RULES.md` and in CLAUDE.md, "Project
   rules". Run Explore to list the CI workflow
   files, the test runners and their config, and the build commands.
   Find which checks branch protection requires with `gh api
   repos/{owner}/{repo}/branches/main/protection/required_status_checks`,
   or from docs/WORKFLOW.md, "Checks", if that call is not allowed.
3. **Find the waste.** Go through TECHNIQUES.md in its order. For each
   technique, record whether it is already in place, applies, or does
   not apply, with one line of evidence. Hand flaky tests (tests that
   fail and then pass on a rerun of the same code) to debugger as their
   own track. They cost reruns, but the fix is in the test or the code,
   not in CI.
4. **Rank.** Put first what saves the most minutes per hour of work.
   That is usually removing runs that repeat work, then cutting the
   longest job, then setup and caching. Estimate each saving from the
   measured times, not from a guess. Cut the list where the savings stop
   paying for the work, and say what you cut.
5. **Plan and stop.** Write the ranked list as the plan of a fix batch
   and follow `epic-run` from its step 1. Its approval stop is the one
   stop. For each task, show the waste it removes, the measured minutes,
   the estimated saving, and how the run after it will show the saving.
   A change to what the tests check needs the user's approval in its own
   words, and so does a change to a written testing rule (see the rules
   below).
6. **Run the batch** with `epic-run`, adding the task rules below to its
   shared rules file. Give each technique its own task, so a slowdown or
   a new flaky test traces back to one cause. Where CI does not run on
   task pull requests, read the batch branch's run after each merge
   yourself and set its job times beside the baseline.
7. **Measure after**, the same way as step 1, on the epic branch's runs.
   Keep a change only if the runs show it saved time and added no flaky
   tests. Revert the rest in a fix task. An estimate is not a result.
8. **Report** in the epic pull request: a table of each job's time
   before and after, the total before and after, what was kept and what
   was reverted, and the techniques left for later. If the target in
   docs/WORKFLOW.md, "Checks", no longer fits, propose a new one, set
   from the measured runs plus about a fifth.

## Rules that override speed

- Never lower a coverage floor, delete a test, or loosen an assertion to
  make CI faster. Remove a test only when another test checks exactly
  the same thing, and name that test.
- Never skip checks on `main` for a reason a pull request could fake,
  and never trust a skip marker from a fork.
- When a skip rule cannot decide (a lookup fails, an unknown kind of
  file changed), run everything.
- A required check must report on every pull request, even when its
  work is skipped. A skipped workflow reports nothing, and the merge
  waits forever.
- A change to a written testing rule is the user's decision. The rule
  may be in docs/WORKFLOW.md, docs/SPEC.md or CLAUDE.md, "Project
  rules", which is also where a project sets aside one of the team's
  rules in `.claude/team/RULES.md`. Propose the new wording, and make
  the change a task in the batch only once they approve it.

## Task rules for task agents

Add these to the shared rules file for the batch:

```markdown
- This task changes how the checks run, not what they check. Every test
  that ran before still runs somewhere, unless the plan names the test
  that already checks the same thing, or records the user's approval of
  a change to what is checked.
- CI changes are checked by CI. Push and read the pull request's own run
  (`gh run view <id> --json jobs`). If CI does not run on task pull
  requests, say so in your report: the orchestrator reads the run on
  the batch branch after the merge. Do not rerun the whole suite
  locally.
- When there was a run, report its job times next to the baseline times
  in the plan. Report a new failure that passes on rerun as a flaky test, with its
  name; never retry it away.
- Change one technique only. If the change needs a second one to work,
  stop and report it.
```

## Gotchas

- The slowest job moves between runs. After a rebalance, measure again
  before rebalancing again, and do not rebalance on a spread that is
  machine noise.
- More parallel work on one runner (more test workers) helps until the
  runner is starved. Then tests time out at random. Back off by one and
  measure again.
- More parallel jobs help until they reach the plan's limit on jobs
  running at once. Count every job in one run, matrix jobs included.
  Past the limit, jobs wait in a queue.
- Each extra job repeats its setup. Past some point, more slices only
  add setup time.
- Bigger or self-hosted runners are not a win by themselves. They add
  upkeep, and the same jobs can take just as long. Measure a trial
  before moving.
- A cache helps only if a run actually hits it. Check for hits in the
  log of a run after the change. Save caches only from `main`, so
  branches cannot fill them with junk.
- On `main`, many runs may be skips. Its run list can hide how long a
  full run takes, so find a full run on purpose.
