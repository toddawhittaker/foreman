import { test, expect, checkPage, pickLanguage, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { mkdirSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// Taking a snapshot asks Docker whether the game is running first
// (SPEC 6.10), so these tests use the fake game as Docker.
test.use({ fakeGameOn: true });

const admin = "admin";
const password = "correct horse battery";

async function createAdmin(page: Page) {
  await page.goto("/setup");
  await page.getByLabel("Username").fill(admin);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Confirm password").fill(password);
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page).toHaveURL("/");
  await page.goto("/worlds");
}

// Worlds are folders a person can make by hand (SPEC 5.1), so the list is
// tested from folders written directly, not through Foreman.
function seedWorld(f: Foreman, id: string, meta: Record<string, unknown>, saveTime?: Date) {
  const dir = join(f.dataDir, "worlds", id);
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(join(dir, "world.json"), JSON.stringify({ format_version: 1, created_at: "2026-11-01T10:00:00Z", ...meta }));
  if (saveTime) {
    const save = join(dir, "saves", "base.zip");
    writeFileSync(save, Buffer.alloc(2_100_000));
    utimesSync(save, saveTime, saveTime);
  }
}

function setActive(f: Foreman, id: string) {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    db.prepare("INSERT INTO active_worlds (world_id, since) VALUES (?, ?)").run(id, 0);
  } finally {
    db.close();
  }
}

// DESIGN 6: "/" is the Server page; the world list stays at /worlds.
test("/ is the Server page and the world list is at /worlds", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/");
  await expect(page).toHaveURL("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Server");
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Worlds" }).click();
  await expect(page).toHaveURL("/worlds");
});

// Generate and Import sit by the heading as buttons; Favorites is one of the
// Worlds area's own pages, in the same column as every area's pages, and
// works without script (SPEC 5.12, DESIGN 6).
test("the Worlds page has a Favorites link that opens the favorites list", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  const actions = page.locator("header .pagehead__actions");
  const buttons = actions.locator("a.button");
  await expect(buttons.nth(0)).toHaveText("Generate a world");
  await expect(buttons.nth(1)).toHaveText("Import a world");
  const area = page.getByRole("navigation", { name: "Worlds pages" });
  await expect(area.getByRole("link", { name: "All worlds" })).toHaveAttribute("aria-current", "page");
  const favorites = area.getByRole("link", { name: "Favorites", exact: true });
  expect((await favorites.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await favorites.click();
  await expect(page).toHaveURL("/favorites");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Favorites");
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 320, height: 700 }, javaScriptEnabled: false });
  test("the Favorites button is reachable without script and fits 320 px", { tag: "@looks" }, async ({ page }) => {
    await createAdmin(page);
    const favorites = page.getByRole("link", { name: "Favorites", exact: true });
    await expect(favorites).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await favorites.click();
    await expect(page).toHaveURL("/favorites");
  });
});

// German runs long: at 320 px and 200% text the three buttons wrap and the
// Favorites button stays whole, inside the page, with a full-size target.
test.describe("in German at large text on a phone", () => {
  test.use({ viewport: { width: 320, height: 700 } });
  test("the Favorites button fits", { tag: "@looks" }, async ({ page }) => {
    await createAdmin(page);
    await pickLanguage(page, "de");
    await page.addStyleTag({ content: "html { font-size: 200% }" });
    const favorites = page.getByRole("link", { name: "Favoriten", exact: true });
    await expect(favorites).toBeVisible();
    const box = (await favorites.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(320 + 0.5);
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await checkPage(page);
  });
});

test("empty world list names the next step", async ({ page }) => {
  await createAdmin(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Worlds");
  await expect(page.getByText(/No worlds yet\. Import a folder of saves/)).toBeVisible();
  await checkPage(page);
});

// SPEC 5.4: name, game version, Space Age, last played, disk use, and which is active.
test("world list shows each world, the active one first", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman, "alpha", { name: "Alpha", game_version: "1.1.110", space_age: false });
  seedWorld(foreman, "zeta-base", { name: "Zeta base", game_version: "2.0.72", space_age: true }, new Date("2026-11-03T14:25:00Z"));
  seedWorld(foreman, "future", { name: "Future", game_version: "3.0.0", space_age: false, format_version: 9 });
  mkdirSync(join(foreman.dataDir, "worlds", ".staging-half-made"), { recursive: true });
  setActive(foreman, "zeta-base");

  await page.goto("/worlds");
  const items = page.locator("ul.worlds > li");
  await expect(items).toHaveCount(3);

  const first = items.nth(0);
  await expect(first.getByRole("heading")).toHaveText("Zeta base Active Stopped");
  await expect(first.locator(".badge--active")).toHaveText("Active");
  await expect(first).toContainText("2.0.72");
  await expect(first.locator("dd").nth(1)).toHaveText("On");
  await expect(first.locator("time")).toHaveAttribute("datetime", "2026-11-03T14:25:00Z");
  await expect(first.locator("time")).toHaveText(/Nov 3.*\((.+ ago|last (week|month|year))\)$/);
  await expect(first).toContainText("2.1 MB");

  await expect(items.nth(1).getByRole("heading")).toHaveText("Alpha");
  await expect(items.nth(1)).toContainText("Never");
  await expect(items.nth(2)).toContainText("A newer version of Foreman wrote this world");
  await expect(page.locator(".badge--active")).toHaveCount(1);
  await expect(page.getByText("No worlds yet")).toHaveCount(0);
  await checkPage(page);
});

// SPEC 5.2, 5.8: the display name changes, the id does not, and two
// worlds may not share a name ignoring case.
test("renames a world and refuses a duplicate name", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman, "base", { name: "Base", game_version: "2.0.72", space_age: false });
  seedWorld(foreman, "other", { name: "Other", game_version: "2.0.72", space_age: false });

  await page.goto("/worlds");
  await page.getByRole("link", { name: "Base", exact: true }).click();
  await expect(page).toHaveURL("/worlds/base");
  await expect(page.getByRole("link", { name: "Saves" })).toHaveAttribute("href", "/worlds/base/saves");
  await expect(page.getByRole("navigation", { name: "World pages" }).getByRole("link", { name: "Snapshots" })).toHaveAttribute("href", "/worlds/base/snapshots");
  await checkPage(page);

  await page.getByLabel("Name", { exact: true }).fill("OTHER");
  await page.getByRole("button", { name: "Rename world" }).click();
  await expect(page.locator("#error-summary")).toContainText("Another world already has this name");
  await expect(page.getByLabel("Name", { exact: true })).toHaveAttribute("aria-invalid", "true");
  await checkPage(page);

  await page.getByLabel("Name", { exact: true }).fill("Main base");
  await page.getByRole("button", { name: "Rename world" }).click();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Main base");
  await expect(page.locator("#toasts .toast--success p")).toHaveText("Done: Renamed to Main base.");
});

test("a world a newer Foreman wrote cannot be renamed", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman, "future", { name: "Future", game_version: "3.0.0", space_age: false, format_version: 9 });
  await page.goto("/worlds/future");
  await expect(page.getByText("A newer version of Foreman wrote this world")).toBeVisible();
  await expect(page.getByRole("button", { name: "Rename world" })).toHaveCount(0);
  await checkPage(page);
});

// DESIGN 6, "The 320 px rules": a long name wraps; checkPage fails on sideways scroll at 320 px.
test("a very long world name wraps on the list and the world page", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  const long = "Family-base-".repeat(8) + "x".repeat(40);
  seedWorld(foreman, "long", { name: long, game_version: "2.0.72", space_age: true });
  await page.goto("/worlds");
  await expect(page.getByRole("link", { name: long, exact: true })).toBeVisible();
  await checkPage(page);
  await page.goto("/worlds/long");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(long);
  await checkPage(page);
});

// DESIGN 6, Shell: the Worlds tab is the current page on the list and marks
// the section on every other page about worlds. The current tab is
// underlined in the selected colour and a hovered tab brightens its text, at
// every width: the main tabs are one row in the top bar.
test("the Worlds tab marks the current page and the section", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman, "alpha", { name: "Alpha", game_version: "2.0.72", space_age: false });
  const tab = page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Worlds" });
  await page.goto("/worlds/alpha/snapshots");
  await page.getByRole("button", { name: "Take snapshot" }).click();
  const restore = await page.getByRole("link", { name: /^Restore/ }).getAttribute("href");
  await page.goto("/worlds");
  await expect(tab).toHaveAttribute("aria-current", "page");
  for (const path of ["/worlds/alpha", "/import", "/worlds/alpha/saves", "/worlds/alpha/snapshots",
    restore!, "/worlds/alpha/delete", "/deleted"]) {
    await page.goto(path);
    await expect(tab, path).toHaveAttribute("aria-current", "true");
  }
  const look = () => tab.evaluate((el) => {
    const s = getComputedStyle(el);
    // The underline is the tab's 3 px foot strip; what hover changes is the tab's text.
    return { line: getComputedStyle(el, "::after").backgroundColor, hovered: s.color };
  });
  // Read inside the bar, which keeps its own colour scheme in either theme.
  const selected = await tab.evaluate((el) => {
    const probe = document.createElement("span");
    probe.style.color = "var(--color-selected)";
    el.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  });
  const current = await look();
  expect(current.line).toBe(selected);
  await tab.evaluate((el) => el.removeAttribute("aria-current"));
  // The strip's colour eases, so it is read once it has settled.
  await expect.poll(async () => (await look()).line).not.toBe(selected);
  const idle = await look();
  await tab.hover();
  await expect.poll(async () => (await look()).hovered).not.toBe(idle.hovered);
  const hover = await look();
  expect(hover.line).not.toBe(selected);
  // Forced colours drop backgrounds, so there the underline is a Highlight border.
  await page.goto("/worlds");
  await page.emulateMedia({ forcedColors: "active" });
  const forced = await tab.evaluate((el) => {
    const a = getComputedStyle(el, "::after");
    return { width: a.borderBottomWidth, style: a.borderBottomStyle };
  });
  expect(forced).toEqual({ width: "3px", style: "solid" });
  await page.emulateMedia({ forcedColors: "none" });
});

// SPEC 5.4, 6.6: each world in the list says, in its Disk use, what its snapshots add, and
// that is the figure on the world's own Snapshots page.
test("the list shows what each world's snapshots add", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman, "alpha", { name: "Alpha", game_version: "2.0.72", space_age: false }, new Date("2026-11-03T14:25:00Z"));
  seedWorld(foreman, "beta", { name: "Beta", game_version: "2.0.72", space_age: false });
  await page.goto("/worlds/alpha/snapshots");
  await page.getByRole("button", { name: "Take snapshot" }).click();
  await expect(page.locator("#toasts").getByText("Done: Foreman took the snapshot")).toBeVisible();
  // The world moves on, so the snapshot alone holds the old save.
  rmSync(join(foreman.dataDir, "worlds", "alpha", "saves", "base.zip"));
  await page.reload();
  const added = (await page.locator("dl.facts div").filter({ hasText: "Snapshots add" }).locator("dd").textContent())!;
  expect(added).not.toBe("0 B");

  await page.goto("/worlds");
  const fact = (name: string) =>
    page.locator("ul.worlds > li").filter({ has: page.getByRole("heading", { name }) }).locator("div").filter({ hasText: /^Disk use/ }).locator("dd");
  await expect(fact("Alpha")).toHaveText(new RegExp(`snapshots add ${added}$`));
  await expect(fact("Beta")).toHaveText(/snapshots add 0 B$/);
  await checkPage(page);
});
