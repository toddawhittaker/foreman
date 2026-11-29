---
name: vision
description: Use when the user wants to start a project, describe a product idea, or write or revise docs/VISION.md. Interviews them about who the product is for, the problem, the principles, the limits and what it will not do, then writes the vision document.
---

# Writing the vision

The vision is one page that says what the product is for and what it
will never be. Every later choice is checked against it. Say this in one
or two sentences before you begin, unless the `project-setup` skill has
just said it.

The vision holds no features and no tools. When the person offers one
("it should have a chatbot", "it should be in the app store"), do three
things: ask what need lies behind it, write it under "Ideas for later"
with the step that will decide it, and tell them you have done so. A
wish that vanishes without a word looks like a wish that was ignored.

## Steps

1. **Look.** If `docs/VISION.md` exists and the person wants to change
   it, go to "Changing an approved vision". Read anything else the person
   has written about the idea.
2. **Interview.** Call the Skill tool with `interview`. The decisions to
   settle:
   - who the product is for, and who it is not for;
   - the problem those people have today, and what they do about it now;
   - what will be true for them when the product works;
   - three to five principles: what the product favours when two good
     things pull apart ("simple before powerful", "works on a phone
     first");
   - limits that are not up for choice: a deadline, a budget, a rule
     about private data, who will look after it;
   - what a reader might expect that this product will not do.

   Ask the first three in the first round, as far as the person's
   description has not already answered them. They have no right answer
   you could know, so recommend nothing for them. The limits are facts
   about the person's situation, not choices: ask for them plainly,
   offer the likely answers, and recommend nothing. Do recommend on
   principles and on what the product will not do, and explain why: a
   principle is only useful if it rules something out, and a short list
   of things the product will not do saves more work than any feature.

   Ask what the product is called. If it has no name yet, use a working
   title and say that it is one.
3. **Write** `docs/VISION.md` in the shape given in
   [VISION-FORMAT.md](./VISION-FORMAT.md), in the person's own words
   where they gave them. Keep it to one page. Put anything not yet
   decided under "Open questions"; never fill a gap with a guess.
4. **Read it back.** Give a summary of five lines or fewer in the chat.
   Then ask in a dialog whether it says what they mean: yes, show me the
   whole document here, change a part, or talk a part through again. Do
   not send the person to open a file; show the text in the chat when
   they ask for it.
5. **Approve.** When they approve, set the status line to `approved` with
   today's date and commit the file the way docs/WORKFLOW.md, "Branches",
   says. Say in a sentence that the file is now saved in the project's
   history. The next step is the `spec` skill.

## Changing an approved vision

Ask only what the change needs, not the whole interview again. Edit that
part, show only the changed part for approval, add `changed <date>` to
the status line, and commit the way docs/WORKFLOW.md, "Branches", says.
When the person has just decided the change
in a dialog, do not ask them to approve it again: make it and say in one
line what changed. If the change affects the spec or the
stack, say so and make the matching change there in the same way.
