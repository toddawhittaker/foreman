<img src="docs/brand/foreman-wordmark-800.webp" alt="Foreman" width="400">

# Foreman

[![ci](https://github.com/toddawhittaker/foreman/actions/workflows/ci.yml/badge.svg)](https://github.com/toddawhittaker/foreman/actions/workflows/ci.yml)
[![AI transparency](https://img.shields.io/badge/AI-transparency_notice-6f42c1)](AI-DISCLOSURE.md)

Foreman is a small, self-hosted web app that runs
Factorio servers through Docker.

It manages **worlds**. A world is a map together with its own mods, its
own settings and its own pinned game version, so a modded Space Age run
and a vanilla 1.1 map can live side by side and never break each other.
You switch between them with one click.

Every risky change, such as switching worlds, changing mods, updating the
game or restoring an old save, takes a **snapshot** of the world first. A
snapshot is a complete copy of the world's folder, so a bad mod update or
a wrong click is undone in one click, and a save is never lost.

[<img src="docs/screenshots/demo-video.webp" width="640" alt="Foreman in 3 minutes, on YouTube: Factorio servers from your browser. MIT licensed, self-hosted, Docker image.">](https://www.youtube.com/watch?v=fMWBeFxBUB4)

*[Foreman in 3 minutes](https://www.youtube.com/watch?v=fMWBeFxBUB4): make a world, add mods, check Vulcanus for demolishers, and let Claude Code build a world from a favorite.
To keep this page open, middle-click the video, or Ctrl-click it (Cmd-click on a Mac), to watch it in a new tab.*

<img src="docs/screenshots/server.webp" width="900" alt="The Server page in dark mode with Space Age main running on Factorio 2.1.24: the join address, uptime, snapshot, restart and stop buttons, CPU, memory and play time.">

*The Server page: the running world, the address players join, and one-click snapshot, restart and stop.*

## Contents

- [Features](#features): worlds and snapshots, generating worlds, mods,
  the factory map, running the server, AI assistants, and sign-in.
- [How Foreman compares](#how-foreman-compares) with three other ways
  to run Factorio yourself.
- [Quick start](#quick-start)
- [Documentation](#documentation)
- [Development](#development)
- [License](#license)

## Features

Each area below is folded to keep this page short. Click a ▶ heading to
open it and see its features and screenshots.

<details>
<summary><strong>Worlds, versions and snapshots</strong>: pinned game versions, snapshots, import, clone and export</summary>

- **Worlds with pinned game versions.** Each world runs on the exact
  Factorio version it was made with, from 1.1 to 2.1. Switching to another
  world stops the game, takes a snapshot of both worlds, and starts the
  new one on its own version. Foreman downloads a game image only when
  you ask it to.
- **Updating the game, with a way back.** Updating a world's game version
  takes a snapshot first, and rolling back restores it in one step.
- **Automatic snapshots** before every risky change, plus snapshots you
  take by hand. You choose how many automatic snapshots each world keeps.
- **Import, clone and archive.** Import a world you already have from a
  folder or a save upload, clone a world to try something on a copy, and
  archive the worlds you no longer play. A deleted world can be restored
  from the Deleted worlds page for 30 days.
- **Move a world to another Foreman.** Export a world as one world file,
  with its saves, mods and settings, and import it on another Foreman.
  The game password, the RCON password and your factorio.com login stay
  behind.
- **Players of a save and play time.** A world lists every player who has
  joined its save, with each one's play time and when Foreman last saw
  them, and shows how long the map has been played.

<img src="docs/screenshots/worlds.webp" width="900" alt="The Worlds page in dark mode: six worlds on game versions 1.1.110 to 2.1.25, with Space Age on or off, when each was last played, disk use, a Switch button on each, and an unfinished world with a Continue button.">

*The Worlds page: each world keeps its own game version, and Switch moves the server to it, with a snapshot of both worlds first.*

<img src="docs/screenshots/snapshots.webp" width="900" alt="A world's snapshots: two taken by hand, before rebuilding the main bus and before the Gleba expedition, and three that Foreman took automatically before world switches and a mod change.">

*A world's snapshots. Foreman took the automatic ones before risky changes; the named ones were taken by hand. Any of them restores in one click.*

<img src="docs/screenshots/version-update.webp" width="900" alt="Updating Friends co-op from game version 2.1.23 to 2.1.25: the confirmation says Foreman downloads the game image and takes a Before update snapshot first.">

*Updating a world's game version. Foreman says what it will download and takes a snapshot first, so the update can be rolled back.*

</details>

<details>
<summary><strong>Generating worlds, with a real map preview</strong>: resource amounts, demolisher territories, mod planets and the star map</summary>

Generate a world in four short steps: the world, its mods, the mods'
startup settings, then the map settings. Only the first step is needed,
and an unfinished world waits on the Worlds page until you continue it.
Pick a preset or your own map settings, and see the map before you
commit to it. The preview is drawn by the real game, not an imitation, so
what you see is the map you get.

- **Resource patches are labelled with their amounts**, such as "1.2M",
  on the map, with the same list as text for keyboard and screen-reader
  users.
  Each planet gets its own count. Fluids that come from tiles, such as a
  modded planet's methane, are counted as spots, sized in tiles.
- **Space Age planets.** On Vulcanus, the preview draws the demolisher
  territories, so you can see where the big worms live before you land.
- **Planet mods.** When a world's mods add planets, the map settings list
  them and the preview draws them with the world's own mods loaded. On a
  2.1 world you can also draw a planet from a throwaway real game, which
  shows terrain a mod makes by script.
- **A star map.** With all planets shown, the preview ends with a map of
  the solar system: the planets, moons and routes, placed as the game
  places them, including a mod's own planets.
- **A large view** to zoom and pan any picture, with a download of each.

<img src="docs/screenshots/generate-nauvis.webp" width="900" alt="The large map preview of Nauvis, drawn by the real game, with each resource patch labelled with its amount, such as 5.2M or 685.1K, beside the planet's resource settings.">

*Generating a world: the real game draws the map, and Foreman labels each resource patch with its amount.*

<img src="docs/screenshots/generate-vulcanus.webp" width="900" alt="The map preview of Vulcanus with demolisher territories outlined and marked Small or Medium, ten small and eleven medium, beside the resource amounts.">

*On Vulcanus, the preview outlines the demolisher territories and marks each one's size.*

<table>
  <tr>
    <td><img src="docs/screenshots/generate-gleba.webp" width="440" alt="The map preview of Gleba with resource amounts, beside its stone, cliff, water and plant settings."><br><em>Gleba, with its own resource and terrain settings.</em></td>
    <td><img src="docs/screenshots/generate-fulgora.webp" width="440" alt="The map preview of Fulgora: scrap patches on its islands labelled with amounts from 1.6K to 38.5M, beside the scrap and island settings."><br><em>Fulgora's scrap patches on its islands.</em></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/generate-aquilo.webp" width="440" alt="The map preview of Aquilo, with crude oil and lithium brine yields shown as percentages and other patches as amounts."><br><em>Aquilo: fluid wells show their yield as a percentage.</em></td>
    <td><img src="docs/screenshots/generate-maraxsis.webp" width="440" alt="The map preview of Maraxsis, a planet from a mod, with its coral reef patches labelled with amounts."><br><em>Maraxsis, a planet added by a mod, drawn with the world's mods loaded.</em></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/generate-moshine.webp" width="440" alt="The map preview of Moshine, a planet from a mod, crowded with labelled patches, with its own default richness of 15000% shown in the settings."><br><em>Moshine, another mod planet, with the mod's own default richness.</em></td>
    <td><img src="docs/screenshots/generate-vesta.webp" width="440" alt="The map preview of Vesta, a gas planet from a mod, where each spot of gas tiles is labelled with its size in tiles, such as 146 tiles."><br><em>Vesta, a gas planet from a mod: gas spots are sized in tiles.</em></td>
  </tr>
</table>

<img src="docs/screenshots/starmap.webp" width="600" alt="The star map of a world with planet mods: the sun, the five Space Age planets, and Maraxsis, Moshine, Muluna, Cerys, Corrundum and Vesta, with the routes between them.">

*The star map at the end of the preview: the Space Age planets plus the ones the world's mods add, with the routes between them.*

<img src="docs/screenshots/large-view.webp" width="900" alt="The large view zoomed in on Cerys, a moon from a mod, with every resource patch labelled with its amount beside the moon's resource settings.">

*The large view zooms and pans any picture, here a moon added by a mod.*

</details>

<details>
<summary><strong>Mods</strong>: mod portal search, dependencies, mod settings and favorites</summary>

- **Mods from the mod portal**, searched from the world's Mods tab. Only
  mods that fit the world's game version are listed.
- **Dependency resolution.** Foreman works out every mod your picks
  need, shows one plan of what it will install, and takes a snapshot
  before it changes anything. Mod settings can be changed on the same
  tab.
- **Mod text as the game shows it.** Mod descriptions and settings show
  the game's bold text and colours, and the mod's own icons for the items
  and fluids they name. Where a mod has no icon, Foreman can show the
  Factorio wiki's icon instead. That is off until you turn it on in the
  settings, because each viewer's browser then contacts the wiki.
- **Favorites.** Save a world's mods, mod settings, map settings and
  server settings as a favorite, then generate new worlds from it with
  the same mod bundle in a few clicks.
- **A public mods page for players.** Turn it on, and players can see and
  download the running world's mods without signing in. Nothing else is
  shown there.

<img src="docs/screenshots/mods.webp" width="900" alt="A world's Mods page: eight mods from the mod portal installed, including Rate Calculator, Factory Planner, Bottleneck Lite and Todo List, all up to date.">

*A world's Mods tab: what is installed, and whether each mod is up to date.*

<img src="docs/screenshots/mod-search.webp" width="900" alt="Searching the mod portal for train from a world's Mods page, with Project Cybersyn picked into the plan beside the results.">

*Searching the mod portal. Picks go into one plan that Foreman reviews, with every dependency, before it installs anything.*

<img src="docs/screenshots/favorites.webp" width="900" alt="The Favorites page with two saved setups, Planet pack and Space Age QoL pack, the second opened to show its eight mods.">

*Favorites save a world's mods and settings so that a new world can start from the same bundle.*

<img src="docs/screenshots/favorites-apply.webp" width="900" alt="Generating a new world from a favorite: the review lists the eight mods Foreman will download from the portal and the snapshot it takes first.">

*Generating a world from a favorite: the review lists the mods Foreman will download and the snapshot it takes first.*

<img src="docs/screenshots/mod-settings.webp" width="900" alt="Editing a world's mod settings: Maraxsis's checkboxes and water opacity, then Muluna's settings, with the mods' coloured text and an inline planet icon.">

*Mod settings, edited in Foreman, with the mods' coloured text and icons as the game shows them.*

</details>

<details>
<summary><strong>Factory map</strong>: the game's own map of a save, with building layers</summary>

A world's Factory map tab draws each surface of its newest save as the
game's own map, with optional layers that outline belts, production,
power, rail and other kinds of building. Zoom, pan and download the
picture. Foreman draws it from a copy of the save, so the game is never
touched. It draws when you click, or by itself once the world has been
stopped for a while, if you set it to. It needs Factorio 2.0.61 or newer.

</details>

<details>
<summary><strong>Running the server</strong>: start and stop, players, console, schedules, webhooks and metrics</summary>

- **Start, stop and restart** with a countdown that warns players in the
  game's chat. After a crash the game is restarted, and after three
  crashes in ten minutes Foreman stops it and says so.
- **Live operations**: the players online and everyone who has played the
  save, kicking and banning players, the game's chat and console, and the
  game's log as it is written.
- **Game settings** in a form, split into short pages: the name and
  password, autosaves, pausing, admins, the ban list and the whitelist.
  Every save shows what will change and takes a snapshot first.
- **A restart schedule**, on the days you pick, that waits until nobody
  is online.
- **Webhooks** to Discord, ntfy, Pushover or any web address, for starts,
  stops, crashes, players joining and leaving, and more.
- **A low-disk warning** before the game's autosaves are at risk.
- **An optional VPN sidecar**, so players can join through Tailscale or
  another VPN while LAN players still join the host.
- **Metrics and logs**: Prometheus metrics at `/metrics` (each world's
  state, players, updates per second, CPU and memory, crashes, snapshots
  and free disk), read with a token of its own, and Foreman's log as JSON
  or plain text lines.

<img src="docs/screenshots/console.webp" width="900" alt="The Console page: the game's live log with a chat message from the server, the command box, and a history of the /version, /time, /evolution and /players commands with the game's replies.">

*The Console tab: the game's live log, a command box, and a history of commands with the game's replies.*

</details>

<details>
<summary><strong>AI assistants through MCP</strong>: scoped tokens for AI assistants and scripts</summary>

Foreman has an MCP (Model Context Protocol) endpoint, so an AI assistant
such as Claude Code can read the server's state and run it for you. Each
assistant gets its own token with a scope: **Read** only looks,
**Operate** can also start, stop and switch, and **Admin** can change
worlds, mods and settings. Actions that delete or overwrite something
show a preview and need a second, confirming call. Everything a token
does is in the audit log under its name. The same tokens also work on a
REST API, so a script can call the same tools with `curl`.

<img src="docs/screenshots/mcp.webp" width="900" alt="The API tokens settings page: MCP and REST API access switched on, and three tokens, Claude Code, Discord bot and Home Assistant, with their scopes and expiry dates.">

*API tokens for AI assistants and scripts, each with its own scope and expiry date.*

</details>

<details>
<summary><strong>Sign-in, languages and the interface</strong>: single sign-on, the audit log, eight languages and phones</summary>

- **Three ways to sign in**: a local username and password; trusted
  headers from a reverse proxy that signs people in for Foreman; or
  OpenID Connect (OIDC), a standard single sign-on protocol, with any
  provider that speaks it. You can turn on more than one.
- **An audit log** of who did what, with filters and a retention setting.
  Actions an AI assistant takes are listed under its token's name.
- **Eight languages**: English, German, Russian, Simplified Chinese,
  French, Spanish, Polish and Czech. The translations are made by AI, and
  corrections are welcome as GitHub issues.
- **Works on a phone**, down to 320 pixels wide, in light and dark mode.
  Pages are built and tested for keyboard and screen-reader use.
- **No waiting on reloads.** Most actions answer in place, and results
  show as short messages in the corner.

<img src="docs/screenshots/signin.webp" width="600" alt="The sign-in page in light mode, offering single sign-on above the username and password form.">

*The sign-in page, with single sign-on and a local username and password both turned on.*

<img src="docs/screenshots/i18n.webp" width="900" alt="The Server page in German.">

*The Server page in German, one of eight languages.*

<img src="docs/screenshots/audit-log.webp" width="900" alt="The audit log filtered to one world: a snapshot taken by the Claude Code API token, console commands, a chat message, a manual snapshot, a world switch and server starts and stops, each with who did it and when.">

*The audit log: who did what and when, including actions an AI assistant took under its token's name.*

<img src="docs/screenshots/worlds-light.webp" width="900" alt="The Worlds page in light mode.">

*The Worlds page in light mode.*

<table>
  <tr>
    <td><img src="docs/screenshots/phone.webp" width="260" alt="The Server page on a phone, in light mode."><br><em>The Server page on a phone, light mode.</em></td>
    <td><img src="docs/screenshots/phone-dark.webp" width="260" alt="The Server page on a phone, in dark mode."><br><em>The Server page on a phone, dark mode.</em></td>
  </tr>
</table>

</details>

## How Foreman compares

People run Factorio at home in several ways, and each of the projects
below is a sound choice for someone. I compared Foreman with three of
them, using each project's own README and documentation for its latest
release as of 4 December 2026. If I have something wrong, please open an
issue.

- **[Factorio Server Control](https://github.com/Tricade/factorio-server-manager)**,
  version 0.21.1, is a maintained fork of the original Factorio Server
  Manager. It is the closest to Foreman: one server, with "profiles"
  that each keep their own saves, mods and game version.
- **[Factorio Stack Manager](https://github.com/BrennanWoodbury/factorio-stack-manager)**,
  version 2.3.2, runs many Factorio servers at once on one home host,
  each at its own subdomain.
- **[Pelican Panel](https://github.com/pelican-dev/panel)**, version
  1.0.0-rc.4, is a general game-server panel and the newer fork of
  [Pterodactyl](https://github.com/pterodactyl/panel). Many self-hosters
  already run one for other games and add Factorio to it with a template,
  which Pelican calls an "egg".

I left out three others. Plain
[`factoriotools/factorio`](https://github.com/factoriotools/factorio-docker)
with Docker Compose is the image Foreman itself runs, with no web
interface. [Clusterio](https://github.com/clusterio/clusterio) links many
servers into one game, which is a different goal. The original
[Factorio Server Manager](https://github.com/OpenFactorioServerManager/factorio-server-manager)
last released in 2021.

✅ means the project's documentation describes the feature. ❌ means it
does not, which usually means the project does not have it. A note after
the mark says how far it goes.

<table>
  <thead>
    <tr>
      <th></th>
      <th>Foreman</th>
      <th><a href="https://github.com/Tricade/factorio-server-manager">Factorio Server Control</a></th>
      <th><a href="https://github.com/BrennanWoodbury/factorio-stack-manager">Factorio Stack Manager</a></th>
      <th><a href="https://github.com/pelican-dev/panel">Pelican Panel</a></th>
    </tr>
  </thead>
  <tbody>
    <tr>
      <th colspan="5" align="center"><h3>Running servers</h3></th>
    </tr>
    <tr>
      <td>Runs several servers at once</td>
      <td>❌</td>
      <td>❌ One manager per server</td>
      <td>✅</td>
      <td>✅ Across machines</td>
    </tr>
    <tr>
      <td>Gives each server its own subdomain</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅ Through Cloudflare</td>
      <td>❌</td>
    </tr>
    <tr>
      <td>Runs games other than Factorio</td>
      <td>❌</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#restart-schedule">Restarts on a schedule</a></td>
      <td>✅ Waits for an empty server</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>Worlds and game versions</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#worlds">Keeps separate setups, each with its own map, mods, settings and game version</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
      <td>✅ Edited as files</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#worlds">Pins an exact game version for each setup</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#update-the-game-version">Rolls back a game update</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>✅ Recovery save only</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#import-a-world">Imports an existing save</a></td>
      <td>✅ Installs its mods</td>
      <td>✅ Installs its mods</td>
      <td>✅ Installs its mods</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#move-a-world-to-another-foreman">Moves a whole setup to another install</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>❌ Piece by piece</td>
      <td>✅ Between its machines</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>Saves and backups</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#snapshots">Copies the world before every risky change</a></td>
      <td>✅</td>
      <td>❌ Only when switching profiles</td>
      <td>❌ Only before image updates</td>
      <td>❌</td>
    </tr>
    <tr>
      <td>Takes backups on a schedule</td>
      <td>❌</td>
      <td>✅ Also when the last player leaves</td>
      <td>✅</td>
      <td>✅</td>
    </tr>
    <tr>
      <td>Stores backups off the host</td>
      <td>❌</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅ S3</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>New maps</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#the-map-preview">Previews the map with the real game</a></td>
      <td>✅ With resource amounts and mod planets</td>
      <td>✅</td>
      <td>✅ Plus a test start</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#map-exchange-strings">Imports and exports map exchange strings</a></td>
      <td>✅</td>
      <td>❌</td>
      <td>✅</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#favorites">Saves reusable setups for new worlds</a></td>
      <td>✅ Mods and all settings</td>
      <td>✅ Mods only</td>
      <td>✅ Mods and map settings</td>
      <td>❌</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>Mods</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#install-mods-from-the-mod-portal">Searches the mod portal</a></td>
      <td>✅ Matches the game version</td>
      <td>✅ Matches the game version</td>
      <td>✅</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#install-mods-from-the-mod-portal">Resolves mod dependencies</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#mod-settings">Edits mod startup settings</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#the-public-mods-page">Lets players download the server's mods, even ones gone from the portal</a></td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
      <td>❌</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>Running the game</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#console">Has a live console</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#players-online">Kicks and bans players from the page</a></td>
      <td>✅</td>
      <td>❌ Console only</td>
      <td>❌ Console only</td>
      <td>❌ Console only</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#factory-map">Draws a factory map of a save</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#notifications">Sends webhooks</a></td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/OPERATOR.md#read-metrics-with-prometheus">Exports metrics</a></td>
      <td>✅ Prometheus</td>
      <td>❌</td>
      <td>❌</td>
      <td>❌ Graphs only</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>People and access</h3></th>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#users">Has several user accounts</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>❌ One password</td>
      <td>✅</td>
    </tr>
    <tr>
      <td>Has read-only or limited roles</td>
      <td>❌ All users are admins</td>
      <td>✅ Viewer</td>
      <td>❌</td>
      <td>✅ Detailed</td>
    </tr>
    <tr>
      <td><a href="docs/OPERATOR.md#17-optional-sign-in-with-openid-connect">Offers single sign-on</a></td>
      <td>✅ OIDC or proxy headers</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅ OAuth providers</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#api-tokens-and-ai-assistants">Has an API for scripts</a></td>
      <td>✅ Scoped tokens</td>
      <td>✅ Session only</td>
      <td>✅</td>
      <td>✅</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#api-tokens-and-ai-assistants">Has tools for AI assistants (MCP)</a></td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/USER-GUIDE.md#languages-and-themes">Has a translated interface</a></td>
      <td>✅ Eight languages</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅ Many</td>
    </tr>
    <tr>
      <th colspan="5" align="center"><h3>Installing</h3></th>
    </tr>
    <tr>
      <td><a href="docs/OPERATOR.md#on-unraid">Has an Unraid template</a></td>
      <td>✅</td>
      <td>✅</td>
      <td>✅</td>
      <td>❌</td>
    </tr>
    <tr>
      <td><a href="docs/OPERATOR.md#a-distroless-image">Uses a distroless image</a></td>
      <td>✅</td>
      <td>❌ Ubuntu</td>
      <td>❌ Debian with Node</td>
      <td>❌ Alpine with PHP</td>
    </tr>
    <tr>
      <td><a href="docs/OPERATOR.md#3-the-data-directory">Runs as a non-root user</a></td>
      <td>✅</td>
      <td>❌</td>
      <td>❌</td>
      <td>✅ Panel only; Wings runs as root</td>
    </tr>
    <tr>
      <td>What you run</td>
      <td>Foreman and a socket proxy; it makes the game's container</td>
      <td>One container, game inside</td>
      <td>One container; it makes the game containers</td>
      <td>The panel, a database, and an agent per machine</td>
    </tr>
    <tr>
      <td>License</td>
      <td>MIT</td>
      <td>MIT</td>
      <td>MIT</td>
      <td>AGPL-3.0</td>
    </tr>
  </tbody>
</table>

## Quick start

You need a Linux host with Docker and Docker Compose. Foreman runs in a
container next to a Docker socket proxy (a small container that passes
on only the Docker requests Foreman needs), and creates the game's
container itself.

The image is published as `ghcr.io/toddawhittaker/foreman`, with exact
version tags only, for amd64 and arm64. The newest release is on the
[releases page](https://github.com/toddawhittaker/foreman/releases)
(operator guide, section 2).

1. Make a data directory owned by user and group 845:

   ```sh
   mkdir -p data && sudo chown 845:845 data
   ```

2. Copy the compose file from the [operator guide](docs/OPERATOR.md),
   section 5, next to `data/`, and set its image to the newest release
   from the [releases page](https://github.com/toddawhittaker/foreman/releases),
   for example `ghcr.io/toddawhittaker/foreman:1.0.0`. Replace its two
   example values before you start it: `FOREMAN_SECRET_KEY` (make one
   with `openssl rand -hex 32`) and `FOREMAN_PUBLIC_ADDRESS`.
3. Start it with `docker compose up -d`, open `http://<your host>:8080`,
   and create the first admin account.

On Unraid, use the template in [`templates/`](templates/) instead. It
skips the socket proxy; the operator guide, section 5, "On Unraid", has
the steps and what that costs.

Read the operator guide's security advice (section 4) before you put
Foreman anywhere but a home network you trust: access to Docker is root
on the host. The operator guide then covers the rest of running it: a
reverse proxy, the game's port, AI assistants and metrics, webhooks,
upgrades, backups and every setting. The [user guide](docs/USER-GUIDE.md)
covers using it: generating a world, installing mods, joining the game,
snapshots and the rest, page by page.

## Documentation

- [docs/VISION.md](docs/VISION.md): what Foreman is for, its principles
  and its non-goals.
- [docs/USER-GUIDE.md](docs/USER-GUIDE.md): how to use Foreman, page by
  page.
- [docs/OPERATOR.md](docs/OPERATOR.md): how to install and run Foreman.
- [docs/SPEC.md](docs/SPEC.md): the numbered requirements.
- [docs/STACK.md](docs/STACK.md): the technology choices and why.
- [docs/DESIGN.md](docs/DESIGN.md): the user interface design rules.
- [docs/WORKFLOW.md](docs/WORKFLOW.md): branches, pull requests, checks
  and local development.
- [docs/I18N.md](docs/I18N.md): the languages, the glossary and the rules
  for writing and translating text.
- [docs/adr/](docs/adr/): decision records.
- [AI-DISCLOSURE.md](AI-DISCLOSURE.md): where AI helps make Foreman,
  and what Foreman itself does not do.

## Development

You need Go 1.27.4 (exactly; see WORKFLOW.md, "Local development"),
Docker and `make`. The linter and the browser tests run in pinned
containers, so you do not install them.

```sh
make verify   # format, vet, lint, unit tests with coverage, e2e type check
make run      # serve locally on http://localhost:8080
make e2e      # browser and accessibility tests
make image    # build the container image as foreman:dev
make demo     # record the product demo video against real game images
```

`make demo` needs a factorio.com account and the game images; the
Makefile says what to set.

CI runs the checks of `make ci` as parallel jobs on every pull request
into `main` and on every push to `main` or an `epic/**` branch. It skips
the build, tests and image when a pull request changes only files that
nothing in the build, tests or CI reads, such as the docs, or when a
green run already tested the same tree.

## License

[MIT](LICENSE).
