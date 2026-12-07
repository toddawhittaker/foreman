import { test, expect, checkPage, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { existsSync, mkdirSync, readFileSync, readdirSync, statSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// Restores ask Docker whether the game is running first (SPEC 6.5), so
// these tests use the fake game as Docker.
test.use({ fakeGameOn: true });

const password = "correct horse battery";

async function createAdmin(page: Page) {
  await page.goto("/setup");
  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Confirm password").fill(password);
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page).toHaveURL("/");
  await page.goto("/worlds");
}

const savedAt = new Date("2026-11-03T14:25:00.123Z");

// A world is a folder a person can make by hand (SPEC 5.1).
function seedWorld(f: Foreman, id: string, name: string): string {
  const dir = join(f.dataDir, "worlds", id);
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(join(dir, "world.json"), JSON.stringify({ format_version: 1, name, game_version: "2.0.72", space_age: true, created_at: "2026-11-01T10:00:00Z" }));
  const save = join(dir, "saves", "base.zip");
  writeFileSync(save, `the save of ${name}`);
  utimesSync(save, savedAt, savedAt);
  return dir;
}

function setActive(f: Foreman, id: string) {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    db.prepare("INSERT INTO active_worlds (world_id, since) VALUES (?, ?)").run(id, 0);
  } finally {
    db.close();
  }
}

// Two worlds, the first active, so the second can be deleted.
function seedPair(f: Foreman): string {
  seedWorld(f, "base", "Base");
  setActive(f, "base");
  return seedWorld(f, "family-base", "Family base");
}

// The snapshot folder an older snapshot leaves, for a delete to remove.
function seedSnapshot(f: Foreman, id: string, name: string, label: string) {
  const dir = join(f.dataDir, "snapshots", id, name);
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, "snapshot.json"), JSON.stringify({ label, reason: "manual", taken_at: "2026-11-01T10:00:00Z", taken_by: "admin", files: [] }));
}

test("delete with a final snapshot, then restore the world", async ({ page, foreman }) => {
  await createAdmin(page);
  const dir = seedPair(foreman);

  await page.goto("/worlds/family-base");
  // The button only leads to the confirmation, so it is grey; the
  // confirmation's own button is the red one.
  const open = page.getByRole("link", { name: "Delete world" });
  await expect(open).toHaveClass(/button/);
  await expect(open).not.toHaveClass(/button--danger/);
  await open.click();
  await expect(page).toHaveURL("/worlds/family-base/delete");
  await expect(page.getByRole("link", { name: /^Back to/ })).toHaveCount(0);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText('Delete the world "Family base"?');
  await expect(page.getByRole("heading")).toHaveCount(1);
  // The final snapshot is a step of every delete, never a choice (SPEC 5.10).
  await expect(page.locator(".confirm li").first()).toHaveText(/^Take a final snapshot, labeled "Before delete"/);
  await expect(page.locator("main input[type=checkbox]")).toHaveCount(0);
  await expect(page.locator(".confirm")).toContainText("The final snapshot stays under Deleted worlds for 30 days");
  await expect(page.locator(".confirm input[type=checkbox]")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Delete world" })).toHaveClass(/button--danger/);
  await expect(page.getByRole("link", { name: "Cancel, keep the world" })).toHaveAttribute("href", "/worlds/family-base");
  await checkPage(page);

  await page.getByLabel("Type the world's name to confirm").fill("Family base");
  await page.getByRole("button", { name: "Delete world" }).click();

  await expect(page).toHaveURL(/\/worlds(\?deleted=family-base)?$/);
  const done = page.locator("#toasts .toast--success");
  await expect(done.locator("p")).toHaveText("Done: Deleted Family base. Its final snapshot is under Deleted worlds for 30 days.");
  expect(existsSync(dir)).toBe(false);
  // The world list no longer shows it.
  await expect(page.getByRole("link", { name: "Family base" })).toHaveCount(0);
  await checkPage(page);
  await page.locator(".subnav").getByRole("link", { name: "Deleted worlds" }).click();
  await expect(page).toHaveURL("/deleted");
  await expect(page.getByRole("link", { name: /^Back to/ })).toHaveCount(0);
  const rows = page.locator("tbody tr");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText("Before delete");
  await expect(rows.first().locator("td").nth(1).locator("time")).toHaveText(/\d{1,2}:\d{2}.*\((now|\d+ seconds? ago)\)$/);
  // Three columns, the reason above the label (DESIGN 8.3).
  await expect(page.locator("thead th")).toHaveText(["Snapshot", "Taken", "Size"]);
  // The reason is not repeated above a label that says the same.
  await expect(rows.first().locator("td").first()).toHaveText(/^Before delete\s*Restore/);
  // The world says when it goes for good: 30 days on, as a date (SPEC 5.10, 17.11).
  const purge = page.locator("section.panel p", { hasText: "Removed for good on" }).locator("time[data-day]");
  await expect(purge).toHaveText(/^[A-Z][a-z]{2} \d{1,2}, \d{4}$/);
  const at = Date.parse((await purge.getAttribute("datetime"))!);
  expect(Math.abs(at - (Date.now() + 30 * 24 * 3600 * 1000))).toBeLessThan(10 * 60 * 1000);
  await expect(page.getByText(/removed for good and leaves this list/)).toBeVisible();
  await checkPage(page);

  await page.getByRole("link", { name: /^Restore/ }).click();
  await expect(page.getByRole("heading", { name: /Restore the snapshot "Before delete"/ })).toBeVisible();
  // A deleted world is recreated; no "Before restore" snapshot is promised.
  await expect(page.getByText(/Foreman will recreate this world from the snapshot/)).toBeVisible();
  await expect(page.locator(".confirm")).not.toContainText("Before restore");
  await expect(page.getByRole("link", { name: /^Back to/ })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Cancel, keep the world as it is" })).toBeVisible();
  await checkPage(page);
  await expect(page.getByRole("link", { name: "Cancel, keep the world as it is" })).toHaveAttribute("href", "/deleted");
  await page.getByRole("button", { name: "Restore snapshot" }).click();

  // Back where it began, with the way onward in the toast (decisions 3, 4).
  await expect(page).toHaveURL(/\/deleted(\?.*)?$/);
  const toast = page.locator("#toasts .toast--success");
  await expect(toast.locator("p")).toHaveText('Done: Family base is restored from the snapshot "Before delete". Open Family base');
  await expect(toast.getByRole("link", { name: "Open Family base" })).toHaveAttribute("href", "/worlds/family-base");
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  await checkPage(page);
  const save = join(dir, "saves", "base.zip");
  expect(readFileSync(save, "utf8")).toBe("the save of Family base");
  expect(statSync(save).mtime.getTime()).toBe(savedAt.getTime());
  // The snapshot it came from is kept, and no "Before restore" was taken.
  await toast.getByRole("link", { name: "Open Family base" }).click();
  await expect(page).toHaveURL("/worlds/family-base");
  await page.goto("/worlds/family-base/snapshots");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await checkPage(page);

  // Restoring did not displace the active world.
  await page.goto("/worlds");
  await expect(page.getByRole("link", { name: "Family base", exact: true })).toBeVisible();
  await expect(page.locator("li", { hasText: "Base" }).first().locator(".badge--active")).toBeVisible();
  await page.goto("/deleted");
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  await checkPage(page);
});

// DESIGN 7.1: say why, instead of offering an action that will be refused.
test("a world that cannot be deleted says why instead of offering the button", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  const future = seedWorld(foreman, "future", "Future");
  writeFileSync(join(future, "world.json"), JSON.stringify({ format_version: 9, name: "Future" }));
  const broken = seedWorld(foreman, "broken", "Broken");
  writeFileSync(join(broken, "world.json"), "not json");

  const cases: [string, RegExp][] = [
    ["base", /This is the active world\. Switch to another world before deleting it\./],
    ["future", /This world is from a newer Foreman, so this version will not delete it\./],
    ["broken", /Because its world\.json cannot be read, Foreman will not delete this world\./],
  ];
  for (const [id, reason] of cases) {
    await page.goto(`/worlds/${id}`);
    const panel = page.locator("section", { has: page.getByRole("heading", { name: "Delete world", exact: true }) });
    await expect(panel.getByText(reason)).toBeVisible();
    await expect(page.getByRole("link", { name: "Delete world" })).toHaveCount(0);
    await checkPage(page);

    // The confirmation page says the same, with no form.
    await page.goto(`/worlds/${id}/delete`);
    await expect(page.getByText(reason)).toBeVisible();
    await expect(page.getByRole("button", { name: "Delete world" })).toHaveCount(0);
    await expect(page.getByLabel("Type the world's name to confirm")).toHaveCount(0);
    await checkPage(page);
  }
});

// SPEC 5.10: the final snapshot is the only one a delete keeps.
test("a delete keeps only the final snapshot", async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  seedSnapshot(foreman, "family-base", "20261101T100000Z", "Older one");
  await page.goto("/worlds/family-base/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Family base");
  await page.getByRole("button", { name: "Delete world" }).click();
  await expect(page).toHaveURL(/\/worlds(\?deleted=family-base)?$/);

  const left = readdirSync(join(foreman.dataDir, "snapshots", "family-base")).filter((n) => /^\d{8}T\d{6}Z/.test(n));
  expect(left).toHaveLength(1);
  expect(JSON.parse(readFileSync(join(foreman.dataDir, "snapshots", "family-base", left[0], "snapshot.json"), "utf8")).reason).toBe("before-delete");
  await page.goto("/deleted");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(page.getByText("Older one")).toHaveCount(0);
});

// SPEC 5.10: Delete for good asks for the name, removes every snapshot, and
// the world leaves the list with nothing about it left but its id's folder.
test("delete a deleted world for good", async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  await page.goto("/worlds/family-base/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Family base");
  await page.getByRole("button", { name: "Delete world" }).click();
  await expect(page).toHaveURL(/\/worlds(\?deleted=family-base)?$/);

  await page.goto("/deleted");
  // Red, at the end of the world's title row: it acts on the whole world (DESIGN 8.3).
  const open = page.getByRole("link", { name: "Delete for good Family base" });
  await expect(open).toHaveClass(/button--danger/);
  await open.click();
  await expect(page).toHaveURL("/deleted/family-base/delete");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText('Delete the world "Family base" for good?');
  const confirm = page.locator(".confirm");
  await expect(confirm).toContainText("Delete its 1 snapshot (");
  await expect(confirm).toContainText("snapshots/family-base");
  await expect(confirm).toContainText("You cannot undo this.");
  await expect(page.getByRole("link", { name: "Cancel, keep the snapshots" })).toHaveAttribute("href", "/deleted");
  await checkPage(page);

  await page.getByLabel("Type the world's name to confirm").fill("family base");
  await page.getByRole("button", { name: "Delete for good" }).click();
  await expect(page.locator("#confirm-name-error")).toHaveText("Error: Type Family base exactly, or cancel");
  await checkPage(page);

  await page.getByLabel("Type the world's name to confirm").fill("Family base");
  await page.getByRole("button", { name: "Delete for good" }).click();
  await expect(page).toHaveURL(/\/deleted(\?gone=family-base)?$/);
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: Deleted the world for good.");
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  expect(readdirSync(join(foreman.dataDir, "snapshots", "family-base"))).toEqual([]);
  await checkPage(page);
});

test("a wrong name is refused and the world stays", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  const dir = seedPair(foreman);

  await page.goto("/worlds/family-base/delete");
  await page.getByLabel("Type the world's name to confirm").fill("family base");
  await page.getByRole("button", { name: "Delete world" }).click();

  await expect(page.locator("#error-summary")).toContainText("Type Family base exactly, or cancel");
  await expect(page.locator("#confirm-name-error")).toHaveText("Error: Type Family base exactly, or cancel");
  await expect(page).toHaveTitle(/^Error: /);
  await expect(page.getByLabel("Type the world's name to confirm")).toHaveValue("family base");
  expect(existsSync(join(dir, "saves", "base.zip"))).toBe(true);
  await checkPage(page);

  await page.getByRole("link", { name: "Cancel, keep the world" }).click();
  expect(existsSync(join(dir, "saves", "base.zip"))).toBe(true);
});

// The page no longer offers the form for the active world (see the test
// above), so the refusal is checked with a request sent straight to the server.
test("a delete request for the active world is refused and changes nothing", async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);

  const res = await page.request.post("/worlds/base/delete", { form: { confirm_name: "Base" } });
  expect(res.status()).toBe(409);
  expect(await res.text()).toContain("the active world cannot be deleted");
  expect(existsSync(join(foreman.dataDir, "worlds", "base", "saves", "base.zip"))).toBe(true);
  expect(existsSync(join(foreman.dataDir, "snapshots", "base"))).toBe(false);
});

test("a deleted world's name taken by another world blocks the restore", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  await page.goto("/worlds/family-base/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Family base");
  await page.getByRole("button", { name: "Delete world" }).click();
  await expect(page).toHaveURL(/\/worlds(\?deleted=family-base)?$/);

  seedWorld(foreman, "newer", "family BASE");
  await page.goto("/deleted");
  await page.getByRole("link", { name: /^Restore/ }).click();
  await page.getByRole("button", { name: "Restore snapshot" }).click();
  await expect(page.locator("#toasts .toast--error")).toContainText("Another world now has this world's name");
  expect(existsSync(join(foreman.dataDir, "worlds", "family-base"))).toBe(false);
  await checkPage(page);
});

test("the world list links to the deleted worlds", async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  await page.goto("/worlds");
  await page.getByRole("link", { name: "Deleted worlds" }).click();
  await expect(page).toHaveURL("/deleted");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Deleted worlds");
  await checkPage(page);
});

// DESIGN 4 and 7.4: below 22.4rem (358 px) the Danger zone lies flat like the plate
// above it, no fill and 16 px under its top rule, and keeps its red rule;
// in forced colours the deletable one has a 4 px top border for its stripe.
test("below 360 px the Danger zone lies flat like its neighbours, and forced colours keep its marker", async ({ page, foreman }) => {
  await createAdmin(page);
  seedPair(foreman);
  const look = (sel: string) =>
    page.locator(sel).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { padding: cs.padding, background: cs.backgroundColor, top: cs.borderTopWidth, side: cs.borderLeftWidth, rule: cs.borderTopColor };
    });
  const viewport = page.viewportSize()!;
  for (const width of [320, 358]) {
    await page.setViewportSize({ width, height: viewport.height });
    for (const id of ["family-base", "base"]) {
      await page.goto(`/worlds/${id}`);
      const zone = await look("main > .danger-zone");
      const neighbour = await look(".world-manage");
      expect({ ...zone, rule: undefined }, `${width} ${id}`).toEqual({ ...neighbour, rule: undefined });
      expect(zone, `${width} ${id}`).toMatchObject({ padding: "16px 0px 0px", background: "rgba(0, 0, 0, 0)", top: "1px", side: "0px" });
      expect(zone.rule, `${width} ${id}: the red rule`).not.toBe(neighbour.rule);
    }
  }
  await page.setViewportSize(viewport);
  await page.emulateMedia({ forcedColors: "active" });
  await page.goto("/worlds/family-base");
  expect((await look("main > .danger-zone")).top, "deletable, forced colours").toBe("4px");
  await page.goto("/worlds/base");
  expect((await look("main > .danger-zone")).top, "blocked, forced colours").toBe("1px");
  await page.emulateMedia({ forcedColors: "none" });
});
