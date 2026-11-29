---
name: doc-check
description: Use to check docs/VISION.md, docs/SPEC.md and docs/STACK.md against each other, and CLAUDE.md against all three, before the first epic, at a milestone gate, or after any of the three changes. The check itself changes nothing. It reports gaps, contradictions, vague requirements and unanswered questions; fixes go through the skill that owns each document.
---

# Checking the documents against each other

Three documents written at different times drift apart. This check finds
where they disagree or leave a gap, before anything is built on the gap.
The check itself changes nothing; what it finds is settled in step 6,
through the skill that owns each document.

## Steps

1. **Get a fresh reading.** Give the architect agent the paths of the
   documents that exist and the list below, and ask it to report only
   concrete problems, each with the section it is in. A reader who did
   not write the documents sees what their writer cannot.
2. **What to check:**
   - **Vision to spec.** Each principle shows up in at least one
     requirement or rule. No requirement does something the vision says
     the product will not do. Each idea and open question the vision
     left for the spec is settled there.
   - **Spec alone.** Each requirement can be checked and has an example.
     No vague word stands in for a number ("fast", "easy", "secure",
     "many"). Each P0 and P1 requirement belongs to an epic (a P2 may
     wait in none), and each epic can be shown working by itself. The security section names every place the
     stories take in outside input. No tool is named.
   - **Spec to stack.** Each stack choice gives a reason tied to the
     spec or the vision. Nothing the spec requires is left without a
     tool to do it. Each idea and question left for the stack is
     answered in STACK.md and cleared from the spec. What the person
     agreed to matches the vision's limits. `make verify` is defined.
   - **`CLAUDE.md`.** In the shape of project-setup's CLAUDE-FORMAT.md:
     under 150 lines, with a pointer to `.claude/team/RULES.md` and no
     copy of those rules. Every line is a process rule, a pointer to
     where something is, or a rule the product never bends.
     A requirement, a tool choice, project status or a note on how
     something was decided has drifted in and belongs in another
     document. "Where the project stands" is the one exception until the
     code exists. Each project rule agrees with the vision.
   - **Voice.** Each document reads as its author's own words
     (docs/WORKFLOW.md, "Writing as the author"). Flag any line that
     calls the author "the user", "the owner" or by name as the one who
     asked, decided or approved.
   - **Left open.** Every `[OPEN` mark, including `[OPEN, for the
     stack: ...]`, and every assumption.
3. **Check the report yourself.** Open the sections it cites and drop
   any finding that is wrong.
4. **Sort what is left** into three groups:
   - **Wording**: the fix is plain and changes no decision, such as a
     number copied wrongly, a stale cross-reference, or a missing
     example for a rule already agreed.
   - **Needs a decision**: a contradiction, a requirement that cannot be
     checked, a must-have in no epic, or an open question that an early
     epic depends on.
   - **Worth knowing**: everything else.
5. **Report briefly.** Say how many there are of each. List the ones
   that need a decision, one line each, with a sentence on why it
   matters, so the person learns what to look for. Name the three most
   useful of the "worth knowing" group and offer the rest on request. If
   nothing is wrong, say so plainly.
6. **Settle them.**
   - Wording: say how many there are and give two or three as examples,
     not the whole list. Ask once, in a dialog, whether to make them
     all or to see the list first.
   - Needs a decision: ask each one as its own question, following the
     `interview` skill, four to a round at most.
   - Then make every change through the "Changing an approved ..."
     section of the skill that owns the document. `CLAUDE.md` has no
     owning skill, so edit it directly: move a line that drifted in to
     the document it belongs in, through that document's skill, and
     leave at most a pointer. The person has just decided these, so do not ask them to
     approve the text again: make the changes and say in a line or two
     what changed.
7. **Check once more.** After the changes, read the changed sections and
   the sections that cite them, yourself, and confirm nothing new
   disagrees. Do not run the whole check again.
