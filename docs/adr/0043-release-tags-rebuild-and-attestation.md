# 0043. Releases: exact tags, a fresh build per tag, and an attestation

- **Status**: Accepted
- **Date**: 2026-12-05
- **References**: STACK.md sections 1, 10 and 14; SPEC.md sections 3.1, 14.10, 14.21, 18.11b and 19.3

## Context

Foreman is published as one container image to GHCR
(`ghcr.io/toddawhittaker/foreman`), for `linux/amd64` and `linux/arm64`.
An operator pins the image by version and needs to know it came from a
reviewed commit. The update check (SPEC 14.10) reads GitHub's latest
Release, so the latest Release must always be a final version. A release
candidate is checked at Gate C before its final is tagged, and About and
the image label must name the version an operator actually runs.

## Decision

- **Exact version tags only.** A push of `vX.Y.Z` or `vX.Y.Z-rc.N`
  publishes the image under that one tag. There is no `latest`, `1` or
  `1.0`. A tag ruleset on `refs/tags/v*` blocks updating and deleting
  tags, so a published version never moves and is never reused.
- **A fresh build per tag.** A final is built again from its release
  candidate's commit, not retagged, so About and the image's version label
  say the final version. The two digests differ. Gate C vouches for the
  commit, not the digest. `SOURCE_DATE_EPOCH`, `rewrite-timestamp=true`
  and BuildKit pinned by digest make the build reproducible, and a manual
  dry run shows it by building amd64 twice.
- **A GitHub build-provenance attestation**, made in its own job with only
  the permissions it needs, and verified in the job by digest, signer
  workflow and source ref. Operators check it with `gh attestation
  verify`: the operator guide's command names the image by tag, and the
  Release page's by digest. Both verify the same attestation.
- **Approval and refusals.** The publish job waits in the `release`
  environment for my approval. It refuses a commit not on `main`, a
  malformed tag, a version already in GHCR or any registry answer but
  not-found, and a version that is not higher than, or does not descend
  from, the highest existing tag (SPEC 14.21).
- **A Release page for a final tag only,** written by a job with only
  `contents: write` and a short fixed body. I edit the real notes in by
  hand afterwards. A release candidate is optional and gets no Release.

## Consequences

- An operator can check any image against its tag and the workflow that
  built it, and the latest Release is never an rc.
- A well-formed version tag above the current highest that the workflow
  refused (its commit not on `main`, not descending from the highest tag,
  or its approval rejected) must be deleted, by lifting the ruleset
  briefly, before the next release; until then it refuses every later tag.
  This fails closed. A malformed or lower tag needs nothing, since it
  never becomes the highest, and a transient failure (a registry 401 or
  timeout, a failed tag fetch) needs only "Re-run failed jobs".
- A run waiting for approval holds the release queue.
- Retagging a release candidate as the final was rejected: it is
  byte-for-byte what Gate C checked, but About and the label would say
  `-rc.N`. Moving tags were rejected because a pinned install must never
  change under the operator.
- GoReleaser, binaries, SBOM publishing, cosign and buildx's in-index
  provenance were left out: the image is the only artifact and the GitHub
  attestation covers it.
