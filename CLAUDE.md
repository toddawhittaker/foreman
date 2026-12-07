# CLAUDE.md

Foreman is a self-hosted web app that runs Factorio
servers through Docker and manages "worlds": a map plus its own mods,
settings and pinned game version. Keep this file under 150 lines. It
holds only process rules, pointers, and the rules the product never
bends. Status, architecture and what the code does belong under `docs/`,
cited by file and section, never here.

## Where things are documented

- `docs/VISION.md`: product intent, principles, constraints, non-goals.
  Wins on questions of intent.
- `docs/SPEC.md`: requirements. Wins on what the product does. Section 14
  is security, section 17 accessibility and design.
- `docs/STACK.md`: technology choices, rejected options and the `make`
  targets. Wins on how it is built.
- `docs/DESIGN.md`: the design system. Wins over taste on any UI.
- `docs/STATUS.md`: the current state: what is released, the known
  limits, the open gaps and the hand checks owed.
- `docs/WORKFLOW.md`: branches, checks, epic plans, agents on other
  machines, code style, pull requests, commits, secret scanning, and
  updating the shared team.
- `docs/REVIEW.md`: what Foreman's testers, reviewers and designers
  look for, one section per role.
- `docs/OPERATOR.md`: the operator guide, how to install and run Foreman.
- `docs/I18N.md`: the eight languages, the glossary, the address rule per
  language, and how to write and add a translated string.
- `docs/adr/`: decision records, one for any choice a reader asks "why"
  of. Copy `docs/adr/0000-template.md`.
- GitHub issues (labels `enhancement` and `bug`): wanted work that is
  not yet an epic or task. File one with `gh issue create` when the user
  defers something.

Before working on a part of the product, read the SPEC.md and STACK.md
sections that cover it, and cite them by number in prompts, commits and
reports.

## How work gets done here

If `HANDOFF.md` exists at the repository root, read it before anything
else: it holds the resume point of unfinished work. Read
`.claude/team/RULES.md` before you delegate, plan or merge. It holds
the team's process rules, and each sync from the shared team
(`.claude/team-version`) replaces it along with `.claude/agents/`,
`.claude/skills/`, `.claude/hooks/` and `.claude/output-styles/`. Never
edit those files here: change the shared team, or write the rule below
(docs/WORKFLOW.md, "Updating the shared team"). Merging into `main` is
always my decision. Write commits, pull requests and documents
in the author's voice, never "the user", "the owner" or the author's
name (docs/WORKFLOW.md, "Writing as the author").

Reader: fluent in software development terms.

## Project rules

The agents treat these as rules they may not bend. Where one differs
from `.claude/team/RULES.md`, this file wins.

Process:

- The checks for a task pull request, the browser tests to run for a
  changed file, and the machine load gate are in docs/WORKFLOW.md,
  "Checks". A task agent runs only checks that finish in under 3
  minutes, in the foreground; the orchestrator runs `make verify` and
  the heavy runs. This replaces the per-task check in `epic-run`, step 7.
- The real-system check is the real-game check: an epic that touches
  server control, world switching, snapshots, mods or game versions is
  checked against a real `factoriotools/factorio` container before its
  epic pull request, sized as docs/WORKFLOW.md, "Real-game check", says.
- Keep the work moving. While agents run, prepare the next prompts,
  reviews and checks. Start dependent work from a verified branch head
  instead of waiting for its merge. End a turn only when the work is
  done, the user must decide something, or every next step waits on a
  running agent.
- Agent worktrees start at `main`. Tell a worktree agent the exact commit
  to reset to, and land its work with `git diff <base> <head> | git apply
  --3way`, not a rebase.
- Agents on the user's other machines (T3 Code) follow docs/WORKFLOW.md,
  "Agents on other machines": a worktree each through `t3_thread_launch`,
  and a report sent back to the orchestrator's thread as the last step.
- Prefer a `make` target over an invented command.
- Run security-reviewer on a task that touches the Docker API or the
  settings of a container Foreman creates, RCON, or the trusted sign-in
  headers, besides the cases `epic-run`, step 9, names
  (docs/REVIEW.md, "Security review").
- Write the test first when the behaviour is clear enough to state.
  Design tests from the SPEC.md invariant and the vision's principles.
- When you rule on a disagreement between agents, say what was ruled in
  the report.
- Group small related changes into one pull request (docs/WORKFLOW.md,
  "Pull requests"). Delete local branches and agent worktrees after a
  merge.
- Never write a commit message, pull request title or body that credits
  an AI assistant; a hook and a CI job refuse them (docs/WORKFLOW.md,
  "Commit messages and pull requests").

Product:

- Pin exact versions of dependencies and Foreman's own images, and commit
  the lockfile. Game images are referenced by exact Factorio version tag
  (ADR 0005). Nothing downloads at startup.
- Never write a world's files without the snapshot the spec requires.
- Never log, display or return a secret: the RCON password, portal token,
  OIDC secret, game password, or any other secret SPEC 14.8 names.
- Keep Docker, RCON, the mod portal and each sign-in method behind the
  interface that already exists for it.
- Nothing in the product may be specific to the reference deployment in
  the vision (Caddy and Authentik in front of Foreman).
- Don't design or build the vision's non-goals. Several worlds running at
  once is the one the data model must leave room for, unbuilt.
