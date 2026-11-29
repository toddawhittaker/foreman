---
name: stack
description: Use when the user wants the technology chosen for a project or wants to write or revise docs/STACK.md, once the spec is approved. Asks the user only what they will live with (cost, upkeep, where data is kept), then recommends one set of tools with a plain reason for each and records what was rejected.
---

# Recommending the stack

The stack is the set of tools the product is built with and runs on. A
reader new to software terms does not choose tools and is not asked to
(for one who is fluent, see "For a fluent reader"). They decide what they
will live with: what it costs, who looks after it, where people's data
is kept. You then recommend one stack that fits, explain each choice in
plain words, and they approve it. Say this in one or two sentences before
you begin, unless the `project-setup` skill has just said it.

The stack comes after the spec, because a tool is chosen for what the
product must do. If `docs/SPEC.md` is missing or not approved, say so
and offer the `spec` skill first.

## Steps

1. **Read** the vision, the spec, and CLAUDE.md, "Project rules". Collect
   what they already settle: budget, deadline, who looks after the
   product, how many people use it, what is private, and every idea or
   open question marked for the stack.
2. **Ask what the person will live with.** Call the Skill tool with
   `interview`, for one round, and only for what step 1 left unsettled:
   - what they can pay each month, including nothing;
   - who looks after the product once it is built, and for how long;
   - where the people who use it are, and where their data may be kept.

   Never ask about a language, a framework, a database or any other
   tool. A tool the person has asked for by name, without being able to
   judge it, is an idea to weigh, not a requirement: use it only if it
   is what you would have recommended anyway, and say which it was.
3. **Draft one stack.** Give the architect agent the documents and the
   answers, and ask for one recommended stack, with the options it
   turned down for each choice. Ask it to check anything that changes
   over time (a price, a free allowance, a current version) on the web
   and to cite it; check one of those claims yourself. The rules it
   works to:
   - package the product as a container (a sealed bundle of the product
     and everything it needs, so it runs the same on every machine),
     unless a project rule says otherwise;
   - prefer common, well-documented tools, because they are the ones the
     agents build with most reliably and the easiest to get help with;
   - prefer fewer parts: every extra service is one more thing to set
     up, pay for and repair;
   - take more care over choices that are hard to change later, such as
     where data is kept, than over ones that are easy;
   - choose nothing the person must program or operate by hand beyond
     what they agreed to in step 2;
   - a budget of nothing does not outrank the other rules. If the free
     route needs several accounts or regular upkeep by hand, draft the
     cheapest route that avoids them as well, so the person can choose.
4. **Ask only about consequences.** If the draft leaves a real choice
   between things the person would live with differently, ask it in
   those terms, with the current figures: "Free, with five accounts to
   open and a monthly job to do by hand, or five dollars a month with
   one account and nothing to do." Ask here, too, whether they will open
   each outside account the draft needs, saying in a few words what each
   service is for. If there is nothing to choose and no account to open,
   ask nothing.
5. **Write** `docs/STACK.md` in the shape given in
   [STACK-FORMAT.md](./STACK-FORMAT.md): what this stack commits to
   first, then each choice with a one-line plain reason and what was
   rejected, then the notes for the builders, then each question the
   spec left for the stack with its answer. Remove those `[OPEN, for the
   stack: ...]` marks from the spec through its "Changing an approved
   spec" section. It defines the `make` targets, above all `make
   verify`, the one command that runs the local checks, and `make
   verify-fast` when those take more than a few minutes. Do not create
   the `Makefile`; the first epic does.
6. **Present it**, in fifteen lines or fewer. Give the "What this stack
   commits to" section. Answer every idea and open question that was
   left for the stack, by name, each in a line: what was asked for,
   whether it was chosen, and why. Do not list the tools; their names
   mean nothing to this reader. Say instead, in three lines, how the
   stack does against the three rules that let someone judge one they
   could not have chosen: are the tools common, are there few parts, and
   was the most care taken over what is hardest to change. Ask in a
   dialog whether they approve, want to see the choices and reasons, or
   want to change something they are agreeing to.
7. **Approve.** Set the status line, commit the file the way
   docs/WORKFLOW.md, "Branches", says, and say that the next step is to
   go back to `project-setup`, which checks the documents and gets the
   project ready to build.

## For a fluent reader

When `CLAUDE.md` says `Reader: fluent in software development terms.`,
the person chooses the tools:

- Step 2 stays, and may also ask what they already know and prefer.
- In step 3, ask architect for two to four real options for each choice,
  not one stack.
- In step 4, call `interview` to decide each choice, in the order they
  depend on each other, each option with its pros and cons. Recommend
  one and say what tips it for this project.
- Step 6 gives the choices as one line each, with the tools named, and
  asks for approval. Skip the three rules.

The document keeps the same shape.

## Changing an approved stack

Ask only what the change needs, in terms of what the person will live
with. Edit that part, show only the changed part for approval, add
`changed <date>` to the status line, and commit the way
docs/WORKFLOW.md, "Branches", says. When the person has just
decided the change in a dialog, do not ask them to approve it again:
make it and say in one line what changed. If the change affects
the spec, say so and make the matching change there in the same way.
