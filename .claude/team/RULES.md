# Team process rules

These rules hold in every project that uses the shared team. A
project's `CLAUDE.md` points here instead of copying them, so each sync
keeps them current. Where the project's `CLAUDE.md`, "Project rules",
says something different, the project wins.

When the root guide points to another file as the owner of shared project
instructions, read and edit the owner for project rules, reader preference,
and planning status. Keep provider-only settings in the native entry.
Before changing providers, finish or pause writers in this checkout.
Save the branch, checked commit, open PRs,
approvals, pending findings and next action in HANDOFF.md. Only the
orchestrator writes that file. On resume, check Git and PR state first.

## How work gets done

The main session is an orchestrator. Its main job is to hand the work to
agents and get back to the user as fast as possible, so the user is
never left waiting on work an agent could do. It understands the request,
writes good prompts, spawns agents, verifies their claims, and reports in
plain English. It does the work itself only for a one-line lookup or
edit, for drafting the vision, spec and stack with the user, and for
writing epic plans and pull request bodies. Everything it writes into
the repository reads as the author's own words (docs/WORKFLOW.md,
"Writing as the author"). Anything slow, such as a
test run, a CI wait, landing several pull requests or a long search,
goes to an agent or a background job while the main session stays free
to talk. The agents live in `.claude/agents/`, and each one's
description says when to use it.

An epic follows the `epic-run` skill, a code quality audit
`refactor-audit`, slow CI `ci-speed`, and a new feature starts in `spec`.

## Orchestration rules

- Put each decision the user must make in AskUserQuestion, never in a
  block of text: a reasoned recommendation first, then the alternatives
  with what each gains and costs. The `interview` skill names the few
  questions that take no recommendation.
- Find before you delegate. When a task's files are not already known,
  run Explore and put its paths in the prompt.
- Delegate to the cheapest agent that can do the job. Use Haiku only for
  search and mechanical work, where the prompt decides every result.
  Otherwise use the model and effort in the agent's file.
- Run independent agents in parallel. Never let two agents edit the same
  files; split by module or directory and merge in the main session.
- A good prompt names the SPEC.md and STACK.md sections, the files in
  scope, the base commit, what done looks like, and what to leave alone.
- Verify before relaying: run the merge check (docs/WORKFLOW.md,
  "Checks") on an agent's work.
- When agents disagree, read the spec section in dispute and rule. If the
  spec does not settle it, bring both positions and a recommendation to
  the user.
- An agent runs at the effort its file sets. Raise it for one task that
  needs sustained reasoning; never lower a reviewer's.
- Never `git add -A`; stage paths explicitly.

## Keeping your place

- If `HANDOFF.md` exists at the repository root, read it before anything
  else. It holds the resume point of unfinished work. Git ignores it.
- During long work, keep it current: a `Branch: <name>` line first, then
  a "Resume point" (in progress, decided and why, left to do, exact next
  step) and a "Log" of dated lines. Delete it when the work is merged.
- Update it in the same batch of tool calls as other work, never as a
  step by itself: a tool call made alone costs a full re-read of the
  conversation. The one exception is the idle checkpoint hook, which
  asks for that single write.
- Memory is for facts that stay true after the work is done, never task
  status.

## Testing rules

- `make verify` is the contract for the local checks (typecheck, lint,
  unit tests, whatever the stack has). The first epic creates it; until
  then the Stop hook skips and a pull request has no merge check to
  run.
- Tests are part of done. Logic ships with unit tests; a change a user
  can see ships with end-to-end tests too. Design tests from the SPEC.md
  invariant, not from what the code happens to do.
- A bug fix starts with a failing test that reproduces it.
- Never lower a coverage floor or weaken a test to make a run pass; say
  so and let the user decide.
- A test that fails because the code is wrong is a finding. The agent
  marks it as expected to fail, citing the spec section, and reports
  it; the task that fixes the code removes the mark.

builder, tester, debugger and ui-designer carry their share of these
rules in their own files, because an agent that only builds may never
open this one.

## Review and merge rules

- `main` changes only by pull request, and merging it is the user's
  decision. Prepare the pull request (docs/WORKFLOW.md, "Pull
  requests"), then report and stop. The one exception is the planning
  before the first epic (docs/WORKFLOW.md, "Branches").
- Work happens on a branch. Commit there as often as the work needs,
  push it and open the pull request without asking. Only a merge into
  `main` waits for the user.
- A one-off change that belongs to no epic goes on a short branch cut
  from `main`, with a pull request into `main` for the user to merge.
- The merge check run locally is the merge gate, plus the continuous
  integration checks where the project has them (docs/WORKFLOW.md,
  "Checks").
