# The shape of docs/VISION.md

One page. Plain English. No features and no tools. Write it as its author would (docs/WORKFLOW.md,
"Writing as the author"): first person or about the product itself,
never "the user", "the owner" or the author's name as the one who
asked, decided or approved.

```markdown
# Vision: <product name>

Status: draft

## What this is

Two or three sentences: who it is for, the problem they have today, and
what will be true for them when the product works.

## Who it is for

The people it serves, and what they are trying to get done. Then one
line on who it is not for.

## Principles

Three to five. Each is a short name and one sentence saying what it
rules out.

1. **<Name>.** <What the product favours, and what it gives up for it.>

## Constraints

Limits that are not up for choice: time, money, rules about data, who
will look after it.

## Non-goals

What a reader might expect that this product will not do, with one line
of reason each.

## Ideas for later

Features and tools that came up but do not belong in a vision.
Each has the need behind it and where it will be decided: "the spec" for
a feature, "the stack" for a tool.

## Open questions

Decisions not yet made. Each is a question, with the options known so
far, and whether the spec or the stack will answer it.
```

The status line is `Status: draft` until the person approves the
document, then `Status: approved <date>`. A later change adds
`, changed <date>`.
