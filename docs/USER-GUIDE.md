# User guide

This guide is for everyday use of Foreman once it runs: starting the
server, making and switching worlds, mods, saves and snapshots, and
Foreman's own settings. It goes page by page, one task at a time.
Installing and running Foreman on a host is in the
[operator guide](OPERATOR.md).

## Contents

- [Who can do what](#who-can-do-what)
- [Find your way around](#find-your-way-around)
- [The Server page](#the-server-page)
- [Worlds](#worlds)
- [Generate a world](#generate-a-world)
- [Import a world](#import-a-world)
- [Mods](#mods)
- [Saves](#saves)
- [Snapshots](#snapshots)
- [Favorites](#favorites)
- [Game settings](#game-settings)
- [Factory map](#factory-map)
- [Restart schedule](#restart-schedule)
- [Notifications](#notifications)
- [API tokens and AI assistants](#api-tokens-and-ai-assistants)
- [Foreman's settings](#foremans-settings)
- [Languages and themes](#languages-and-themes)
- [On a phone](#on-a-phone)

## Who can do what

Foreman has one role: **every signed-in user is an admin** and can do
everything in this guide. Treat each account with the same care as root
on the host, because control of Foreman is control of Docker there
([operator guide, section 4](OPERATOR.md#4-security-you-should-know-about)).

Who else reaches Foreman, and what they may do:

| Who | What they may do |
|---|---|
| A signed-in user | Everything in the web pages: worlds, mods, saves, snapshots, settings, users and tokens. |
| A program with a **Read** token | Look at the server's state, worlds, mods, players and logs. Change nothing. |
| A program with an **Operate** token | Also start, stop and restart the server, switch worlds, take snapshots and send chat. |
| A program with an **Admin** token | Also change worlds, mods, game settings, game versions, webhooks, the restart schedule and Foreman's General settings. Not users, tokens or the access switches, and no uploads or downloads. |
| A program with a **Metrics** token | Read the Prometheus metrics at `/metrics` and nothing else. |
| A player, not signed in | Join the game, and download the running world's mods from the public mods page when an admin has turned it on. |

A token can never do more than the user who made it. Tokens are under
[API tokens and AI assistants](#api-tokens-and-ai-assistants).

## Find your way around

<img src="screenshots/signin.webp" width="600" alt="Foreman's sign-in page, with a single sign-on button and a username and password form.">

*The sign-in page. Which ways in it offers depends on how Foreman was set up.*

The menu at the top has four places:

- **Server**: the world that is running, or about to run, with its
  **Console** and **Chat** tabs. The menu item shows the server's state,
  such as "Running", on every page.
- **Worlds**: every world, plus **Favorites** and **Deleted worlds**.
- **Snapshots**: every snapshot of every world.
- **Settings**: Foreman's own settings.

The button with your name at the top right opens the language menu, the
theme (Auto, Light or Dark), **About** and **Sign out**.

A few things work the same on every page:

- **Results are toasts.** After an action, a short message slides in at
  the corner. A success goes by itself after a few seconds; an error
  stays until you close it. Escape closes the newest one.
- **Most actions answer in place.** The page updates without a reload,
  and a button shows that it is busy until its answer comes.
- **Risky actions ask first.** A confirmation page says what will happen
  and which snapshot Foreman takes first. Nothing changes until you
  confirm.

## The Server page

<img src="screenshots/server.webp" width="900" alt="The Server page: the running world's name and state, the address players join with a copy button, the Stop, Restart and snapshot buttons, the server's facts, the players and recent snapshots.">

*The Server page: the active world, its state, the join address, and its main controls.*

The Server page is the hub for the **active world**, the one the server
runs. Everything you do to it starts here and shows its progress and
result here: start, stop, restart, switch, snapshot, update and undo. It
shows the world's facts (uptime, CPU, memory, play time), the players
online, its recent snapshots, and when the next scheduled restart is.

### Start the server and join it

1. Choose **Server**. If the game image is still downloading, wait; if it
   is missing, choose **Download game image**.
2. Choose **Start server**. The page shows each step until the state is
   **Running**. The first start of a generated world makes its map, which
   takes a little longer.
3. The page shows "Players join at" and the address, with **Copy
   address**. If there is no address, ask the person who runs Foreman for
   the host's name or IP address.
4. In Factorio, choose **Multiplayer**, then **Connect to address**, and
   type the address. The game's port is 34197; you can leave it out.
   Factorio offers to download the world's mods from the mod portal when a
   player joins.

If a start fails, the page says why, in the game's own words where it
can, and offers **Try to start again**.

### Stop, restart and force stop

- **Stop server** and **Restart server** warn the players in the game's
  chat with a countdown, save the game, then stop it. Restart starts the
  same world again. You choose the countdown on the confirmation; 0 means
  no warning.
- **Cancel stop** during the countdown cancels it. Nothing is saved or
  stopped.
- **Force stop** stops the game without saving, for when it does not
  answer. Progress since the last autosave is lost.
- A stop pressed while the game is still starting wins: the game ends
  stopped.

After a crash Foreman starts the game again by itself. After three
crashes in ten minutes it stops trying and says so on this page.

### Players online

The Players list shows who is online and for how long, and everyone
else who has played this save. Each online player has
**Kick** and **Ban**, each with an optional reason. After a ban, the
result offers **Unban**. The ban list, admins and whitelist are on the
world's [Game settings](#game-settings) tab.

### Console

<img src="screenshots/console.webp" width="900" alt="The Console tab: the game's live log, a command box, and a history of commands sent with the game's replies.">

*The Console tab: the game's live log, the command box, and earlier commands with their replies.*

Choose **Server**, then **Console**. The game's log streams as the game
writes it. **Lines to show** filters it to errors or warnings, **Find in
the log** searches it, and **Follow newest** keeps the newest line in
view. **Download log** saves it. Passwords Foreman knows are hidden.

Type a command, such as `/time` or `/evolution`, and choose **Send**. The
reply shows under the command. Every command is written to the audit
log.

### Chat

<img src="screenshots/chat.webp" width="900" alt="The Chat tab: messages players sent in the game and a box to send a message as the server.">

*The Chat tab: what players say in the game, and a box to answer them.*

Choose **Server**, then **Chat**, to read the game's chat and send a
message. Players see it as a message from the server. A message is one
line and cannot start with `/`; use the Console for commands.

## Worlds

<img src="screenshots/worlds.webp" width="900" alt="The Worlds page: a list of worlds, each with its game version, Space Age on or off, when it was last played, its disk use and a Switch button.">

*The Worlds page: each world keeps its own game version and mods.*

A **world** is a map with its own mods, settings and pinned game version.
The Worlds page lists them with their version, whether Space Age is on,
when each was last played and how much disk it uses. From here you can
**Generate a world**, **Import a world**, or **Upload a save** as a new
world.

### Switch to another world

Choose **Switch** beside a world, or **Switch to this world** on its
page, and confirm. Foreman stops the running game, takes a "Before
switch" snapshot of both worlds, and starts the new one on its own game
version, if the server was running. The confirmation says which world
stops.

### A world's page

<img src="screenshots/world.webp" width="900" alt="A world's Overview tab: its facts, the players of its save with their play time, and its rename, switch, update, export, clone, favorite, archive and delete controls.">

*A world's Overview: its facts, its players, and everything you can do to it.*

Open a world from the list. Its tabs are **Overview**, **Saves**,
**Snapshots**, **Factory map**, **Mods** and **Game settings**. The
Overview holds:

- **Players in this save**: everyone who has joined the save, with each
  one's play time and when Foreman last saw them. Foreman reads them from
  a copy of the save while no game runs; while the world runs, choose
  **Read players from the newest save**.
- **Rename world**. The world's folder keeps its name.
- **Update game version**, and **Roll back** after an update (below).
- **Export world**, to move it to another Foreman (see
  [Import a world](#import-a-world)).
- **Clone world**: a new world with the same game version, mods and
  settings, keeping the current save or starting a fresh map.
- **Make favorite**: see [Favorites](#favorites).
- **Archive world** and **Delete world** (below).

### Update the game version

<img src="screenshots/version-update.webp" width="900" alt="The confirmation for updating a world to a newer Factorio version, saying Foreman downloads the game image and takes a snapshot first.">

*Updating a world's game version. Foreman downloads the image and takes a snapshot first.*

A world's page says when a newer Factorio release is out. Choose **Update
game version**, pick the version, and confirm. Foreman downloads the game
image, takes a "Before update" snapshot and moves the world to the new
version. If the update goes wrong, **Roll back to** the old version
restores that snapshot in one step.

### Archive a world

Archive a world you no longer play but want to keep. Choose **Archive
world** on its page; it takes one click.

- Its files and snapshots stay as they are, so no snapshot is taken.
- It leaves the main list and shows in the closed **Archived worlds**
  foldout at the foot of the Worlds page. It cannot be started or
  switched to, by anyone or anything.
- The active world cannot be archived; switch to another world first.
- **Unarchive world** brings it back.

### Delete a world, and get it back

**Delete world** asks you to type the world's name. Foreman takes a
final snapshot, then deletes the world's folder and its other snapshots.
The active world cannot be deleted.

The final snapshot stays under **Worlds**, **Deleted worlds** for 30
days, then it is removed for good. Until then, **Restore** brings the
world back. Tick several worlds to restore them together, or to **Delete
selected for good** at once.

## Generate a world

<img src="screenshots/generate-nauvis.webp" width="900" alt="The map preview of Nauvis drawn by the game, with each resource patch labelled with its amount, beside the planet's resource settings.">

*The map preview: the real game draws the map, and Foreman labels each resource patch with its amount.*

Generating has four steps: the world, its mods, their startup settings,
and the map settings. Only the first is needed. The world exists after
step 1, so if you stop there it shows as **Unfinished** on the Worlds
page; choose **Continue** to pick up where you left off.

1. Choose **Worlds**, then **Generate a world**.
2. Type a **World name** and pick a **Game version**. The list comes from
   Docker Hub and marks the stable release. **Or type a version** takes
   an exact one, such as `2.0.72`.
3. Tick **Space Age is on** for a Space Age world (Factorio 2.0 and
   later).
4. Leave **Also download the game image if this host does not have it**
   ticked, so the world can start.
5. Choose **Next: Mods**. Pick mods as in
   [Install mods](#install-mods-from-the-mod-portal), then choose **Next:
   Review 3 mods** (the count is your plan's), read the plan, and choose
   **Install 3 mods, then mod settings**. Or choose **Skip to mod
   settings**. Passed with no mods, the step bar shows **Mods (none)**,
   and you can still go back to add some.
6. On **Mod settings**, change any startup setting a mod has, or choose
   **Skip to map settings**. With no such setting, Foreman skips this step.
7. On **Map settings**, keep the preset or change it, and choose
   **Preview map** to see it. Choose **Finish**.

To start from a saved setup instead, pick one under **Start from a
favorite** on step 1 and choose **Use favorite**.

The first world you make becomes the active one. Its map is made when it
first starts, from the settings saved in step 4. You can change them
until then; once the world has a save they are locked.

### The map preview

The preview is drawn by the real game, so what you see is the map you
get.

- **Show resource amounts** labels each patch, such as "1.2M", and lists
  the same amounts as text. Fluid wells show their yield as a percentage.
- On Vulcanus, **Show demolisher territories** outlines where the big
  worms live and marks each one's size.
- Any picture opens in a large view to zoom, pan and download it.

<img src="screenshots/generate-vulcanus.webp" width="900" alt="The map preview of Vulcanus with demolisher territories outlined and marked by size.">

*Vulcanus with its demolisher territories outlined.*

<table>
  <tr>
    <td><img src="screenshots/generate-gleba.webp" width="440" alt="The map preview of Gleba with its resource amounts, beside its terrain settings."><br><em>Gleba.</em></td>
    <td><img src="screenshots/generate-fulgora.webp" width="440" alt="The map preview of Fulgora with scrap patches labelled on its islands."><br><em>Fulgora.</em></td>
  </tr>
  <tr>
    <td><img src="screenshots/generate-aquilo.webp" width="440" alt="The map preview of Aquilo, with fluid yields shown as percentages."><br><em>Aquilo.</em></td>
    <td><img src="screenshots/generate-maraxsis.webp" width="440" alt="The map preview of a planet added by a mod, with its resource patches labelled."><br><em>A planet added by a mod.</em></td>
  </tr>
  <tr>
    <td><img src="screenshots/generate-moshine.webp" width="440" alt="The map preview of another planet from a mod, with many labelled patches."><br><em>Another mod planet, with the mod's own default richness.</em></td>
    <td><img src="screenshots/generate-vesta.webp" width="440" alt="The map preview of a gas planet from a mod, with gas spots sized in tiles."><br><em>A gas planet from a mod: spots are sized in tiles.</em></td>
  </tr>
</table>

### Planet mods and the star map

If the world's mods add planets, step 4 lists them with their resource
controls, and the preview draws them. Foreman reads the list from a short
run of the world's own game, which can take up to a minute the first
time. If the page was opened from another site, such as a sign-in page,
it asks for one more click before it runs the game.

On a 2.1 world, **Draw from a real game** beside a planet's picture makes
a throwaway map with the world's mods and charts the area around the
start. It shows terrain a mod makes by script, which the fast preview
cannot, and takes 15 to 40 seconds.

With all planets shown, the preview ends with a **Star map**: the
planets, moons and routes as the game places them, a mod's planets
included.

<img src="screenshots/starmap.webp" width="600" alt="The star map of a world with planet mods: the sun, the planets and the routes between them.">

*The star map at the end of the preview.*

<img src="screenshots/large-view.webp" width="900" alt="The large view zoomed in on a moon from a mod, with resource patches labelled, beside its settings.">

*The large view zooms and pans any picture.*

If you remove a planet mod after saving step 4, the world will not start
until you save step 4 again; the Server page links you there.

### Map exchange strings

A map exchange string is Factorio's own text form of a map's settings. It
starts with `>>>` and ends with `<<<`. It carries the map settings only,
not mods.

- **Use one.** On step 4, **Map settings**, open **Fill from a map
  exchange string**, paste the string, and choose **Fill the settings**.
  Its settings replace the ones on the page, and you can still change
  them before **Finish**. The string must come from the same line of game
  versions as the world (1.1, 2.0 or 2.1) and no newer version than the
  world's; when it does not fit, Foreman says which versions would.
- **Get one.** A world's page shows its **Map exchange string** with a
  **Copy map exchange string** button. Paste it into Factorio's map
  generator to make the same map. Foreman makes it from the map settings
  Generate saved, or, for an imported world or a seed left to chance,
  from the world's newest save. Each favorite with map settings shows its
  string on the Favorites page too.

## Import a world

<img src="screenshots/import.webp" width="900" alt="The Import a world page with its three ways in: a folder from the inbox, a save upload, and a world file from another Foreman.">

*Importing: from a folder, from one save, or from another Foreman's world file.*

Choose **Worlds**, then **Import a world**. Importing copies files into a
new world; the originals are never moved or changed. There are three
ways in:

- **Import a folder.** The folder must be in Foreman's inbox, `import/`
  in its data directory, with the save zip at the top level and the mods
  in `mods/`. A Factorio server layout (`saves/`, `mods/`, `config/`)
  works too. Pick the folder, check the game version and Space Age, and
  choose **Import folder**. The person who runs Foreman puts folders
  there ([operator guide, section 10](OPERATOR.md#10-import-folders-from-the-host)).
- **Upload a save.** Pick one save file and choose **Upload and import**.
  If the save uses mods, the next page offers to download them from the
  mod portal.
- **Import a world file**, made by **Export world** on another Foreman.

### Move a world to another Foreman

A world file moves a whole world in one ZIP: its saves, mods, settings
and which save loads.

1. On the old Foreman, open the world and choose **Export world**. Pick
   **All saves** or **Only the save that loads next**. A running world
   exports its last save on disk.
2. On the new Foreman, choose **Worlds**, **Import a world**, and drop
   the file on **Import a world file**. Check the preview, change the name
   if you like, and choose **Import world**.

The game password, the RCON (remote console) password and the
factorio.com login stay behind; set a game password again in Game
settings. A mod may keep a
token in `mod-settings.dat` or in a save, and that does travel, so treat
the file like a save. The audit log, restart schedule and notifications
stay on the old Foreman. A world file always makes a new world.

## Mods

<img src="screenshots/mods.webp" width="900" alt="A world's Mods tab: the installed mods, each with its version and whether it is up to date.">

*A world's Mods tab: what is installed, and whether each mod is up to date.*

Each world has its own mods, on its **Mods** tab. Mod downloads need the
factorio.com account (see [Foreman's settings](#foremans-settings));
searching works without it.

### Install mods from the mod portal

<img src="screenshots/mod-search.webp" width="900" alt="Searching the mod portal from a world's Mods tab, with a mod picked into the plan beside the results.">

*Searching the mod portal. Picks go into one plan.*

1. Open the world's **Mods** tab.
2. Under **Find a mod**, type part of a mod's name in **Mod name**. The
   results appear as you type, and only mods for this world's game
   version are listed.
3. Choose **+** on each mod you want. It joins the **Plan** beside the
   results, with the mods it needs. Picks are kept while you search and
   page. Take one out with its cross, or choose **Clear plan**.
4. Choose **Review and install 3 mods** (the count is your plan's).
   Foreman shows one plan: your picks, every mod they depend on, optional
   and recommended mods you can tick, and the steps it will take. Read it.
   If you open the plan from a bookmark or another site, Foreman first
   asks you to choose **Show the plan**.
5. Choose **Install**. Its count includes the mods your picks need.

Foreman takes a "Before mod change" snapshot first. If the server is
running, it warns players, stops the game, changes the mods and starts it
again. The result offers a one-click **Undo**, which restores that
snapshot.

### Change installed mods

Each installed mod offers **Update to** a newer version when there is
one, and in its **More** menu **Change version**, **Disable** and
**Remove**. A disabled mod shows **Enable** beside it instead. **Update
all** updates every mod at once. Every change goes through the same plan
and snapshot.

The Mods tab also has:

- **Upload a mod zip**, for a mod you have as a file.
- **Match mods to the save**, which installs the mods a save was made
  with, changes versions and disables the rest. You see the plan first.
- **Download mod-settings.dat** and **Replace mod-settings.dat**, to copy
  mod settings to or from a Factorio client.

### Mod settings

<img src="screenshots/mod-settings.webp" width="900" alt="Editing a world's mod settings, with the mods' coloured text and icons as the game shows them.">

*Mod settings, with the mods' coloured text and icons.*

Choose **Edit mod settings** on the Mods tab. Foreman shows each mod's
settings with the game's coloured text and the mod's own icons. Startup
settings apply when the world next starts, so on a running world Foreman
restarts it.

### The public mods page

When an admin turns it on under **Settings**, **Public mods**, players
can open `/public/mods` without signing in and download the running
world's mods. Nothing else is shown there: no save, setting, password,
player or log. A reverse proxy may need a rule for it
([operator guide](OPERATOR.md#let-players-reach-the-public-mods-page)).

## Saves

<img src="screenshots/saves.webp" width="900" alt="A world's Saves tab: its save files, newest first, with when each was saved and its size, and a Load next button on each row.">

*A world's Saves tab: every save, and which one loads next.*

A world's **Saves** tab lists its save files, newest first. Choose a save
to download it.

- **Load next.** The game loads the newest save when it starts. To load
  an older one, choose **Load next** on its row. It applies to the next
  start only; after that the newest save loads again. The Server page
  says which save loads next.
- **Upload a save** adds a save file to this world. It never replaces one
  with the same name.

## Snapshots

<img src="screenshots/snapshots.webp" width="900" alt="A world's Snapshots tab: snapshots taken by hand with their labels, and automatic ones taken before switches and mod changes, each with Restore and Delete.">

*A world's snapshots: the named ones were taken by hand, the rest automatically before risky changes.*

A snapshot is a complete copy of a world's folder. Foreman takes one
before every risky change: a switch, a mod change, a settings save, a
game update, a restore and a delete. You can take your own at any time.

- **Take a snapshot.** On the Server page, or on a world's **Snapshots**
  tab with an optional label such as "Before the rocket launch".
- **Restore.** Choose **Restore** on a snapshot and confirm. Foreman
  snapshots the world as it is now, so a restore can be undone too. A
  running world is warned, saved and stopped first, then started again.
- **Delete.** Tick snapshots and choose **Delete selected**, or **Select
  all automatic** to tick every automatic one. The confirmation says how
  much space it frees.

The **Snapshots** item in the top menu lists every world's snapshots in
one place, deleted worlds included. Foreman keeps the newest 10
automatic snapshots per world by default and never removes the ones you
took by hand; the number is a [General setting](#foremans-settings).

## Favorites

<img src="screenshots/favorites.webp" width="900" alt="The Favorites page with two saved setups, one opened to show its mods.">

*Favorites keep a world's setup for new worlds.*

A favorite holds a world's game version, Space Age setting, map settings,
server settings without passwords, mods and mod settings, so new worlds
can start from the same bundle.

- **Make one.** On a world's Overview, type a **Favorite name** and
  choose **Make favorite**.
- **Use one.** Choose **Generate** beside it on **Worlds**, **Favorites**,
  or pick it on step 1 of Generate.
- **Share one.** **Export** saves it as a file; **Import a favorite**
  adds one another Foreman exported.
- **Rename** and **Delete favorite** do what they say.

<img src="screenshots/favorites-apply.webp" width="900" alt="Generating a world from a favorite: the review lists the mods Foreman will download and the snapshot it takes first.">

*Generating from a favorite: the review lists the mods to download.*

## Game settings

<img src="screenshots/game-settings.webp" width="900" alt="A world's Game settings tab, with its sub-pages listed beside the form and a save bar counting unsaved changes.">

*Game settings: one form, split into sub-pages.*

A world's **Game settings** tab edits its `server-settings.json`. Its
sub-pages are **Listing** (name, description, visibility), **Players and
access** (game password, player limit, kicking idle players, user verification),
**Gameplay** (auto-pause and who may pause or use commands), **Saving**
(autosave interval and slots), **Network**, **Admins**, **Ban list** and
**Whitelist**.

1. Change what you need on any sub-page. Edits are kept while you move
   between sub-pages, and the save bar counts them.
2. Save. Foreman shows what will change and waits for you to confirm.
3. Confirm. Foreman takes a "Before settings change" snapshot and writes
   the file.

The game reads these settings only when it starts, so on a running world
the change applies at the next restart, and the page links to **Restart**.
Admin, ban and whitelist changes apply at once. The game password is
never shown back; the form only says whether one is set. For keys the
form does not show, **Edit server-settings.json as JSON** opens the whole
file, and Foreman checks it before saving.

## Factory map

A world's **Factory map** tab draws each surface of its newest save, such
as each planet and space platform, from the game's own map. It needs
Factorio 2.0.61 or newer. Tick layers under **Buildings to show on the
map** to outline belts and inserters, production, power, rail and more.
Zoom, pan, and download the picture.

**When to draw** sets when Foreman draws it:

- **Manual**, the default: only when you choose **Draw factory map**.
- **Automatic**: also once the world has been stopped for 2 minutes and
  its save has changed, while no game runs.
- **Off**: never; the last picture stays.

Foreman draws from a copy of the save, so the game is never touched.
Drawing beside a running game needs extra memory on the host, and by
default it is refused while players are online.

## Restart schedule

<img src="screenshots/schedule.webp" width="900" alt="The Restart schedule settings: a switch, a time of day, a row of weekday checkboxes with Monday to Friday ticked, a time zone, how long to wait for players to leave, and a Skip next restart button below the form.">

*The restart schedule: one restart a day, on the days you pick, for the active world.*

Under **Settings**, **Restart schedule**, tick **Restart the active
world on a schedule**, set the **Time**, the **Days** and the **Time
zone**, and how long to **Wait for players to leave for up to**. **Skip
next restart**, here or on the Server page, skips only the next one, and
**Undo skip** takes it back. At the set time Foreman waits until
nobody is online, warns in the game's chat for 60 seconds, and restarts.
If someone joins during the warning, it waits again; if players are
still online when the wait runs out, that day's restart is skipped. It
never starts a stopped or crashed server. The details are in the
[operator guide, section 14](OPERATOR.md#14-restart-schedule).

## Notifications

<img src="screenshots/notifications.webp" width="900" alt="The Notifications settings: a list of webhooks, each with its service, events and language, and a button to add one.">

*Notifications: webhooks to Discord, ntfy, Pushover or any address.*

A webhook sends a short message to a chat channel or a phone when
something happens, so nobody has to watch Foreman. Under **Settings**,
**Notifications**, choose **Add a webhook**:

1. Pick the **Service**: Discord, ntfy, Pushover or generic JSON.
2. Paste the **Webhook address**, or for Pushover the user key and
   application token.
3. Pick the **Language of the messages**, and the events under **Send a
   message when**: starts, stops, crashes, players joining and leaving,
   scheduled restarts, low disk and expiring API tokens.

After you save, the page shows only the service and host name; the
address is never shown again. Each webhook has **Edit** and **Delete**.
The events, the generic JSON body and the addresses Foreman refuses are
in the [operator guide, section 12](OPERATOR.md#12-webhooks).

## API tokens and AI assistants

<img src="screenshots/api-tokens.webp" width="900" alt="The API tokens settings: the MCP and REST API access switches, a form to create a token with a name and scope, and a list of tokens with their scopes and expiry dates.">

*API tokens: one per program, each with its own scope.*

An API token lets a program act as you: an AI assistant such as Claude
Code through MCP (Model Context Protocol), a script through the REST
API, or Prometheus reading metrics. Under **Settings**, **API tokens**:

1. Turn on **MCP access** or **REST API access**, as the program needs.
   Each has its own switch.
2. Under **Create a token**, type a **Name** and pick the smallest
   **Scope** that does the job: **Read**, **Operate**, **Admin** or
   **Metrics** (see [Who can do what](#who-can-do-what)).
3. Choose **Create token**. Foreman shows the secret once, with the MCP
   endpoint, REST API and metrics addresses. Copy it then.

A token expires 30 days after it was made or last renewed; from 5 days
before, a banner offers **Renew**, which keeps the same secret. A Metrics
token never expires. **Revoke** ends a token for good. Every action a
token takes is in the audit log under its name, and chat it sends starts
with its name. Actions that delete or overwrite something show the
program a preview and need a second, confirming call.

<img src="screenshots/mcp.webp" width="900" alt="A list of API tokens for an AI assistant, a chat bot and a home automation system, each with its scope and expiry date.">

*Tokens for an AI assistant and other programs.*

How to connect Claude Code, call the REST API with `curl`, and scrape
metrics are in the operator guide:
[Connect an AI assistant](OPERATOR.md#connect-an-ai-assistant),
[Use the REST API](OPERATOR.md#use-the-rest-api) and
[Read metrics with Prometheus](OPERATOR.md#read-metrics-with-prometheus).

## Foreman's settings

<img src="screenshots/foreman-settings.webp" width="900" alt="Foreman's General settings: snapshots to keep, the stop countdown, audit retention, upload limits, the update check and game icons.">

*The General settings tab.*

**Settings** in the top menu opens Foreman's own settings, as tabs:
**General**, **Restart schedule**, **Notifications**, **Public mods**,
**API tokens**, **Users**, **Audit log** and **factorio.com account**.

- **General**: automatic snapshots to keep per world, the default stop
  countdown, how long the audit log keeps entries, the largest save and
  mod uploads, the check for new Foreman versions, and game icons from
  the Factorio wiki. Each is explained on the page and in the
  [operator guide](OPERATOR.md#general).
- **factorio.com account**: the account Foreman uses to download mods.
  Fill in the username and the token from your factorio.com profile, and
  choose **Save account**. The token is never shown again. Every admin's
  mod downloads use this one account.

### Users

<img src="screenshots/users.webp" width="900" alt="The Users settings: every user with how they sign in and when they were created, Rename, Reset password, Block or Unblock and Delete buttons on each row, and a form to change your own password.">

*The Users tab.*

The **Users** tab lists every user, how each signs in (password, proxy or
single sign-on) and when they were created.

- **Change password** under **Your password**, if you sign in with
  one. It signs you out everywhere else.
- **Rename** a user, yourself included. A proxy user is renamed at the
  proxy instead.
- **Reset password** gives another password user a new random password,
  shown to you once.
- **Block** another user: they cannot sign in and their API tokens are
  refused until you **Unblock** them.
- **Delete** another user. Their sessions and API tokens stop at once.
- You cannot block, delete or reset the password of your own account.
- The web pages cannot add a password user. People who sign in through a
  proxy or single sign-on get a user the first time they arrive. If no
  one can sign in to reset a password, reset it on the host
  ([operator guide](OPERATOR.md#reset-a-forgotten-password)).

### Audit log

<img src="screenshots/audit-log.webp" width="900" alt="The audit log filtered to one world: snapshots, console commands, a chat message, a world switch and server starts and stops, each with who did it and when.">

*The audit log: who did what and when.*

The **Audit log** tab lists what was done, newest first: when, by whom
(with the token's name when a program did it), what, on which world, and
a detail. It never holds a secret. Narrow it with **User**, **Action**
and **World**, then **Filter**. **Export CSV** downloads every entry the
filters match.

## Languages and themes

<img src="screenshots/i18n.webp" width="900" alt="The Server page shown in German.">

*The Server page in German.*

Foreman speaks English, German, Russian, Simplified Chinese, French,
Spanish, Polish and Czech. It starts in your browser's language, and the
language menu under your name, also on the sign-in page, changes it for
this browser. The translations are made by AI; corrections are welcome
as GitHub issues.

The same menu sets the theme: **Auto** follows your system, or choose
**Light** or **Dark**. The choice stays in this browser.

<img src="screenshots/worlds-light.webp" width="900" alt="The Worlds page in the light theme.">

*The light theme.*

## On a phone

Every page works on a phone, down to 320 pixels wide, in both themes. On
a narrow screen a page's buttons sit below its tabs, and the mod plan
holds to the foot of the screen. The common
tasks, such as starting the server, switching worlds or taking a
snapshot, take the same clicks as on a desktop.

<table>
  <tr>
    <td><img src="screenshots/phone.webp" width="260" alt="The Server page on a phone, in the light theme."><br><em>The Server page on a phone, light theme.</em></td>
    <td><img src="screenshots/phone-dark.webp" width="260" alt="The Server page on a phone, in the dark theme."><br><em>The Server page on a phone, dark theme.</em></td>
  </tr>
</table>
