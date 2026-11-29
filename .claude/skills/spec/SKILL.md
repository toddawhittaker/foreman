---
name: spec
description: Use when the user wants to write or revise docs/SPEC.md, turn an approved vision into requirements, or add a feature to a product that already has a spec. Interviews them, then writes user stories, numbered requirements with priorities, the security and accessibility sections, and the ordered list of epics.
---

# Writing the spec

The spec says what the product must do, precisely enough that it can be
built and then checked. It says nothing about how: no tools are named.
Say this in one or two sentences before you begin, unless the
`project-setup` skill has just said it.

The spec comes after the vision. If `docs/VISION.md` is missing or not
approved, say so and offer the `vision` skill first.

The person judges what the product does and in what order. The parts
written for the builders (what is stored, the security detail, the
accessibility rules) you write from their answers; they are not asked to
judge them line by line.

## Words to use with the person

The documents use the team's words, because the agents cite them. For a
reader new to software terms (the `interview` skill finds this out), say
the plain phrase in dialogs and in the chat, and give the team's word
once in brackets. A fluent reader gets the team's words directly.

| Say | The team's word |
|---|---|
| must have, should have, later | P0, P1, P2 |
| a build step: one slice that can be shown working | epic |
| a checkpoint where the whole product is reviewed | milestone gate |
| a place where the product takes in something it must check | trust boundary |
| an example that shows the rule working | acceptance case |

## Steps

1. **Read** the vision. Its principles and what it will not do limit
   every answer below. Its "Ideas for later" and open questions marked
   for the spec are settled here; those marked for the stack are carried
   into this document's open list unchanged.
2. **Stories.** Draft the user stories yourself from the vision: each is
   one thing a person does with the product from start to finish, in
   plain words. Then call the Skill tool with `interview` to settle:
   - which stories are missing. A story the person adds is one they
     want: take it as a must-have unless they say otherwise, and do not
     ask its priority as a separate question;
   - which stories are must-haves, asked as one question that lets
     several be picked, or two questions when there are more than four
     stories. Recommend a small set: the first version should do one
     thing completely, because a finished small product teaches more
     than an unfinished large one. Of the rest, ask only about the ones
     where "should have" or "later" is a real question;
   - each idea and open question the vision left for the spec.

   Then weigh the must-haves against the time and money in the vision's
   constraints. If they do not fit, say so once, plainly, with the
   reason, and ask which gives way: the list or the limit. Accept the
   answer. Nothing else in the skills will catch a first version that
   is too large to finish.
3. **What happens when things go wrong.** Continue the interview, for
   one round, on the cases only the person can judge: two people wanting the last place,
   someone changing their mind, a lost connection, a mistake that needs
   undoing. Ask about the situation, never the mechanism.
4. **Who may see and do what.** Continue the interview, for one round:
   the kinds of user, what each may see and change, what is private, and how long it
   is kept. Ask in terms of people: "Should one volunteer be able to see
   another's phone number?"
5. **Write the requirements.** Under each story, write numbered
   requirements. Each is one sentence that can be checked, with at least
   one example: "Given <a starting point>, when <the person does
   something>, then <what must happen>". Replace a vague word with a
   number or a test: not "loads fast" but "shows the list within two
   seconds". Where the person gave no number, you may write a common
   default and list it as an assumption.
6. **Write the builders' sections** from the answers, without more
   questions unless the vision and the interview leave a real gap: what
   the product keeps; the security section, with every place the product
   takes in something it must check; accessibility and design, meaning
   what the product promises people who use a keyboard, a screen reader
   or a phone.
7. **Build order.** Group the requirements into epics and order them.
   An epic is one slice that can be shown working by itself, from the
   screen to the stored data. The first epic also sets the project up,
   so that `make verify` runs. Choose thin slices in the order that
   gets something usable soonest, because each one proves the whole
   path works before more is built on it. Mark the milestone gates. A
   reader new to software terms cannot judge a build order, so do not
   ask them: state it in the read-back with the reason. Ask a fluent
   reader, offering your order against one or two real alternatives.
8. **Write** `docs/SPEC.md` in the shape given in
   [SPEC-FORMAT.md](./SPEC-FORMAT.md). Mark anything still unknown as
   `[OPEN: <the question>]` where it applies. Never fill a gap with a
   guess that is not listed as an assumption.
9. **Read it back.** Do not ask the person to read the whole file. In
   the chat, give the stories with their priorities and the build order,
   in fifteen lines or fewer, then the assumptions you made. Say which
   sections are written for the builders. Then ask in a dialog whether
   it says what they mean: yes, show me the whole document here, change
   a part, or talk a part through.
10. **Approve.** Set the status line, commit the file the way
    docs/WORKFLOW.md, "Branches", says, and say that the next step is
    the `stack` skill.

## Changing an approved spec, or adding a feature

The spec changes before the code does. The one exception is a ruling
made while an epic runs: the epic's closing task writes it into the
spec, by the numbering and status-line rules below, as a change the
user approves at the epic pull request (docs/WORKFLOW.md, "Epic
plans"). Ask only what the change needs.
For a new feature, interview on that feature alone, then add its story,
its requirements and an epic for it. Give new requirements the next free
numbers and never renumber old ones, because plans, commits and tests
cite them. Show only the changed part for approval, add `changed <date>`
to the status line, and commit the way docs/WORKFLOW.md, "Branches",
says. When the person has just decided the
change in a dialog, do not ask them to approve it again: make it and say
in one line what changed. If the change affects the vision or the
stack, say so and make the matching change there in the same way. Once
the change is on `main`, a new epic is built with the `epic-run` skill.
