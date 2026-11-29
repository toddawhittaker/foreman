---
name: project-setup
description: Use when the user wants to set up or plan a new project from the beginning, or asks what to do next before any code exists. Writes the project's CLAUDE.md, then runs the vision, spec, stack and doc-check skills in order, stopping for the user's approval after each, and picks up where an earlier session stopped.
---

# Setting up a project

A project starts with three short documents, each built on the one
before:

1. **Vision** (`docs/VISION.md`): what the product is for and what it
   will never be.
2. **Spec** (`docs/SPEC.md`): what it must do.
3. **Stack** (`docs/STACK.md`): the tools it is built with.

Then a check that the three agree, and then building, one slice at a
time.

## Steps

1. **Check the machine.** Do this before any commit, and fix what is
   cheap to fix rather than only reporting it.
   - `git config --global user.name` and `user.email`. If either prints
     nothing, ask in a dialog for the person's name or the email
     address their commits should carry, and set it with
     `git config --global`. Say why: every commit records both, and
     GitHub links a commit to an account by its email. Suggest the
     private `noreply` address shown in GitHub's email settings: if the
     person turns on "Block command line pushes that expose my email",
     GitHub rejects every push that carries their real address.
   - `make`, `jq` and `gitleaks`, each with `command -v`. Name any that
     are missing and say what each is for: `make` runs the checks, `jq`
     lets the session hooks work (without it they skip without a word),
     and `gitleaks` scans each commit for passwords and keys.
   - `gh auth status`. If it is not signed in, ask the person to run
     `gh auth login` themselves, because it opens a browser. If the
     token scopes leave out `workflow`, ask them to run
     `gh auth refresh -s workflow`: without that scope GitHub refuses
     any push that changes `.github/workflows/`, which the first epic
     does when it adds CI. Once it is signed in, run `gh auth setup-git`,
     so a plain `git push` signs in through `gh` instead of asking for a
     password in the middle of an agent's work.
   - `git symbolic-ref --short HEAD`. If the branch is not `main`, ask
     in a dialog whether to rename it with `git branch -m <name> main`,
     because the skills and `docs/WORKFLOW.md` assume `main`. Also offer
     `git config --global init.defaultBranch main`, so the next project
     starts on `main`. If a GitHub copy already exists with another
     default branch, say so and leave the rename on GitHub to the
     person.
2. **Find the place.** First resolve the project instruction file. In a
   dual install (both team-version files exist), use AGENTS.md for a new
   project. If one entry imports or points to the other, read and edit
   the owner for all references to the project guide below. Preserve the
   entry file. If both contain independent project rules, show the
   differences and ask which file should own the common rules before
   editing. Retain provider-specific instructions and scoped overrides.
   For a dual install, include both team-rule paths in the owner and
   label each by provider, so each session reads its own runtime rules.
   When the owner contains only the installer’s routing instructions,
   fill in its project sections as for a missing file. Keep a pointer-only
   entry short. All later skills update the owner, including the first
   epic’s closing task.
   If `CLAUDE.md` is missing, write it now in the shape
   given in [CLAUDE-FORMAT.md](./CLAUDE-FORMAT.md) and commit it. Mark
   each document that does not exist yet "(to come)", leave out the
   `Reader:` line (the `interview` skill adds it), and leave the product
   sentence and the project rules in angle brackets. If `CLAUDE.md` exists
   but has no pointer to `.claude/team/RULES.md`, add the "How work gets
   done here" section from that format, and offer to remove any lines that
   restate those rules. Then read the status line of each document that
   exists. The next step is the first document that is missing or still
   `draft`. When all three are approved, the next step is 6, unless
   "Where the project stands" in `CLAUDE.md` says the project is ready
   to build; then it is 8. If `git config core.hooksPath` is not set and
   `.githooks/` exists, check that the secret scanner named in
   docs/WORKFLOW.md, "Secret scanning", is installed. If it is, set the
   path to `.githooks`. If it is not, leave the path unset, because the
   hook would refuse every commit, and tell the person what to install
   and that commits are not scanned for passwords and keys until then.
3. **Say where things stand**, in four sentences at most: the three
   documents, which one is next, and that a decision made in the wrong
   order gets made twice. This is the only introduction; the skills you
   call next add one sentence each at most.
4. **Run the next skill.** Call the Skill tool with `vision`, `spec` or
   `stack`, whichever is next. That skill interviews the person, writes
   its document and gets it approved. Once the vision is approved, write
   the product sentence and the project rules in `CLAUDE.md`, drawn from
   the vision's principles, its limits and what it will not do. Show the
   rules for approval, then commit, so the spec and the stack are written
   against them. After each document is approved, remove its "(to come)"
   mark and update "Where the project stands".
5. **Stop between steps.** After each of the three documents is
   approved, ask in a dialog whether to go on now or stop here. These
   documents need thought, and a break often improves the next one. If
   they stop, tell them how to come back: start Claude in this folder
   and say "set up the project", and it will carry on from the next
   step. Say roughly how long the next step takes.
6. **Check.** When all three are approved, call the Skill tool with
   `doc-check` and settle what it finds that needs a decision.
7. **Get the project ready to build.**
   - Fill in any parts of `CLAUDE.md` still in angle brackets, and
     "Where the code lives" in `docs/WORKFLOW.md`. Leave the rest of
     `docs/WORKFLOW.md` for the first epic: its commands and CI times
     cannot be known before code exists. Set "Where the project stands"
     to say that the documents are approved and checked and the project
     is ready to build. Step 2 looks for that sentence, and the first
     epic's closing task deletes the section. Commit.
   - Fill in `docs/REVIEW.md`, one section per role, from the approved
     documents: the invariants behind the spec's requirements, its
     security section for the trust zones and threat assumptions, its
     accessibility and design section, and the stack's choices that are
     hard to undo. Cite requirement numbers; do not restate them. Where
     the product has nothing particular for a role, write "Nothing
     particular to this product." Write it in the author's voice
     (docs/WORKFLOW.md, "Writing as the author"). Show it for approval, then commit.
   - Hold `CLAUDE.md` to [CLAUDE-FORMAT.md](./CLAUDE-FORMAT.md): under
     150 lines, and nothing from the vision, spec or stack beyond a
     pointer to it, the product sentence and the project rules.
   - Do not create the `Makefile` or a `verify` target. The first epic
     does, because a check that cannot pass yet would stop every agent
     that edits code.
   - Building needs a copy of the project on GitHub, a website that
     keeps the project and its history and is where each piece of work
     is checked before it is accepted. If `git remote` shows none, say
     that in those words and ask in a dialog whether to create a private
     copy now, under which account, or later. Create it only on a yes,
     then put its address in `docs/WORKFLOW.md`.
   - Once the copy exists, check its merge settings with `gh repo view
     --json squashMergeAllowed,mergeCommitAllowed,defaultBranchRef`.
     The merger agent squash-merges every task pull request, and a pull
     request that brought `main` into its branch needs a merge commit,
     so both must be allowed; if either is off, turn it on with
     `gh repo edit --enable-squash-merge --enable-merge-commit` and say
     so. If the default branch is not `main`, tell the person. Leave
     branch protection for the first epic: a rule that requires a check
     cannot be set before CI exists, and setup commits straight to
     `main`.
8. **Hand over.** If the project is on GitHub, check that `origin/main`
   holds the last setup commit. If it does not, push `main` and say in a
   sentence that this saves the documents to GitHub: the first epic
   starts from `origin/main`. Then tell the person the project is
   ready for its first build step and that saying "run epic 1" starts
   it. If it is not, say that building cannot start until it is, say
   what they need to do first, and write that in `HANDOFF.md`.

Never write two documents in one step, and never start a document
before the one before it is approved.
