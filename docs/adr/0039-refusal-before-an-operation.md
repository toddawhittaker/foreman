# 0039. A refusal is a check before an operation begins

- **Status**: Accepted
- **Date**: 2026-11-30
- **References**: SPEC.md sections 5.1, 7.3, 7.13, 10.3, 12.9 and 17.9;
  the code audit fix batch (#1122, #1131, #1137)

## Context

Foreman reports the end of an operation in three places: the page that
ran it, the audit log, and the Undo or rollback it offers afterwards.
Before the code audit, whether an error counted as "refused" depended on
the kind of error, not on when it happened. The pre-start check could fail
after a restart had already stopped the game, and the page said "Start
refused" while the game was down. A newer-format world's update could be
refused after its game had stopped. A Docker fault during a mod change's
checks was audited as `mods-refused`. In each case the page and the audit
log said nothing had changed when something had, and the page offered no
Undo for a snapshot that had been taken.

## Decision

A refusal is a check made before an operation begins, and it changes
nothing. It is audited as the action's `-refused` entry, such as
`start-refused`, and the page says "Refused". Once an operation has changed
anything (stopped the game, taken a snapshot, applied files), the same
error is a failure: it is audited as the action itself, and the page says
"Failed". `game.IsRefusal` is the one list of refusal errors that the
pages and the audit log both read, and an operation's checks run before
its first change wherever they can, so that a newer-format world, for
example, is refused before its game is stopped.

## Consequences

The page, the audit log and the Undo offer agree: "Refused" always means
nothing changed and nothing needs undoing, and "Failed" means look at what
changed. The cost is that a check which can only run after a change, such
as the pre-start check after a restart's stop, now reports as a failure
even though the same check before a plain start reports as a refusal.
Each new operation has to put its checks before its first change, or
accept that their errors are failures.

A restore and a rollback refused because the stop they need would refuse
record `restore-refused` and `rollback-refused`, as a restart records
`restart-refused` for the same check (SPEC 12.9).

Later (SPEC 7.6): a stop wins over a start in progress. The start it ends
reports the stop, not a refusal or a failure. Only the actions in
`refusedActions` (`internal/game/refusal.go`) have a `-refused` entry; a
stop refused as busy, because another operation holds the world, has
changed nothing and audits nothing.
