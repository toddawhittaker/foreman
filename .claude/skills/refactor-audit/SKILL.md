---
name: refactor-audit
description: Use when the user asks to audit the code's quality, clean up or refactor the codebase or one area of it (stylesheets and templates included), or pay down technical debt, with no single change already named. Finds and ranks the problems, then fixes the approved ones as a fix batch without changing behaviour.
---

# Auditing and refactoring a codebase

A refactoring changes how the code is built and leaves what it does
alone. This skill finds the problems worth fixing, ranks them, and hands
the approved ones to the `epic-run` skill as a batch of fixes. The main
session orchestrates; agents read and edit (`.claude/team/RULES.md`,
"How work gets done").

The model already knows what bad code looks like. The rules below are the
ones that go against habit, so follow them exactly.

## Steps

1. **Baseline.** Write down the commit you start from. Run `make
   verify`. If it fails, stop: `epic-run` opens no pull request while
   that check fails, so the failures come first. Offer to hand them to
   debugger as a task of their own, and start the audit again once the
   check passes. Leave changes already in the working tree alone.
2. **Map.** Read CLAUDE.md, docs/SPEC.md and docs/STACK.md. Run Explore
   to list the areas (a module, a layer, a feature folder, the
   stylesheets, the templates), their sizes, and which have tests.
   Stylesheets and templates are code here; never skip them. If the user
   named one area, audit only that.
3. **Audit each area.** First, in any file where order decides the
   winner (stylesheets, layered config, environment files, merged YAML),
   have a script list each definition that a later one overrides with a
   different value. A reader cannot count these by eye; a large count
   means the file grew by being appended to. Then give each area, with
   its list, to architect as a whole-system review, several in parallel.
   Ask it to cover, beyond structure:
   - code that is hard to read or does too many jobs;
   - the same rule written in more than one place;
   - state kept twice, hidden changes to shared data, loose types;
   - errors that are swallowed or hidden by a fallback value;
   - dead code and workarounds whose cause is gone;
   - waste that can be shown, not guessed;
   - behaviour that no test would notice breaking;
   - growth by appending: recent changes bunched at the end of a long
     file, each overriding something earlier;
   - comments that state a value a later rule changed;
   - raw values where a named constant or design token exists;
   - one component built several different ways.

   Give security-reviewer any area that takes input from outside.
4. **Sort the findings** into three piles:
   - **Refactorings**: the behaviour is right and the build of it is
     poor. These become tasks. Making variants the same (three button
     heights into one) changes what users see, so it is not one:
     restructure first with identical pixels, then propose each
     unification apart, with the defects, for the owner to approve.
   - **Defects**: the behaviour is wrong. Fixing one changes behaviour,
     so it is never mixed into a refactoring. It becomes its own task
     that starts with a failing test, or a GitHub issue.
   - **Preferences**: a matter of taste, or a finding with no simpler
     shape named. Drop these.
5. **Rank the refactorings.** Put first what makes wrong behaviour
   likely, what stands in the way of the next epics in SPEC.md, and what
   sits in code that changes often. Put last what is risky and rarely
   touched. Cut where the value stops paying for the risk; say what you
   cut.
6. **Plan and stop.** Write the ranked list as the plan of a fix batch
   and follow `epic-run` from its step 1. Its approval stop is the one
   stop: show each task with the problem, the files, the simpler shape,
   and what proves the behaviour did not change.
7. **Run the batch** with `epic-run`, adding the refactoring rules below
   to its shared rules file.
8. **Report.** In the epic pull request: each problem fixed and why the
   new shape is simpler, the checks run with their results, and anything
   that could not be checked. File what
   was left undone as GitHub issues, defects marked apart from debt.

## Refactoring rules for task agents

Add these to the shared rules file for the batch:

```markdown
- This task changes how the code is built, not what it does. These stay
  exactly as they are: public interfaces and HTTP APIs, database schemas,
  file and storage formats, URLs, error messages a caller could depend
  on, and anything a user sees.
- Pin the behaviour first. If your task row says an earlier task pinned
  it, start from that task's head. Otherwise, before restructuring code
  that no test would notice breaking, add tests that pass on the code as
  it is now. Commit them alone, then refactor. For a stylesheet or template the behaviour
  is the rendered pixels: take screenshots across pages, themes, widths
  and states before, and require identical pixels after. Any difference
  is a failing test.
- Never weaken, skip or delete a test to get a pass. A test that fails
  after your change means the change is wrong. A test may change only
  when it tested how the code was built, and the report names each one.
- If you find wrong behaviour, leave it as it is and report it. Do not
  fix it here.
- Similar code is not always the same rule. Join two pieces only when a
  change to one would always have to be made to the other.
- Delete code only when you can show nothing reaches it. A search that
  finds no caller is not enough where code is loaded by name, by
  configuration, or by a framework.
- Touch only what the task names. No renaming, moving or reformatting of
  code you are not fixing.
- If the simpler shape turns out to need a change to anything in the
  first rule, or a product decision, stop that part, report it, and
  finish the rest.
- If the problem you fixed grew by accident (duplicate rules, bypassed
  tokens), add the check that would have caught it to the project's fast
  verify step, so it cannot grow back. If that file is not in your task's
  list, propose the check in your report instead.
```

## Gotchas

- When pinning needs real test design (a large area with few tests),
  make it a tester task of its own and chain the builder task from
  tester's head, since the two overlap in files. Otherwise one task pins
  and refactors.
- An audit of a large repository returns more than one batch can hold.
  Run the top of the list and leave the rest as issues, rather than
  growing the batch.
- A refactoring that improves a measured number (fewer lines, a lower
  complexity score) and makes the code harder to read is not an
  improvement. Judge by whether the next change is easier.
