# The shape of docs/STACK.md

Sections are numbered, because agents and plans cite them by number.
Sections 1 and 2 are in plain English for the person who owns the
product. Section 3 onward is for the builders and may use their
words. Write it as its author would (docs/WORKFLOW.md,
"Writing as the author"): first person or about the product itself,
never "the user", "the owner" or the author's name as the one who
asked, decided or approved.

```markdown
# Stack: <product name>

Status: draft

## 1. What this stack commits to

- **Cost:** <what it costs each month and each year, and what would make
  that change>.
- **Accounts:** <each outside service that needs an account, and in
  whose name>.
- **Upkeep:** <anything a person must do by hand, how often, and what
  happens if they forget>.
- **Where data is kept:** <the place, and who can reach it>.
- **Limits:** <what this stack cannot do, or does slowly>.
- **After the project:** <what the product needs to keep running, and
  who does it>.

## 2. The choices

| Choice | Chosen | Why, in plain words | Turned down |
|---|---|---|---|
| Where it runs | <tool> | <one line> | <option: reason> |
| How it is packaged | <tool> | <one line> | <...> |
| What it is written in | <tool> | <one line> | <...> |
| Where data is kept | <tool> | <one line> | <...> |
| How people sign in | <tool> | <one line> | <...> |
| How it is checked | <tool> | <one line> | <...> |
| How a new version goes out | <tool> | <one line> | <...> |

Leave out a row the spec does not need. Add one it does.

## 3. Notes for the builders

Versions, settings and rules the builders must follow, one numbered item
each, tied to the requirement in the spec that calls for it.

## 4. Commands

| Command | What it does |
|---|---|
| `make verify` | Runs the full local checks: <which ones>. It is the merge check (docs/WORKFLOW.md, "Checks"). |
| `make verify-fast` | Optional. Runs only the checks that finish in a few minutes; agents run it before they finish. |
| `make <target>` | <...> |

The first epic creates the `Makefile`.

## 5. Questions answered

Each question the spec left for the stack, with its answer in a line.

## 6. Left for later

Ideas and questions put off, each with what would bring it back.
```

The status line is `Status: draft` until the person approves the
document, then `Status: approved <date>`. A later change adds
`, changed <date>`.
