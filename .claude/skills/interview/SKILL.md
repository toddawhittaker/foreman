---
name: interview
description: Use to settle the decisions behind a plan, a document or a design by asking the user questions in short rounds, each with options, a recommendation and the reason for it. The vision, spec and stack skills call it. Also use when the user asks to be interviewed, questioned or "grilled" about a plan or an idea.
---

# Interviewing to settle decisions

The person you are talking to is smart and brings judgement and a clear
idea of what they want. They decide what the product is for, what it
must do, and what they are willing to live with: cost, upkeep, risk.

## Find out who is reading

How you ask depends on one thing: how well the person knows the words of
software development. Look in `CLAUDE.md`, the project's and the
person's own, for a line that begins `Reader:`. If there is none, ask
once, in a dialog, before anything else:

> How familiar are you with software development terms, such as epic,
> CI pipeline, commit, push and merge?
>
> - **New to them.** Questions use everyday words, and each
>   recommendation explains the reasoning behind it. Tools are chosen
>   for you, with the reasons given.
> - **Fluent.** Questions use the usual terms without explaining them,
>   options come with their pros and cons, and you choose the tools
>   yourself.

Recommend nothing; say that either answer is fine and can be changed
later. Then add the line to the project's `CLAUDE.md`, under "How work
gets done here": `Reader: new to software development terms.` or
`Reader: fluent in software development terms.`

The rest of this skill is written for a reader who is **new** to the
terms. Assume they have no software skills and do not want to learn to
program. They do not choose tools. They should finish with their
decisions made and a better sense of how to judge the next ones. The
section "For a fluent reader" says what changes.

## Listen first

If the person's description is shorter than three sentences, or does not
say who has the problem, ask them to describe the idea in their own
words, as plain text. Read what already exists under `docs/` before the
first question. Keep any opening explanation to two sentences; a skill
that called this one has already said why the questions matter.

## Work out what must be decided

List the decisions the plan or document depends on. Note which ones
depend on another: who the product is for comes before what it must do.
A decision is ready to ask when everything it depends on is settled.

Sort each one:

- **A fact** is something you can find out: what a file says, what a
  service costs, what a phone can do. Find it yourself, with Explore for
  the repository or a web search for the outside world. Never ask the
  person for a fact you could look up.
- **A technical choice** is one the person cannot judge: a language, a
  database, a test tool. Do not ask it. Make it, and record the reason
  in plain words.
- **A decision** belongs to the person: it turns on what they want or
  what they will live with. Ask it.

## Ask in rounds, with AskUserQuestion

Ask the decisions that are ready in one AskUserQuestion call: two or
three in a round, four at most. Never put a decision in a block of text.
Then wait for the answers, work out which decisions are now ready, and
ask the next round.

Write each question so that it can be read by itself. The person may see
only the dialog, without the text you wrote before it.

- **Keep it short.** One or two sentences for the question, one or two
  for each option. A tired reader skims a long option and picks the
  first.
- **Say what is being decided and why it matters**, in terms of what the
  person will see or have to live with. "This decides whether a visitor
  has to make an account before they can try anything."
- **Give two to four real options.** For each, say what it is, what it
  gains and what it costs. Leave out options nobody would pick.
- **Use the plain phrase.** Say "a place where the product takes in
  something it has to check", not "trust boundary". Where the team's
  word will appear later in a document, give it once in brackets after
  the plain phrase. Never count on a definition given earlier: use the
  plain phrase again.
- **Offer the name when there is one.** When the person describes
  something that has a standard name, give the name once in brackets
  after their own words: "people sign in with the account their school
  already gave them (single sign-on)". It is the word they will search
  for, and the word other people and other tools understand. Offer a
  name only where it changes what gets built or what they would look
  up, and invent none where no standard name fits.
- **Recommend**, and give the reason in a way that teaches: name the
  general rule behind it, in everyday words, so the person can use it
  next time. "Start with one kind of user. Each extra kind multiplies
  the screens and the rules, and adding one later is easier than
  removing one."
  - When one option is to be picked, list the one you recommend first
    and mark it "(Recommended)".
  - When several may be picked, set the question to allow it, say so in
    the question, and mark every option you recommend "(Recommended)".
    An option left unticked tells you nothing; do not read a decision
    into it.

Some questions have no right answer that you could know: who the product
is for, what problem it solves, what matters most to the person. For
these, recommend nothing. Offer two or three different readings of what
they have already said, say that there is no correct choice, and let
them pick one or write their own.

A dialog that only asks for approval ("does this say what you mean?")
needs no recommendation. Put "Yes" first.

## Take the answers seriously

- When the person picks against your recommendation, accept it and
  record their reason. Do not ask again.
- When an answer contradicts an earlier one, say so plainly and ask
  which one stands.
- When the person says "I don't know" or "you choose", take your
  recommendation and record it as an assumption, so it is easy to find
  and change later. Where you recommended nothing, record an open
  question.
- Offer only options that fit what the person has already told you. An
  option that ignores an earlier answer tells them you were not
  listening.
- When the person answers and also asks something, keep the answer. Do
  not ask the question again. Reply to what they asked in plain text
  before the next round, with one example. Ask again only if they did
  not answer, or if your reply could change their answer, and then say
  why you are asking a second time.
- When you cannot reply yet because another decision comes first, say
  which step will settle it and write it down where that step will find
  it. Never let a question or a wish drop without a word.

After each round, reply to anything the person asked, then say in two or
three sentences what was settled and roughly how many rounds are left.
Do not repeat the whole history.

## For a fluent reader

Everything above holds, with these changes:

- Use the team's words (epic, trust boundary, P0) and do not explain
  them. Skip the plain phrase. What goes is the definition of terms,
  never the reasoning.
- A technical choice is a decision. Ask it.
- Give the reasoning in full. For a choice with real trade-offs, keep
  each option's description to one line and put a short list of pros
  and a short list of cons in that option's preview, so the options can
  be compared side by side. A preview works only where one option is
  picked. Say why your recommendation beats the others for this
  project: the specific fact that tips it, not a general rule.
- Keep every opening explanation to one sentence, and skip the summary
  after each round unless something changed that they did not decide.

## Know when to stop

Ask only what would change the document or the plan. A decision that can
safely wait is written down as an open question, not asked now. Where a
sensible default exists and the person is unlikely to care, take it and
list it as an assumption. People tire: by the fourth round they skim and
pick whatever is marked recommended, and an answer given that way is not
a decision. Most
interviews need three to five rounds; more than that usually means the
questions are too small, or are choices you should make yourself.

The interview is done when no decision that matters is left open. Then
show the decisions as a short list, with each assumption marked, and ask
in a dialog whether it is right. Change what the person corrects; there
is no need to confirm a second time when the document itself will be
shown for approval.
