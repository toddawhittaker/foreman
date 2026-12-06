# 0045. Docker's oom and die events alongside polling

- **Status**: Accepted
- **Date**: 2026-11-15
- **References**: SPEC.md sections 8.7 and 14.3; STACK.md section 5. Amends ADR 0003.

## Context

ADR 0003 chose "Poll, do not subscribe" and rejected Docker's
`GET /events`. But Docker clears a container's out-of-memory flag when it
restarts the game, often before any poll or look at the exit sees it, so
polling alone missed out-of-memory kills and could not name them (#632).

## Decision

Foreman follows Docker's `oom` and `die` events for its own games, by the
install label, alongside the poll (`internal/docker/events.go`,
`internal/game/oomevents.go`). The poll still decides the game's state;
the events make sure an out-of-memory kill is named. While the stream is
live, a start that saw the game's log end waits for that exit's `die`
event, since Docker sends `oom` before `die`. A dropped
stream is reopened from the newest event's time, waiting 1 second and
doubling to 30. When the socket proxy refuses events (401 or 403, as with
`EVENTS=0`), Foreman stops asking, logs once that it relies on polling
and may miss a kill, and goes on polling as before.

## Consequences

- Every out-of-memory kill is named when the proxy allows events, and
  nothing breaks when it does not.
- The socket proxy needs `EVENTS=1` for this; the operator guide's
  compose file sets it.
- There are two paths into the crash reason, so the event path is tested
  for a refused, a dropped and a working stream.
- The rest of ADR 0003 stands.
