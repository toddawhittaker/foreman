# 0040. Snapshots are ordered by a number, not by the clock

- **Status**: Accepted
- **Date**: 2026-11-30
- **References**: SPEC.md sections 6.4, 6.6, 6.7 and 10.4; issue #1169

## Context

A world's snapshots were ordered by the time in each one's
`snapshot.json`. Rollback restores the newest "Before update" snapshot
whose version is older than the world's (SPEC 10.4), and retention keeps
the newest automatic snapshots and removes the rest (SPEC 6.6). Both trust
that a later snapshot has a later time. The host clock does not promise
that: an NTP step, a hand-set clock or a restored virtual machine can move
it back. After that, rollback could restore the snapshot from an earlier
update, putting the world two versions back, and retention could remove
the newer snapshot and keep the older one.

## Decision

The clock is not trusted for order. Each snapshot's `snapshot.json`
holds `seq`, a number one above the highest `seq` among the world's
snapshots when it is taken. A world's snapshots are taken under its lock,
so no two are numbered at once. Every list of a world's snapshots,
rollback's pick and retention's order come from `seq`, newest first. The
time stays beside it, for people to read and to name the folder.

A snapshot written before this change has no `seq` and reads as 0. It
sorts below every numbered snapshot, and old snapshots sort among
themselves by time, as before. The first new snapshot of such a world is
numbered 1, so every snapshot taken from now on counts as newer than every
old one, which it is.

## Consequences

Rollback and retention follow the order snapshots were taken in, whatever
the clock did. Old snapshots keep the order they had.

A number is reused if the newest snapshot is removed by hand and another is
taken: the new one is still newer than every snapshot left, so the order
holds. A snapshot whose `snapshot.json` cannot be read is not counted
when the next number is chosen; it is skipped by every list anyway.

Numbers are per world: they order one world's snapshots, never two
worlds'. Anything that orders snapshots of several worlds together still
reads their times.

The clock guard in `internal/world/purge.go` (`stampDeleteTime` and
`timed`) reads `Snapshots[0]`, which is now the highest number, so it
compares a world's delete time with the last snapshot taken, the "before
delete" one the delete made, and that is the snapshot the guard means even
when a clock moved back has given an older snapshot a later time.
