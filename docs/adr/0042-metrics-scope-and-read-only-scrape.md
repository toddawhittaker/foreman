# 0042. Metrics: a separate never-expiring scope, and a scrape that only reads

- **Status**: Accepted
- **Date**: 2026-12-03
- **References**: SPEC.md sections 8.15, 12.10, 14.19, 14.20 and 24; STACK.md
  sections 1, 7 and 12; issue #1058

## Context

I want Prometheus to read Foreman's state: whether each game runs, how many
players are on, how fast the game ticks, how much disk is left, when the
last snapshot was taken. Three questions came up.

First, how a scraper proves who it is. A scraper cannot sign in with a
browser, and it runs for months without anyone touching it. API tokens
(12.10) expire after 30 days and are renewed only from a signed-in browser,
so a normal token would break the scrape every month.

Second, what a scrape may do. A scrape arrives every 15 to 60 seconds,
from a program I do not control. If answering it sent RCON commands, called
Docker or went to the internet, then anyone holding the token could make
Foreman do that work as often as they liked, and a slow game would make the
scrape slow.

Third, how to read UPS (updates per second), which is the number people
want most. The research is in #1058. The game has no built-in command for
it. Lua commands over RCON (`/c`, `/sc`, `/silent-command`) turn
achievements off for that save for good, and 8.15 already forbids Lua. A
mod's own command measured 60.0 UPS exactly, but every player would need
the same mod, and a vanilla world would move to the list of modded
worlds for achievements.

## Decision

**The `metrics` scope stands outside the ladder.** Read, operate and admin
each include the one before. Metrics includes none of them and none of them
includes it. A metrics token reads `GET /metrics` and nothing else, and
gets 403 on `/mcp` and `/api/`. Every other scope gets 403 on `/metrics`.
A metrics token never expires, since no person is there to renew it. Never
expiring follows from the scope, so no field stores it. It stays Valid until
an admin revokes it.

The accepted risk is that a removed user's metrics token keeps working until
an admin revokes it, because nothing expires it. A leaked one shows who is
online and the state of the worlds, and nothing else. The token list shows
each token's owner and last use, so a stale one can be found.

**A scrape only reads.** Answering `/metrics` sends no RCON command, makes
no Docker call and contacts no one on the internet. It reports what Foreman
holds in memory, plus free space and the size of the next save, read from
the file system. Figures that need a walk of the snapshot folders are cached
for 5 minutes. Counters and histograms are written where the event happens.

**UPS comes from plain `/time`, read every 20 seconds.** A sampler in the
game monitor sends `/time` and `/players online` and keeps the answers in
memory. UPS is the change in ticks over the wall-clock time between two
readings, good to about 3 UPS. No Lua, so achievements stay on, and no mod,
so a vanilla world stays vanilla. An auto-paused game is shown by a
separate paused metric, with UPS absent. An admin's pause with players online
reads 0 UPS, which I accept.

## Rejected

- **An unauthenticated metrics port.** Simple for Prometheus, but it would
  expose who is online to anyone on the network, and an operator would have
  to firewall it. A token on the main port needs no second listener.
- **Lua polling.** It gives exact UPS, but it permanently disables
  achievements on the world, which breaks 8.15 and what players expect from
  a Foreman-run server.
- **A mod command.** It gives exact UPS without the Lua warning, but every
  player must install the mod, and a vanilla world becomes modded. Foreman's
  control mod today runs only in one-off preview containers.
- **Making the metrics scope part of the ladder, or giving it an expiry.**
  Putting it under read would let a metrics token call every read tool.
  Expiring it would break scrapes every 30 days.

## Consequences

- A scrape is cheap and cannot be turned into load on the game or on the
  network, so its failure modes are small.
- Ticks and UPS are at most 20 seconds old, and UPS is coarse. A sharper
  figure would need a mod, which I chose not to ask of players.
- An admin who removes a user must also revoke that user's metrics token.
- The token system gains a scope that behaves differently from the others,
  so every place that checks scope has to treat metrics separately. The
  database migration that adds it rebuilds the `api_tokens` table.
