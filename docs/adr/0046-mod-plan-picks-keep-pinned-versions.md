# 0046. The mod plan's picks keep their pinned versions

- **Status**: Accepted
- **Date**: 2026-12-06
- **References**: SPEC.md sections 3.4, 5.12 and 9.14. Supersedes ADR 0021.

## Context

ADR 0021 put a world's mod picks in the app database, one row per mod name,
and kept only the names. A favorite pins an exact version for each of its
mods, and Generate saves those mods as the new world's picks. Only the
review page opened from the favorite read the pinned versions, straight from
the favorite. Every other way into the review, such as an Unfinished world's
Continue, the Mods tab, a draft that expired, or a favorite deleted in the
meantime, started from the names and installed the newest release that
fits. A version the admin chose on the review page lived only in the
review's draft, which is held in memory and lost after two hours or a
restart.

## Decision

- **The picks stay in the app database, not the world folder**, for the
  reasons in ADR 0021: a pick is not worth a snapshot, and a snapshot,
  clone or restore must not carry a plan.
- **Each pick may keep a pinned version.** The table `mod_plan_mods` gains a
  nullable `version` column. NULL means the newest release that fits, which
  is what every pick saved before this change means.
- **Generate saves a favorite's pinned versions with its picks** when the
  new world is on the favorite's game line and the favorite's game version
  is one Foreman supports, the same rule the favorite's review follows
  (SPEC 5.12). Otherwise it saves names only.
- **A version chosen on the review page is saved with its pick** each time
  the review is redrawn. Choosing "newest" again clears the pin. A mod that
  is not a pick is not added by this.
- **The review drawn from the picks reads the pins back.** A pinned release
  the portal no longer has is a conflict with the upload fix, as for a
  favorite today (SPEC 5.12, 9.2).
- **A favorite's files are not changed.** The pins are the world's, so
  choosing a version for one world never edits a favorite other worlds
  start from (SPEC 5.12).

## Consequences

- A world made from a favorite installs the favorite's versions however its
  review is reopened, and an admin's chosen version survives a restart.
- Removing a pick drops its pin, so adding the mod again starts from the
  newest that fits.
- A world whose game version moves to another line after a pin was saved
  keeps the pin, which may then not fit; the review shows that as a
  conflict, and choosing "newest" clears it.
- A snapshot restore, a clone or an import still carries no plan.
