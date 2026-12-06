import { test, expect, checkPage, createAdmin, type Foreman } from "./foreman.js";
import type { Locator, Page } from "@playwright/test";
import { existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// Deleted worlds: the red Delete for good in each world's title row, and
// ticking worlds to restore them or delete them for good together
// (decisions 1-4, 2026-11-28; SPEC 5.10, DESIGN 8.3). Restores ask Docker
// whether the game is running first (SPEC 6.5), so these use the fake game.
test.use({ fakeGameOn: true });

function seedWorld(f: Foreman, id: string, name: string) {
  const dir = join(f.dataDir, "worlds", id);
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(join(dir, "world.json"), JSON.stringify({ format_version: 1, name, game_version: "2.0.72", space_age: true, created_at: "2026-11-01T10:00:00Z" }));
  writeFileSync(join(dir, "saves", "base.zip"), `the save of ${name}`);
}

// Base stays active; Alpha and Bravo are deleted through the app, so each
// has its "Before delete" snapshot.
async function seedDeleted(page: Page, f: Foreman) {
  await createAdmin(page);
  seedWorld(f, "base", "Base");
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    db.prepare("INSERT INTO active_worlds (world_id, since) VALUES (?, ?)").run("base", 0);
  } finally {
    db.close();
  }
  for (const [id, name] of [["alpha", "Alpha"], ["bravo", "Bravo"]]) {
    seedWorld(f, id, name);
    const res = await page.request.post(`/worlds/${id}/delete`, { form: { confirm_name: name } });
    expect(res.status(), `delete ${name}`).toBeLessThan(400);
  }
  await page.goto("/deleted");
}

const panel = (page: Page, name: string) => page.locator("section.deleted-world", { has: page.getByRole("heading", { name, exact: true }) });
const live = (f: Foreman, id: string) => existsSync(join(f.dataDir, "worlds", id));
const snapshotsOf = (f: Foreman, id: string) => readdirSync(join(f.dataDir, "snapshots", id)).filter((n) => /^\d{8}T\d{6}Z/.test(n));

// The boxes of every world panel, to show that ticking moves none of them.
const panelBoxes = (page: Page) =>
  page.locator("section.deleted-world").evaluateAll((els) => els.map((el) => {
    const r = el.getBoundingClientRect();
    return [r.x, r.y, r.width, r.height].map(Math.round);
  }));

for (const theme of ["light", "dark"] as const) {
  test(`Delete for good is red, at the end of the title row (${theme})`, { tag: "@looks" }, async ({ page, foreman }) => {
    await page.emulateMedia({ colorScheme: theme });
    await seedDeleted(page, foreman);
    const p = panel(page, "Alpha");
    const open = p.getByRole("link", { name: "Delete for good Alpha" });
    await expect(open).toHaveClass(/button--danger/);
    // The same red as the danger button on a confirmation.
    const colours = await open.evaluate((el) => {
      const probe = document.createElement("button");
      probe.className = "button button--danger";
      document.body.append(probe);
      const want = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return { got: getComputedStyle(el).backgroundColor, want };
    });
    expect(colours.got).toBe(colours.want);
    // It ends the row the name starts, above the snapshots.
    const [box, name, table, inner] = await Promise.all([
      open.boundingBox(), p.getByRole("heading", { name: "Alpha" }).boundingBox(), p.locator("table").boundingBox(),
      p.evaluate((el) => { const r = el.getBoundingClientRect(); return r.right - parseFloat(getComputedStyle(el).paddingRight); }),
    ]);
    expect(Math.abs(box!.y + box!.height / 2 - (name!.y + name!.height / 2))).toBeLessThan(4);
    expect(Math.abs(box!.x + box!.width - inner)).toBeLessThan(2);
    expect(box!.y + box!.height).toBeLessThan(table!.y);
    await expect(p.locator(".actions")).toHaveCount(0);
    await checkPage(page);
  });
}

// The line under a world's title row ("Removed for good on ...") is plain body
// text, not the faint help style a paragraph right after a section head gets
// (DESIGN 2, 8.3). A probe paragraph after the table, which no help rule
// reaches, is what plain body text looks like here.
for (const theme of ["light", "dark"] as const) {
  for (const width of [360, 1280]) {
    test(`the purge line is plain body text (${theme}, ${width} px)`, async ({ page, foreman }) => {
      await page.emulateMedia({ colorScheme: theme });
      await page.setViewportSize({ width, height: 800 });
      await seedDeleted(page, foreman);
      const line = panel(page, "Alpha").locator(".deleted-world__head + p");
      const looks = await line.evaluate((el) => {
        const probe = document.createElement("p");
        probe.textContent = el.textContent;
        el.closest("section")!.append(probe);
        const pick = (e: Element) => {
          const s = getComputedStyle(e);
          return { color: s.color, fontSize: s.fontSize, fontWeight: s.fontWeight, lineHeight: s.lineHeight, maxWidth: s.maxWidth, marginTop: s.marginTop, marginBottom: s.marginBottom };
        };
        const out = { line: pick(el), plain: pick(probe) };
        probe.remove();
        return out;
      });
      expect(looks.line).toEqual(looks.plain);
    });
  }
}

test("tick two worlds and restore them; back on Deleted worlds with a link to each", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  const bar = page.locator("[data-select-bar]");
  await expect(bar).toBeHidden();
  const before = await panelBoxes(page);
  // The box's label names the world.
  await page.getByRole("checkbox", { name: "Alpha", exact: true }).check();
  await expect(bar).toBeVisible();
  await expect(page.locator(".select-bar__count")).toHaveText("1");
  expect(await panelBoxes(page)).toEqual(before);
  // The whole 44 px label ticks, not only the box.
  const label = await panel(page, "Bravo").locator(".deleted-world__tick").boundingBox();
  await page.mouse.click(label!.x + 3, label!.y + 3);
  await expect(page.getByRole("checkbox", { name: "Bravo", exact: true })).toBeChecked();
  await expect(page.locator(".select-bar__count")).toHaveText("2");
  expect(await panelBoxes(page)).toEqual(before);
  await checkPage(page);

  await page.getByRole("button", { name: "Restore selected" }).click();
  await expect(page).toHaveURL("/deleted/restore/review");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Restore 2 deleted worlds?");
  const items = page.locator(".confirm > ul").first().locator("li");
  await expect(items).toHaveText([/^Alpha, from the snapshot "Before delete" taken /, /^Bravo, from the snapshot "Before delete" taken /]);
  await expect(page.getByRole("link", { name: "Cancel, keep them deleted" })).toHaveAttribute("href", "/deleted");
  await checkPage(page);
  await page.getByRole("button", { name: "Restore 2 worlds" }).click();

  await expect(page).toHaveURL(/\/deleted(\?.*)?$/);
  const toasts = page.locator("#toasts .toast--success");
  await expect(toasts.locator("p")).toHaveText([
    'Done: Alpha is restored from the snapshot "Before delete". Open Alpha',
    'Done: Bravo is restored from the snapshot "Before delete". Open Bravo',
  ]);
  await expect(toasts.getByRole("link", { name: "Open Bravo" })).toHaveAttribute("href", "/worlds/bravo");
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  expect(live(foreman, "alpha") && live(foreman, "bravo")).toBe(true);
  await checkPage(page);
  await toasts.getByRole("link", { name: "Open Alpha" }).click();
  await expect(page).toHaveURL("/worlds/alpha");
});

test("tick two worlds and delete them for good", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  await page.getByRole("checkbox", { name: "Alpha", exact: true }).check();
  await page.getByRole("checkbox", { name: "Bravo", exact: true }).check();
  await page.getByRole("button", { name: "Delete selected for good" }).click();
  await expect(page).toHaveURL("/deleted/delete/review");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 worlds for good?");
  const confirm = page.locator(".confirm");
  await expect(confirm.locator("ul").first().locator("li")).toHaveText([
    /^Alpha: its 1 snapshot \(.*\), in the folder snapshots\/alpha$/, /^Bravo: its 1 snapshot \(.*\), in the folder snapshots\/bravo$/]);
  await expect(confirm).toContainText("You cannot undo this. These worlds can no longer be restored.");
  await expect(page.getByRole("button", { name: "Delete for good" })).toHaveClass(/button--danger/);
  await checkPage(page);

  await page.getByLabel("Type the number of worlds to confirm").fill("3");
  await page.getByRole("button", { name: "Delete for good" }).click();
  await expect(page.locator("#confirm-count-error")).toHaveText("Error: Type 2 exactly, or cancel");
  expect(snapshotsOf(foreman, "alpha")).toHaveLength(1);
  await checkPage(page);

  await page.getByLabel("Type the number of worlds to confirm").fill("2");
  await page.getByRole("button", { name: "Delete for good" }).click();
  await expect(page).toHaveURL(/\/deleted(\?.*)?$/);
  await expect(page.locator("#toasts .toast--success p")).toHaveText("Done: Deleted 2 worlds for good.");
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  expect(snapshotsOf(foreman, "alpha")).toEqual([]);
  expect(snapshotsOf(foreman, "bravo")).toEqual([]);
  await checkPage(page);
});

test("one world that cannot be restored does not stop the other", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  // Alpha's snapshot loses its save, so its restore fails.
  const snap = join(foreman.dataDir, "snapshots", "alpha", snapshotsOf(foreman, "alpha")[0]);
  const zips = readdirSync(snap, { recursive: true, encoding: "utf8" }).filter((p) => p.endsWith(".zip"));
  expect(zips.length).toBeGreaterThan(0);
  for (const z of zips) rmSync(join(snap, z));

  await page.getByRole("checkbox", { name: "Alpha", exact: true }).check();
  await page.getByRole("checkbox", { name: "Bravo", exact: true }).check();
  await page.getByRole("button", { name: "Restore selected" }).click();
  await page.getByRole("button", { name: "Restore 2 worlds" }).click();

  await expect(page.locator("#toasts .toast--error")).toContainText("Alpha was not restored.");
  await expect(page.locator("#toasts .toast--success p")).toHaveText('Done: Bravo is restored from the snapshot "Before delete". Open Bravo');
  expect(live(foreman, "alpha")).toBe(false);
  expect(live(foreman, "bravo")).toBe(true);
  // Alpha is still listed, to try again or delete for good.
  await expect(panel(page, "Alpha")).toBeVisible();
  await expect(panel(page, "Bravo")).toHaveCount(0);
  await checkPage(page);
});

test("keyboard only: tick, reach the bar, confirm", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  await page.getByRole("checkbox", { name: "Alpha", exact: true }).focus();
  await page.keyboard.press("Space");
  // One Shift+Tab from the first box reaches the bar's last button.
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("button", { name: "Delete selected for good" })).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("button", { name: "Restore selected" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/deleted/restore/review");
  const submit = page.getByRole("button", { name: "Restore 1 world" });
  for (let i = 0; i < 40 && !(await submit.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press("Tab");
  await expect(submit).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.locator("#toasts .toast--success p")).toHaveText('Done: Alpha is restored from the snapshot "Before delete". Open Alpha');
  expect(live(foreman, "alpha")).toBe(true);
});

test("at phone width the title row and the bar fit", { tag: "@looks" }, async ({ page, foreman }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await seedDeleted(page, foreman);
  await page.getByRole("checkbox", { name: "Alpha", exact: true }).check();
  const bar = await page.locator("[data-select-bar]").boundingBox();
  expect(bar!.x).toBeGreaterThanOrEqual(0);
  expect(bar!.x + bar!.width).toBeLessThanOrEqual(320);
  const open = await panel(page, "Alpha").getByRole("link", { name: "Delete for good Alpha" }).boundingBox();
  expect(open!.x + open!.width).toBeLessThanOrEqual(320);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkPage(page);
});

// Select all (decision 2026-11-29): one box above the first panel ticks every
// world's box, shows mixed when some are ticked, and ticking moves nothing.
const selectAll = (page: Page) => page.getByRole("checkbox", { name: "Select all worlds", exact: true });
const pageBoxes = (page: Page) =>
  // On the page, not the window (ticking may scroll); the bar floats, so its room is shown by what lies below it.
  page.locator("main .select-all, main section.deleted-world").evaluateAll((els) => els.map((el) => {
    const r = el.getBoundingClientRect();
    return [r.x + scrollX, r.y + scrollY, r.width, r.height].map((n) => Math.round(n * 10) / 10);
  }));

// Shift+Tab from the first row box reaches the bar's last button (the nearest
// one going backwards), then its first, then Select all, which comes before
// the bar in the code. `direct` is false where a link to the world lies
// between the first box and the bar (the all-snapshots page).
async function expectTabOrder(page: Page, firstRowBox: Locator, name: string, direct = true) {
  const buttons = page.locator("[data-select-bar]").locator("button, a");
  await firstRowBox.focus();
  await page.keyboard.press("Shift+Tab");
  if (direct) await expect(buttons.last()).toBeFocused();
  let sawLast = false;
  let sawFirst = false;
  let reached = false;
  for (let i = 0; i < 6 && !reached; i++) {
    if (i > 0) await page.keyboard.press("Shift+Tab");
    if (await buttons.last().evaluate((el) => el === document.activeElement)) sawLast = true;
    if (await buttons.first().evaluate((el) => el === document.activeElement)) sawFirst = true;
    reached = await page.evaluate((n) => {
      const el = document.activeElement as HTMLInputElement | null;
      return !!el && el.type === "checkbox" && el.closest(".select-all")?.textContent?.trim() === n;
    }, name);
  }
  expect(sawLast).toBe(true);
  expect(sawFirst).toBe(true);
  expect(reached).toBe(true);
  expect(await selectAllBefore(page)).toBe(true);
}
const selectAllBefore = (page: Page) =>
  page.evaluate(() => !!(document.querySelector(".select-all")!.compareDocumentPosition(document.querySelector("[data-select-bar]")!) & Node.DOCUMENT_POSITION_FOLLOWING));

test("Select all ticks every world, shows mixed, and moves nothing", { tag: "@looks" }, async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  const all = selectAll(page);
  const bar = page.locator("[data-select-bar]");
  const count = page.locator(".select-bar__count");
  // The visible number is aria-hidden; the count is said through #announcer
  // after a change the user made, never on load (WCAG 4.1.3, DESIGN 7.5).
  const said = page.locator("#announcer");
  await expect(count).toHaveAttribute("aria-hidden", "true");
  await expect(said).toHaveText("");
  await expect(all).toBeVisible();
  await expect(all).not.toBeChecked();
  await expect(bar).toBeHidden();
  // It is a real 44 px target, and sits before the first panel.
  const label = await page.locator(".select-all").boundingBox();
  expect(label!.width).toBeGreaterThanOrEqual(24);
  expect(label!.height).toBeGreaterThanOrEqual(44);
  const first = await page.locator("section.deleted-world").first().boundingBox();
  expect(label!.y + label!.height).toBeLessThanOrEqual(first!.y);
  // Its box lines up with the worlds' boxes.
  const [mine, theirs] = await Promise.all([all.boundingBox(), page.getByRole("checkbox", { name: "Alpha", exact: true }).boundingBox()]);
  expect(Math.abs(mine!.x - theirs!.x)).toBeLessThan(1);
  const before = await pageBoxes(page);

  await all.check();
  await expect(bar).toBeVisible();
  await expect(count).toHaveText("2");
  await expect(said).toHaveText("2 worlds ticked");
  await expect(page.locator('input[name="world"]:checked')).toHaveCount(2);
  await expect(all).toHaveJSProperty("indeterminate", false);
  expect(await pageBoxes(page)).toEqual(before);
  await checkPage(page);

  // One unticked: mixed, and the count follows.
  await page.getByRole("checkbox", { name: "Bravo", exact: true }).uncheck();
  await expect(count).toHaveText("1");
  await expect(said).toHaveText("1 world ticked");
  await expect(all).not.toBeChecked();
  await expect(all).toHaveJSProperty("indeterminate", true);
  expect(await pageBoxes(page)).toEqual(before);
  await checkPage(page);

  // Ticking the last one by hand makes it whole again; unticking all hides the bar.
  await page.getByRole("checkbox", { name: "Bravo", exact: true }).check();
  await expect(all).toBeChecked();
  await all.uncheck();
  await expect(page.locator('input[name="world"]:checked')).toHaveCount(0);
  await expect(said).toHaveText("0 worlds ticked");
  await expect(bar).toBeHidden();
  await expect(all).toHaveJSProperty("indeterminate", false);
  expect(await pageBoxes(page)).toEqual(before);
});

for (const theme of ["light", "dark"] as const) {
  test(`Select all by keyboard: Space toggles it and the focus ring shows (${theme})`, { tag: "@looks" }, async ({ page, foreman }) => {
    await page.emulateMedia({ colorScheme: theme });
    await seedDeleted(page, foreman);
    const all = selectAll(page);
    await all.focus();
    await page.keyboard.press("Space");
    await expect(all).toBeChecked();
    await expect(page.locator('input[name="world"]:checked')).toHaveCount(2);
    expect(await all.evaluate((el) => el.matches(":focus-visible"))).toBe(true);
    const ring = await all.evaluate((el) => { const s = getComputedStyle(el); return [s.outlineStyle, parseFloat(s.outlineWidth)]; });
    expect(ring[0]).not.toBe("none");
    expect(ring[1]).toBeGreaterThan(0);
    await page.keyboard.press("Space");
    await expect(page.locator('input[name="world"]:checked')).toHaveCount(0);
  });

  test(`Shift+Tab from the first world reaches the bar, then Select all, with a focus ring (${theme})`, { tag: "@looks" }, async ({ page, foreman }) => {
    await page.emulateMedia({ colorScheme: theme });
    await seedDeleted(page, foreman);
    await page.getByRole("checkbox", { name: "Alpha", exact: true }).check();
    await expectTabOrder(page, page.getByRole("checkbox", { name: "Alpha", exact: true }), "Select all worlds");
    const ring = await selectAll(page).evaluate((el) => { const s = getComputedStyle(el); return [el.matches(":focus-visible"), s.outlineStyle, parseFloat(s.outlineWidth)]; });
    expect(ring[0]).toBe(true);
    expect(ring[1]).not.toBe("none");
    expect(ring[2]).toBeGreaterThan(0);
  });
}

test("Select all, then Restore selected restores every world", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  await selectAll(page).check();
  await page.getByRole("button", { name: "Restore selected" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Restore 2 deleted worlds?");
  await page.getByRole("button", { name: "Restore 2 worlds" }).click();
  await expect(page.getByText(/No deleted worlds/)).toBeVisible();
  expect(live(foreman, "alpha") && live(foreman, "bravo")).toBe(true);
});

test("Select all, then Delete selected for good asks for the count", async ({ page, foreman }) => {
  await seedDeleted(page, foreman);
  await selectAll(page).check();
  await page.getByRole("button", { name: "Delete selected for good" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 worlds for good?");
  await expect(page.getByLabel("Type the number of worlds to confirm")).toBeVisible();
  // Nothing is gone until the count is typed.
  expect(snapshotsOf(foreman, "alpha")).toHaveLength(1);
  expect(snapshotsOf(foreman, "bravo")).toHaveLength(1);
});

test.describe("without script", () => {
  test.use({ javaScriptEnabled: false });

  test("the boxes and both buttons work as a plain form", async ({ page, foreman }) => {
    await seedDeleted(page, foreman);
    // Select all needs script, so it is not on the page.
    await expect(page.locator(".select-all")).toBeHidden();
    await expect(selectAll(page)).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Restore selected" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Delete selected for good" })).toBeVisible();
    // Nothing ticked: the server says so.
    await page.getByRole("button", { name: "Restore selected" }).click();
    await expect(page.getByText(/Nothing is ticked\./).first()).toBeVisible();
    await page.goto("/deleted");
    await page.getByRole("checkbox", { name: "Bravo", exact: true }).check();
    await page.getByRole("button", { name: "Delete selected for good" }).click();
    // One world asks for its name, as the single page does (SPEC 5.10).
    await expect(page.getByLabel("Type the number of worlds to confirm")).toHaveCount(0);
    await page.getByLabel("Type the world's name to confirm").fill("Bravo");
    await page.getByRole("button", { name: "Delete for good" }).click();
    await expect(page.locator("#toasts .toast--success p")).toHaveText("Done: Deleted the world for good.");
    expect(snapshotsOf(foreman, "bravo")).toEqual([]);
    expect(snapshotsOf(foreman, "alpha")).toHaveLength(1);
  });
});
