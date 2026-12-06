import { test, expect, checkPage, createAdmin, pickLanguage, postFrom, type Foreman } from "./foreman.js";
import type { Locator, Page } from "@playwright/test";
import { mkdirSync, readdirSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// Taking and restoring a snapshot asks Docker whether the game is running.
test.use({ fakeGameOn: true });

const world = "/worlds/family-base";

// A world that is not the active one, so a restore finishes on its Snapshots page.
function seedWorld(f: Foreman): string {
  const dir = join(f.dataDir, "worlds", "family-base");
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(join(dir, "world.json"), JSON.stringify({ format_version: 1, name: "Family base", game_version: "2.0.72", space_age: true, created_at: "2026-11-01T10:00:00Z" }));
  const save = join(dir, "saves", "base.zip");
  writeFileSync(save, "the first save");
  utimesSync(save, new Date("2026-11-03T14:25:00.123Z"), new Date("2026-11-03T14:25:00.123Z"));
  return dir;
}

async function takeSnapshot(page: Page, label: string) {
  await page.goto(`${world}/snapshots`);
  await page.getByLabel("Label (optional)").fill(label);
  await page.getByRole("button", { name: "Take snapshot" }).click();
  await expect(page.locator("#toasts").getByText(`Done: Foreman took the snapshot "${label}".`)).toBeVisible();
}

// A restore takes a "Before restore" snapshot first, which is an automatic one.
async function restore(page: Page, label: string) {
  await page.goto(`${world}/snapshots`);
  await page.getByRole("link", { name: new RegExp(`^Restore ${label}`) }).click();
  await page.getByRole("button", { name: "Restore snapshot" }).click();
  await expect(page).toHaveURL(/\/worlds\/family-base\/snapshots(\?.*)?$/);
}

// Each table sits inside its panel's border, at any width; on a phone it may use the panel's padding.
async function expectTablesFit(page: Page) {
  const outside = await page.evaluate(() =>
    [...document.querySelectorAll("table")]
      .filter((t) => {
        const panel = t.closest<HTMLElement>(".panel")!;
        const p = panel.getBoundingClientRect();
        const style = getComputedStyle(panel);
        const left = p.left + parseFloat(style.borderLeftWidth);
        const right = p.right - parseFloat(style.borderRightWidth);
        const r = t.getBoundingClientRect();
        return r.left < left - 0.5 || r.right > right + 0.5;
      })
      .map((t) => t.querySelector("caption")?.textContent),
  );
  expect(outside, `tables outside their panel on ${page.url()}`).toEqual([]);
}

const rowsOf = (page: Page) => page.locator("tbody tr");
const ticked = (page: Page) => page.locator('input[name="snap"]:checked');

// SPEC 6.12, 17.2: the tab, a world's page and the confirmation fit at any
// width, including 320 px.
test("snapshot pages keep their tables inside the panel", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await takeSnapshot(page, "A label that is long enough to wrap onto several lines on a phone screen");
  await restore(page, "A label");

  await page.goto(`${world}/snapshots`);
  await expectTablesFit(page);
  await checkPage(page);
  await page.goto("/snapshots");
  await expectTablesFit(page);
  await checkPage(page);
  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  await expectTablesFit(page);
  await page.getByRole("button", { name: "Delete selected" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 1 snapshot?");
  await checkPage(page);
});

// SPEC 6.12: tick, review on one page, delete; the shortcut only ticks.
test("select all automatic ticks, and delete selected asks first", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await takeSnapshot(page, "Keep me");
  await restore(page, "Keep me");
  await restore(page, "Keep me");

  await page.goto("/snapshots");
  await expect(rowsOf(page)).toHaveCount(3);
  await expect(ticked(page)).toHaveCount(0);

  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  // The ticked boxes are posted and the list is redrawn in place, at the
  // address the post redirected to, which names the kept selection.
  await expect(page).toHaveURL(/\/snapshots\?sel=[\w-]+$/);
  await expect(rowsOf(page)).toHaveCount(3);
  await expect(ticked(page)).toHaveCount(2);
  await expect(rowsOf(page).filter({ hasText: "Keep me" }).locator('input[name="snap"]')).not.toBeChecked();
  await checkPage(page);

  await page.getByRole("button", { name: "Delete selected" }).click();
  await expect(page).toHaveURL("/snapshots/review");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 snapshots?");
  await expect(page.getByText(/^Free .* of disk space/)).toBeVisible();
  await expect(page.locator(".confirm li", { hasText: /^Family base: "Before restore"/ })).toHaveCount(2);
  await checkPage(page);

  // Nothing is deleted until the confirmation; cancelling keeps all three.
  await page.getByRole("link", { name: "Cancel, keep the snapshots" }).click();
  await expect(page).toHaveURL("/snapshots");
  await expect(rowsOf(page)).toHaveCount(3);

  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  await page.getByRole("button", { name: "Delete selected" }).click();
  await page.getByRole("button", { name: "Delete 2 snapshots" }).click();
  await expect(page).toHaveURL("/snapshots");
  await expect(page.locator("#toasts").getByText("Done: Foreman deleted 2 snapshots.")).toBeVisible();
  await expect(rowsOf(page)).toHaveCount(1);
  await expect(rowsOf(page).first()).toContainText("Keep me");
  await checkPage(page);

  // From a world's page, with one box ticked by hand.
  await page.goto(`${world}/snapshots`);
  await expect(ticked(page)).toHaveCount(0);
  // The selection bar shows only once a box is ticked, with the number ticked.
  await expect(page.getByRole("button", { name: "Delete selected" })).toBeHidden();
  await page.locator('input[name="snap"]').first().check();
  await expect(page.locator(".select-bar__count")).toHaveText("1");
  await page.getByRole("button", { name: "Delete selected" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 1 snapshot?");
  await page.getByRole("link", { name: "Cancel, keep the snapshots" }).click();
  await expect(page).toHaveURL(`${world}/snapshots`);
  await expect(rowsOf(page)).toHaveCount(1);
  await page.locator('input[name="snap"]').first().check();
  await page.getByRole("button", { name: "Delete selected" }).click();
  await page.getByRole("button", { name: "Delete 1 snapshot" }).click();
  await expect(page).toHaveURL(`${world}/snapshots`);
  await expect(page.getByText(/No snapshots yet/)).toBeVisible();
});

// SPEC 6.12: after Select all automatic the list posts the rule, not a name
// per snapshot, with an unticked box as its one exception; the shortcut's
// post redirects, so reloading the list asks nothing and posts nothing.
test("select all automatic posts the rule, and a reload never posts again", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await takeSnapshot(page, "Keep me");
  for (let i = 0; i < 3; i++) await restore(page, "Keep me");

  await page.goto("/snapshots");
  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  await expect(ticked(page)).toHaveCount(3);
  // A reload of the list is a GET of the same selection.
  await expect(page).toHaveURL(/\/snapshots\?sel=[\w-]+$/);
  const reloaded = await page.reload();
  expect(reloaded!.request().method()).toBe("GET");
  await expect(ticked(page)).toHaveCount(3);
  // axe needs script, so the list the shortcut draws is checked here; the
  // no-script test below draws the same markup.
  await checkPage(page);
  const unticked = page.locator('input[name="snap"][data-ruled]').first();
  const kept = (await unticked.getAttribute("value"))!;
  await unticked.uncheck();

  const posted = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname === "/snapshots/review");
  await page.getByRole("button", { name: "Delete selected" }).click();
  const body = new URLSearchParams((await posted).postData() ?? "");
  expect(body.get("rule")).toBe("automatic");
  expect(body.getAll("skip")).toEqual([kept]);
  expect(body.getAll("snap")).toEqual([]);
  await expect(page).toHaveURL("/snapshots/review");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 snapshots?");
  await checkPage(page);

  await page.getByRole("button", { name: "Delete 2 snapshots" }).click();
  await expect(page.locator("#toasts").getByText("Done: Foreman deleted 2 snapshots.")).toBeVisible();
  await expect(rowsOf(page)).toHaveCount(2);
  await expect(page.locator(`input[name="snap"][value="${kept}"]`)).toHaveCount(1);
  await expect(rowsOf(page).filter({ hasText: "Keep me" })).toHaveCount(1);
});

test.describe("select all automatic without script", () => {
  test.use({ javaScriptEnabled: false });

  // Without script every ticked box is posted by name, and the shortcut's
  // post still redirects.
  test("ticks, confirms and deletes", async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    await takeSnapshot(page, "Keep me");
    await restore(page, "Keep me");
    await restore(page, "Keep me");

    await page.goto(`${world}/snapshots`);
    await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
    await expect(page).toHaveURL(/\/worlds\/family-base\/snapshots\?sel=[\w-]+$/);
    await expect(page.locator("#tick-note")).toHaveText("Select all automatic ticked 2 snapshots.");
    await expect(ticked(page)).toHaveCount(2);
    await page.getByRole("button", { name: "Delete selected" }).click();
    await expect(page).toHaveURL("/snapshots/review");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 snapshots?");
    await page.getByRole("button", { name: "Delete 2 snapshots" }).click();
    await expect(page).toHaveURL(new RegExp(`${world}/snapshots\\?removed=2$`));
    await expect(rowsOf(page)).toHaveCount(1);
  });
});

// The tab groups rows under a linked world, links Restore, and shows a
// reason only when the label does not already say it.
test("the tab groups by world, links Restore, and does not repeat the reason", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await takeSnapshot(page, "Keep me");
  await restore(page, "Keep me");

  await page.goto("/snapshots");
  await expect(page.getByRole("heading", { level: 3 })).toHaveText(["Family base"]);
  await expect(page.getByRole("heading", { level: 3 }).getByRole("link", { name: "Family base" })).toHaveAttribute("href", world);
  const auto = rowsOf(page).filter({ hasText: "Before restore" });
  const cell = auto.locator("td").first();
  await expect(cell).toHaveText(/^\s*Before restore \(taken [^]*Deleting it frees/);
  await expect(cell).not.toHaveText(/Before restore[^]*Before restore \(taken/);
  await auto.getByRole("link", { name: /^Restore Before restore of Family base/ }).click();
  await expect(page.getByRole("heading", { name: /Restore the snapshot "Before restore"/ })).toBeVisible();
});

// "Snapshots add" is what deleting every snapshot frees, so it matches the
// confirmation and the disk afterwards.
test("the total is what deleting everything frees", async ({ page, foreman }) => {
  await createAdmin(page);
  const dir = seedWorld(foreman);
  await takeSnapshot(page, "Old save");
  // The world moves on to a new save file, so the snapshot alone holds the old one.
  const saves = join(dir, "saves");
  for (const f of readdirSync(saves)) rmSync(join(saves, f));
  writeFileSync(join(saves, "base.zip"), "a different save with more bytes in it");
  await takeSnapshot(page, "New save");

  await page.goto("/snapshots");
  const added = (await page.locator("main dd").first().textContent())!;
  expect(added).not.toBe("0 B");
  await page.locator('input[name="snap"]').first().check();
  await page.locator('input[name="snap"]').last().check();
  await page.getByRole("button", { name: "Delete selected" }).click();
  await expect(page.getByText(`Free ${added} of disk space`)).toBeVisible();
  await page.getByRole("button", { name: "Delete 2 snapshots" }).click();
  await expect(page.locator("#toasts").getByText("Done: Foreman deleted 2 snapshots.")).toBeVisible();
  await expect(page.locator("main dd").first()).toHaveText("0 B");
});

// A snapshot that is gone counts as deleted already, and is not posted.
test("the confirmation says which snapshots are already deleted", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await postFrom(page, "/snapshots", "/snapshots/review", [["snap", "family-base/20991103T142500Z"]]);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete snapshots");
  await expect(page.getByRole("heading", { name: "Already deleted" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "These stay" })).toHaveCount(0);
  await expect(page.getByText(/is deleted already, so nothing is left to do/)).toBeVisible();
  await expect(page.getByRole("button", { name: /^Delete \d/ })).toHaveCount(0);
  await checkPage(page);

  await postFrom(page, "/snapshots", "/snapshots/review", []);
  await expect(page.locator("#toasts").getByText("Nothing is ticked.")).toBeVisible();
  await checkPage(page);
});

// Select all (decision 2026-11-29): the same box above the list on a world's
// Snapshots tab and on the all-snapshots page.
const selectAll = (page: Page) => page.getByRole("checkbox", { name: "Select all snapshots", exact: true });
const pageBoxes = (page: Page) =>
  // On the page, not the window (ticking may scroll); the bar floats, so its room is shown by what lies below it.
  page.locator("main .select-all, main table, main .disk-use").evaluateAll((els) => els.map((el) => {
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

// Two snapshots: one taken by hand and one "Before restore".
async function seedTwo(page: Page, foreman: Foreman) {
  await createAdmin(page);
  seedWorld(foreman);
  await takeSnapshot(page, "Keep me");
  await restore(page, "Keep me");
}

for (const [where, path] of [["a world's Snapshots tab", `${world}/snapshots`], ["the all-snapshots page", "/snapshots"]]) {
  test(`Select all ticks every snapshot, shows mixed, and moves nothing (${where})`, { tag: "@looks" }, async ({ page, foreman }) => {
    await seedTwo(page, foreman);
    await page.goto(path);
    const all = selectAll(page);
    const bar = page.locator("[data-select-bar]");
    const count = page.locator(".select-bar__count");
    // The visible number is aria-hidden; the count is said through #announcer
    // after a change the user made, never on load (WCAG 4.1.3, DESIGN 7.5).
    const said = page.locator("#announcer");
    await expect(count).toHaveAttribute("aria-hidden", "true");
    await expect(rowsOf(page)).toHaveCount(2);
    await expect(said).toHaveText("");
    await expect(all).toBeVisible();
    await expect(all).not.toBeChecked();
    await expect(bar).toBeHidden();
    // A 44 px target, above the list.
    const label = await page.locator(".select-all").boundingBox();
    expect(label!.width).toBeGreaterThanOrEqual(24);
    expect(label!.height).toBeGreaterThanOrEqual(44);
    const table = await page.locator("table").first().boundingBox();
    expect(label!.y + label!.height).toBeLessThanOrEqual(table!.y);
    const before = await pageBoxes(page);

    await all.check();
    await expect(ticked(page)).toHaveCount(2);
    await expect(bar).toBeVisible();
    await expect(count).toHaveText("2");
    await expect(said).toHaveText("2 snapshots ticked");
    await expect(all).toHaveJSProperty("indeterminate", false);
    expect(await pageBoxes(page)).toEqual(before);
    await checkPage(page);

    // One unticked: mixed.
    await page.locator('input[name="snap"]').first().uncheck();
    await expect(count).toHaveText("1");
    await expect(said).toHaveText("1 snapshot ticked");
    await expect(all).not.toBeChecked();
    await expect(all).toHaveJSProperty("indeterminate", true);
    expect(await pageBoxes(page)).toEqual(before);
    await checkPage(page);

    // Ticking the last by hand makes it whole; unticking all hides the bar.
    await page.locator('input[name="snap"]').first().check();
    await expect(all).toBeChecked();
    await all.uncheck();
    await expect(ticked(page)).toHaveCount(0);
    await expect(said).toHaveText("0 snapshots ticked");
    await expect(bar).toBeHidden();
    await expect(all).toHaveJSProperty("indeterminate", false);
    expect(await pageBoxes(page)).toEqual(before);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`Select all by keyboard: Space toggles it and the focus ring shows (${where}, ${theme})`, { tag: "@looks" }, async ({ page, foreman }) => {
      await page.emulateMedia({ colorScheme: theme });
      await seedTwo(page, foreman);
      await page.goto(path);
      const all = selectAll(page);
      await all.focus();
      await page.keyboard.press("Space");
      await expect(all).toBeChecked();
      await expect(ticked(page)).toHaveCount(2);
      expect(await all.evaluate((el) => el.matches(":focus-visible"))).toBe(true);
      const ring = await all.evaluate((el) => { const s = getComputedStyle(el); return [s.outlineStyle, parseFloat(s.outlineWidth)]; });
      expect(ring[0]).not.toBe("none");
      expect(ring[1]).toBeGreaterThan(0);
      await page.keyboard.press("Space");
      await expect(ticked(page)).toHaveCount(0);
    });

    test(`Shift+Tab from the first snapshot reaches the bar, then Select all, with a focus ring (${where}, ${theme})`, { tag: "@looks" }, async ({ page, foreman }) => {
      await page.emulateMedia({ colorScheme: theme });
      await seedTwo(page, foreman);
      await page.goto(path);
      const first = page.locator('input[name="snap"]').first();
      await first.check();
      await expectTabOrder(page, first, "Select all snapshots", path === world + "/snapshots");
      const ring = await selectAll(page).evaluate((el) => { const s = getComputedStyle(el); return [el.matches(":focus-visible"), s.outlineStyle, parseFloat(s.outlineWidth)]; });
      expect(ring[0]).toBe(true);
      expect(ring[1]).not.toBe("none");
      expect(ring[2]).toBeGreaterThan(0);
    });
  }

  test(`Select all, then Delete selected acts on every snapshot (${where})`, async ({ page, foreman }) => {
    await seedTwo(page, foreman);
    await page.goto(path);
    await selectAll(page).check();
    await page.getByRole("button", { name: "Delete selected" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete 2 snapshots?");
    await page.getByRole("button", { name: "Delete 2 snapshots" }).click();
    await expect(page.locator("#toasts").getByText("Done: Foreman deleted 2 snapshots.")).toBeVisible();
    await expect(page.getByText(/No snapshots yet/)).toBeVisible();
  });

  test.describe(`without script (${where})`, () => {
    test.use({ javaScriptEnabled: false });

    test("there is no Select all, and the boxes still work", async ({ page, foreman }) => {
      await seedTwo(page, foreman);
      await page.goto(path);
      await expect(page.locator(".select-all")).toBeHidden();
      await expect(selectAll(page)).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Delete selected" })).toBeVisible();
    });
  });
}

// A zone name like "GMT+5:30" is among the widest clock text time.js writes.
test.describe("in a wide time zone", () => {
  test.use({ timezoneId: "Asia/Kolkata" });

  test("the tables still fit their panel", { tag: "@looks" }, async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    await takeSnapshot(page, "Wide clock");
    await expectTablesFit(page);
    await page.goto("/snapshots");
    await expectTablesFit(page);
    await checkPage(page);
  });
});

// SPEC 17.2, 22.7: the snapshot lists, the selection bar and the confirmation fit at 320 px
// and 200% text in the longest languages.
for (const lang of ["de", "ru"]) {
  test.describe(`${lang} at 320 px and 200% text`, () => {
    test.use({ viewport: { width: 320, height: 640 } });

    test("the lists, the selection bar and the confirmation fit and pass axe", { tag: "@looks" }, async ({ page, foreman }) => {
      await createAdmin(page);
      seedWorld(foreman);
      await takeSnapshot(page, "A label that is long enough to wrap onto several lines on a phone screen");
      await restore(page, "A label");
      await pickLanguage(page, lang);
      await page.evaluate(() => {
        document.documentElement.style.fontSize = "200%";
      });
      await page.goto(`${world}/snapshots`);
      await expect(page.locator("html")).toHaveAttribute("lang", lang);
      await expectTablesFit(page);
      await checkPage(page);
      await page.goto("/snapshots");
      await page.locator('input[name="snap"]').first().check();
      await expectTablesFit(page);
      await checkPage(page);
      await page.locator("[data-needs-tick]").click();
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
      await checkPage(page);
    });
  });
}
