# The shape of a project's CLAUDE.md

Claude Code reads `CLAUDE.md` into every session, so every line costs
attention on every turn. Keep it under 150 lines, and give it only three
kinds of line:

- a process rule for working in this project;
- a pointer to where something is written down, so it is read only when
  needed;
- a rule the product never bends.

What the product is for, its requirements, its tools, its status and
the reasons behind decisions live in VISION.md, SPEC.md, STACK.md,
STATUS.md and `docs/adr/`. Point to them; never copy them in. The team's
own process rules live in `.claude/team/RULES.md`, which each sync
updates. Point to it; never copy from it, because a copy goes stale.

The agents cite "How work gets done here" and "Project rules" by name,
so keep those headings.

```markdown
# CLAUDE.md

<One or two sentences: what the product is and who uses it.> Keep this
file under 150 lines. It holds only process rules, pointers, and the
rules the product never bends.

## Where the project stands

<Which planning documents are approved and which comes next.> Delete
this section when the first epic's code lands.

## Where things are documented

- `docs/VISION.md`: product intent. Wins on questions of intent.
- `docs/SPEC.md`: requirements. Wins on what the product does.
- `docs/STACK.md`: tools, rejected options, `make` targets. Wins on how
  it is built.
- `docs/STATUS.md`: what each epic delivered and the gaps it left.
- `docs/WORKFLOW.md`: branches, checks, pull requests, commits.
- `docs/REVIEW.md`: what this product's testers, reviewers and
  designers look for, one section per role.
- `docs/adr/`: decision records. Copy `docs/adr/0000-template.md`.
- GitHub issues: wanted work that is not yet an epic or task.

Before working on a part of the product, read the SPEC.md and STACK.md
sections that cover it, and cite them by number.

## How work gets done here

If `HANDOFF.md` exists at the repository root, read it before anything
else: it holds the resume point of unfinished work. Read
`.claude/team/RULES.md` before you delegate, plan or merge. It holds
the team's process rules. Merging into `main` is always the user's
decision. Write commits, pull requests and documents in the author's
voice, never "the user", "the owner" or the author's name
(`docs/WORKFLOW.md`, "Writing as the author").

Reader: <new to | fluent in> software development terms.

## Project rules

The agents treat these as rules they may not bend. Keep each to a line
or two.

- <A process rule only this project has, such as a check against a real
  system before an epic's pull request, or a different model for one
  agent.>
- <A rule the product never bends, drawn from the vision's principles,
  its limits and what it will not do.>
```

"Project rules" holds only the rule itself. The longer material behind
it, such as the invariants a tester should look for, a reviewer's
ranking of defects, or the trust zones, goes in `docs/REVIEW.md` under
the heading for that role. The pointer above is enough; the agents read
that file by section name.

Mark a document that does not exist yet "(to come)" in the pointer
list, and remove the mark when it is approved.
