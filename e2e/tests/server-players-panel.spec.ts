import { test, expect, checkPage, createAdmin, seedWorld, image21, inPlace, live, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// The Server page's Players panel (SPEC 8.1, 8.14, 16.3): every player of the save, online
// players first with an "Online" chip and their session, then the rest by play time, live.

test.use({ fakeGameOn: true });

const container = "foreman-base";
const hour = 3600 * 60; // game ticks in an hour

// Writes a players.json that counts as current for the save base loads (SPEC 8.14), so the
// fake game's own read does not replace it.
function writeRecord(f: Foreman, players: { name: string; hours: number }[], staleAsOf?: string, inexact = false) {
  const dir = join(f.dataDir, "worlds", "base");
  const st = statSync(join(dir, "saves", "base.zip"), { bigint: true });
  const ms = Number(st.mtimeNs / 1_000_000n);
  const frac = String(st.mtimeNs % 1_000_000_000n).padStart(9, "0").replace(/0+$/, "");
  const modified = new Date(ms).toISOString().replace(/\.\d+Z$/, frac ? `.${frac}Z` : "Z");
  // A stale record was made for an older save: another size, true as of staleAsOf.
  const now = staleAsOf ?? new Date().toISOString();
  writeFileSync(
    join(dir, "players.json"),
    JSON.stringify({
      format_version: 1,
      basis: { save: "base.zip", size: Number(st.size) + (staleAsOf ? 1 : 0), modified },
      as_of: now,
      seed: { at: now, save: "base.zip", game_version: "2.1.24", result: "ok" },
      tracked_since: now,
      inexact,
      game_ticks: players.reduce((n, p) => n + p.hours * hour, 0),
      players: players.map((p) => ({ name: p.name, seeded_ticks: p.hours * hour, tracked_ms: 0, last_seen: "2026-11-21T12:00:00Z" })),
    }),
  );
}

const panel = (page: Page) => page.locator("main section[aria-labelledby=players-heading]");
const rows = (page: Page) => panel(page).locator("tbody tr");

// Counts every text the announcer takes from now on.
async function watchAnnouncer(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { said: string[] };
    w.said = [];
    const a = document.getElementById("announcer")!;
    new MutationObserver(() => {
      if (a.textContent?.trim()) w.said.push(a.textContent.trim());
    }).observe(a, { childList: true, subtree: true, characterData: true });
  });
}
const said = (page: Page) => page.evaluate(() => (window as unknown as { said: string[] }).said);

// Starts the server in place and waits until the page shows it running. A join made before the
// new <main>'s stream opens is still read out, as its first send compares with who the page listed
// (SPEC 8.1, 16.3).
async function start(page: Page) {
  await inPlace(page, () => page.getByRole("button", { name: "Start server" }).click(), "Start server");
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
}

test("online first with a chip, then by play time; a leave sorts again, live", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, [
    { name: "carol", hours: 2 },
    { name: "bob", hours: 5 },
  ]);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");

  // Stopped: the same list, no chips.
  await expect(panel(page).getByRole("heading", { name: "Players", exact: true })).toBeVisible();
  await expect(rows(page)).toHaveCount(2, live);
  await expect(rows(page).nth(0)).toContainText("bob");
  await expect(rows(page).nth(0)).toContainText("5 h 0 min");
  await expect(rows(page).nth(0)).toContainText("Last seen");
  await expect(panel(page).locator(".badge--online")).toHaveCount(0);
  await expect(panel(page).locator("caption")).toHaveText("Players: 2 in this save");
  await checkPage(page);

  await start(page);
  await watchAnnouncer(page);

  await fakeGame!.call("/join", { name: container, player: "carol" });
  await expect(rows(page).nth(0)).toContainText("carol", live);
  await expect(rows(page).nth(0).locator(".badge--online")).toHaveText("Online");
  // The session and the save's total play time, and a caption with both counts.
  await expect(rows(page).nth(0)).toContainText(/2 h 0 min total/);
  await expect(rows(page).nth(0).locator("td.num")).toHaveText(/^(less than 1 min|\d+ min)$/);
  await expect(panel(page).locator("caption")).toHaveText("Players: 1 online, 2 in this save");
  // The column heading covers both meanings, and an online name is never translated.
  await expect(panel(page).getByRole("columnheader").nth(1)).toHaveText("Time online or played");
  await expect(rows(page).nth(0).locator("summary [translate=no]")).toHaveText("carol");
  // The chip is beside the name, inside the actions button, before the actions open.
  await expect(rows(page).nth(0).locator("summary .badge--online")).toHaveText("Online");
  await expect(rows(page).nth(1)).toContainText("bob");
  await expect(rows(page).nth(1).locator(".badge--online")).toHaveCount(0);
  await expect.poll(() => said(page), live).toContain("carol joined.");
  await checkPage(page);

  await fakeGame!.call("/leave", { name: container, player: "carol" });
  await expect(panel(page).locator(".badge--online")).toHaveCount(0, live);
  await expect(rows(page).nth(0)).toContainText("bob");
  await expect(rows(page).nth(1)).toContainText("carol");
  await expect.poll(() => said(page), live).toContain("carol left.");
  // One sentence per change, not one per row that moved.
  expect((await said(page)).filter((s) => s.includes("carol"))).toEqual(["carol joined.", "carol left."]);
  await checkPage(page);
});

// SPEC 8.1, 16.3: a player who joins between the Start reply and the opening of the stream the
// new <main> opens is read out by that stream's first send, which compares with who the page
// listed, not with nothing.
test("a join before the new stream opens after an in-place Start is read out", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, [
    { name: "carol", hours: 2 },
    { name: "bob", hours: 5 },
  ]);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(rows(page)).toHaveCount(2, live);
  await watchAnnouncer(page);

  // The stream the Start reply opens waits until carol has joined.
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(/\/worlds\/base\/events(\?.*)?$/, async (route) => {
    await held;
    await route.continue();
  });
  await inPlace(page, () => page.getByRole("button", { name: "Start server" }).click(), "Start server");
  await expect(panel(page).locator(".badge--online")).toHaveCount(0);
  await fakeGame!.call("/join", { name: container, player: "carol" });
  // Foreman sees her online before the held stream opens.
  await expect
    .poll(async () => {
      const body = await (await page.request.get("/")).text();
      return body.includes("badge--online");
    }, live)
    .toBe(true);
  release();

  await expect(rows(page).nth(0).locator(".badge--online")).toHaveText("Online", live);
  await expect.poll(async () => (await said(page)).some((s) => s.includes("carol joined.")), live).toBe(true);
  expect((await said(page)).filter((s) => s.includes("carol"))).toHaveLength(1);
  await checkPage(page);
});

test("a save with no players shows the empty state", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, []);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(panel(page).getByText("No one has played this world yet.")).toBeVisible(live);
  await expect(rows(page)).toHaveCount(0);
  await checkPage(page);
});

test("more than ten players link to the full list", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, Array.from({ length: 12 }, (_, i) => ({ name: `p${String(i).padStart(2, "0")}`, hours: i + 1 })));
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(rows(page)).toHaveCount(10, live);
  await expect(rows(page).nth(0)).toContainText("p11");
  const all = panel(page).getByRole("link", { name: "All 12 players" });
  await expect(all).toHaveAttribute("href", "/worlds/base#save-players");
  await checkPage(page);
});

// A row that keeps no actions when its player leaves (here, both lists the offline row needs
// cannot be read) sends focus to the panel heading (DESIGN 8.12).
test("when a player leaves and their row keeps no actions, focus goes to the panel heading and their row stays", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, [{ name: "carol", hours: 2 }]);
  const config = join(foreman.dataDir, "worlds", "base", "config");
  mkdirSync(config, { recursive: true });
  writeFileSync(join(config, "server-adminlist.json"), "{not json");
  writeFileSync(join(config, "server-banlist.json"), "{not json");
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
  await fakeGame!.call("/join", { name: container, player: "carol" });
  await expect(rows(page).nth(0).locator(".badge--online")).toHaveText("Online", live);
  await page.locator("#ps-carol").click();
  await page.getByRole("link", { name: "Kick carol" }).focus();

  await fakeGame!.call("/leave", { name: container, player: "carol" });
  await expect(panel(page).locator(".badge--online")).toHaveCount(0, live);
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).nth(0)).toContainText("carol");
  await expect(page.locator("#pd-carol")).toHaveCount(0);
  await expect(page.locator("#players-heading")).toBeFocused();
  await checkPage(page);
});

// SPEC 8.2, 8.3, 8.14: a player who is not online can be made admin, banned and unbanned from
// their row. With no game running, Foreman writes the world's lists after a settings snapshot.
test("a player who is not online is made admin, banned and unbanned from their row while stopped", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, [{ name: "bob", hours: 5 }]);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  const config = join(foreman.dataDir, "worlds", "base", "config");
  const list = (file: string) => {
    try {
      return readFileSync(join(config, file), "utf8");
    } catch {
      return "";
    }
  };

  await expect(rows(page)).toHaveCount(1, live);
  await page.locator("#ps-bob").click();
  // Kick needs the player in the game, so it is not offered.
  await expect(rows(page).nth(0).locator(".actions").locator("a, button")).toHaveText(["Make admin bob", "Ban bob"]);
  await checkPage(page);

  await page.getByRole("button", { name: "Make admin bob" }).click();
  await expect(page.locator("#toasts .toast")).toContainText("bob is now an admin of Base.");
  await expect(rows(page).nth(0).locator("summary .badge")).toHaveText("Admin");
  expect(list("server-adminlist.json")).toContain('"bob"');

  // The row stays open after its own change (DESIGN 8.12).
  await expect(page.locator("#pd-bob")).toHaveAttribute("open", "");
  await page.getByRole("link", { name: "Ban bob" }).click();
  await expect(page.locator(".confirm")).toContainText("Take a snapshot of the world's settings first.");
  await checkPage(page);
  await page.getByLabel("Reason").fill("griefing");
  await page.getByRole("button", { name: "Ban bob" }).click();
  await expect(page).toHaveURL("/");
  await expect(rows(page).nth(0).locator("summary")).toContainText("Banned");
  expect(list("server-banlist.json")).toContain("griefing");

  // The ban's Done message offers Unban too; the row's own button does the same.
  await page.locator("#ps-bob").click();
  await rows(page).nth(0).getByRole("button", { name: "Unban bob" }).click();
  await expect(rows(page).nth(0).locator("summary")).not.toContainText("Banned");
  expect(list("server-banlist.json")).not.toContain("bob");
  await checkPage(page);
});

// DESIGN 6, "Controls stay put": when its player leaves, Ban does not slide into Kick's place.
// The offline row keeps Kick's place, at the same spot and size, with Ban right after it, at the
// same spot too: the summary's words, which differ, do not set where the buttons wrap.
test("Ban stays after Kick's place when its player leaves", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman, {});
  writeRecord(foreman, [{ name: "carol", hours: 2 }]);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
  await fakeGame!.call("/join", { name: container, player: "carol" });
  await expect(rows(page).nth(0).locator(".badge--online")).toHaveText("Online", live);
  await page.locator("#ps-carol").click();
  // Each action's place, left offset and width from the row, in order.
  const places = () =>
    page.locator("#pd-carol > .actions > a, #pd-carol > .actions > span, #pd-carol > .actions > form > button").evaluateAll((els) => {
      const row = document.getElementById("pd-carol")!.getBoundingClientRect();
      return els.map((e) => {
        const r = e.getBoundingClientRect();
        return { text: e.textContent!.trim(), x: Math.round(r.x - row.x), width: Math.round(r.width) };
      });
    });
  const online = await places();
  expect(online.map((p) => p.text)).toEqual(["Make admin carol", "Kick carol", "Ban carol"]);

  await fakeGame!.call("/leave", { name: container, player: "carol" });
  await expect(panel(page).locator(".badge--online")).toHaveCount(0, live);
  if ((await page.locator("#pd-carol").getAttribute("open")) === null) await page.locator("#ps-carol").click();
  await expect(page.locator("#pa-ban-carol")).toBeVisible();
  const offline = await places();
  expect(offline.map((p) => p.text)).toEqual(["Make admin carol", "Kick", "Ban carol"]);
  // Every button keeps its spot and size, Ban included, whatever the summary's words.
  expect(offline.map(({ x, width }) => ({ x, width }))).toEqual(online.map(({ x, width }) => ({ x, width })));
  await expect(page.locator("#pd-carol .button-slot")).toHaveAttribute("aria-hidden", "true");
  await checkPage(page);
});

// Decision 2026-11-29: a list made for an older save still shows on the Server page, with a short
// note of the moment it is true for; while a read of the newer save runs, the list stays and says so.
test.describe("a list from an older save", () => {
  const asOf = "2026-11-22T09:15:00Z";

  test("shows with an As of note", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await createAdmin(page);
    seedWorld(foreman, {});
    await fakeGame!.call("/image", { ref: image21, on: true });
    await page.goto("/");
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(page.locator("main h1 .state")).toHaveText("Running", live);
    // The game runs, so no read starts by itself and the stale list stays as it is.
    writeRecord(foreman, [{ name: "bob", hours: 5 }, { name: "carol", hours: 2 }], asOf);
    await page.reload();
    await expect(rows(page)).toHaveCount(2, live);
    await expect(rows(page).nth(0)).toContainText("bob");
    const note = panel(page).locator("#server-players-stale");
    await expect(note).toContainText(/^As of .+, from an older save\.$/);
    await expect(note.locator("time")).toHaveAttribute("datetime", asOf);
    await expect(page.locator("main").getByRole("link", { name: /2 players in this save/i })).toBeVisible();
    await checkPage(page);
  });

  test("a read keeps the list and says it is reading", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await createAdmin(page);
    seedWorld(foreman, {});
    writeRecord(foreman, [{ name: "bob", hours: 5 }], asOf);
    await fakeGame!.call("/image", { ref: image21, on: true });
    // The stopped world's view reads the newer save by itself; the read hangs, so it stays reading.
    await fakeGame!.call("/preview-mode", { mode: "hang" });
    await page.goto("/");
    await expect(panel(page).locator("#server-players-reading")).toHaveText("Reading the newest save. Until it is done, these are the last figures read.", live);
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page).nth(0)).toContainText("bob");
    await expect(panel(page).locator("#server-players-stale")).toHaveCount(0);
    await checkPage(page);
  });

  // The older-save note and the reading note share one slot of one height, so the "all players"
  // link under them does not move when one gives way to the other, and the note that the list may
  // be a little off stays while the read runs.
  test("a read that starts moves nothing, and the inexact note stays", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await createAdmin(page);
    seedWorld(foreman, {});
    await fakeGame!.call("/image", { ref: image21, on: true });
    await page.goto("/");
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(page.locator("main h1 .state")).toHaveText("Running", live);
    // Eleven players, so the card lists ten and links to all of them. The game runs, so no read
    // starts by itself; the admin's click on the Overview page starts one.
    const players = Array.from({ length: 11 }, (_, i) => ({ name: `p${String(i).padStart(2, "0")}`, hours: 11 - i }));
    writeRecord(foreman, players, asOf, true);
    await page.reload();
    const link = page.locator("#act-all-players");
    const inexact = panel(page).getByText(/a little off/i);
    await expect(link).toBeVisible(live);
    await expect(panel(page).locator("#server-players-stale")).toBeVisible();
    await expect(inexact).toBeVisible();
    const box = () => link.evaluate((e) => {
      const b = e.getBoundingClientRect();
      return [b.x + window.scrollX, b.y + window.scrollY, b.width, b.height].map((n) => Math.round(n));
    });
    const before = await box();

    await fakeGame!.call("/preview-mode", { mode: "hang" });
    const overview = await page.context().newPage();
    await overview.goto("/worlds/base");
    await overview.getByRole("button", { name: /read again/i }).click();
    await expect(panel(page).locator("#server-players-reading")).toBeVisible(live);
    await expect(panel(page).locator("#server-players-stale")).toHaveCount(0);
    await expect(inexact).toBeVisible();
    expect(await box()).toEqual(before);
    await overview.close();
    await checkPage(page);
  });
});
