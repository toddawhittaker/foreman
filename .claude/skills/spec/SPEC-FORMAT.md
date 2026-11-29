# The shape of docs/SPEC.md

Plain English. No tools named. Sections and requirements are numbered,
because agents, plans and commits cite them by number. Write it as its author would (docs/WORKFLOW.md,
"Writing as the author"): first person or about the product itself,
never "the user", "the owner" or the author's name as the one who
asked, decided or approved.

```markdown
# Spec: <product name>

Status: draft

## How to read this

Sections 1 and 5 say what the product does and in what order it is
built. Sections 2 to 4 are written for the builders. Section 6 lists
what was assumed and what is still open.

Words used here: **P0** is a must-have, with no first usable version
without it; **P1** is a should-have; **P2** is for later. An **epic** is
one build step: a slice that can be shown working by itself. A
**milestone gate** is a checkpoint where the whole product is reviewed.

## 1. Stories and requirements

### 1.1 <Story title> (P0)

<Two or three sentences: who does what, from start to finish, and why.>

- **R1** (P0). <One sentence that can be checked.>
  - Given <a starting point>, when <the person does something>, then
    <what must happen>.
- **R2** (P1). <...>

### 1.2 <Story title> (P1)

## 2. What the product keeps

Each kind of thing the product stores, in a line or two: what it
represents, what it belongs to, and what makes it unique. No table or
column names.

## 3. Security

### 3.1 Who can do what

Each kind of user, how they prove who they are, and what they may see
and change.

### 3.2 Private data

What is private, who may see it, and how long it is kept.

### 3.3 Trust boundaries

Each place the product takes in something it must not simply believe (a
form, an uploaded file, a message from another service), and what it
checks there.

## 4. Accessibility and design

What the product promises people who use a keyboard, a screen reader or
a phone. The few design rules that hold on every screen.

## 5. Epics

| Epic | Delivers | Requirements |
|---|---|---|
| 1. <name> | <What a person can do when it is done> | R1, R2 |

Epic 1 also sets the project up, so that its local checks run with one
command.

Milestone gates: after epic <n>, <what is reviewed before going on>.

## 6. Assumptions and open questions

- Assumption: <a choice made by default, and what would change it>.
- [OPEN: <a question nobody has answered yet>]
- [OPEN, for the stack: <a question the choice of tools will answer>]
```

The status line is `Status: draft` until the person approves the
document, then `Status: approved <date>`. A later change adds
`, changed <date>`.
