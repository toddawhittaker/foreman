import { test, expect, checkPage, setUpModsWorld, doneBox, stateBadge, creates, live, version20 } from "./foreman.js";
import { copyFileSync, mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 9.4, 9.8, 9.10, 17.5, 17.9: a world whose save uses a mod. Turning the
// mod off drops what it built, so the plan asks first; a start the check
// refuses, and an import, lead to the plan that matches the mods to the save.
// The save is the real 2.1.24 save that uses foreman-test 0.1.0 with Space Age on.
test.use({ fakeGameOn: true, fakePortalOn: true });

const save = "2.1.24-space-age-testmod.zip";
const withMod = { fixture: save, spaceAge: true, mods: { "foreman-test": { factorio: "2.1", version: "0.1.0" } } };

// Whether the world's mod-list.json has the mod on.
const modEnabled = (dataDir: string, name: string): boolean | undefined =>
  (JSON.parse(readFileSync(join(dataDir, "worlds", "base", "mods", "mod-list.json"), "utf8")).mods as { name: string; enabled: boolean }[]).find((m) => m.name === name)?.enabled;

test.describe("turning off a mod the loading save uses", () => {
  test("a warning and a required box; without the box nothing happens; with it the world ends running without the mod", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    const g = fakeGame!;
    await setUpModsWorld(page, foreman, g, { ...withMod, start: true });
    const before = await creates(g);
    await page.goto("/worlds/base/mods");
    const modRow = page.getByRole("table", { name: /Mods of Base/ }).getByRole("row", { name: /foreman-test/ });
    await modRow.locator("details.row-menu > summary").click();
    await modRow.getByRole("link", { name: "Disable" }).click();

    await expect(page.getByRole("heading", { level: 1, name: "Disable foreman-test in Base?" })).toBeVisible();
    // Issue 376: the warning comes first in the plan and says it once; the box is the go-ahead.
    const warning = page.locator("#plan-drops");
    await expect(warning).toContainText("The save that loads uses foreman-test, which this change disables. Without it, the game deletes everything foreman-test built in the world.");
    const box = page.getByRole("checkbox", { name: 'Delete what foreman-test built. The snapshot "Before mod change" keeps a copy.' });
    await expect(box).toHaveId("confirm-drops");
    await expect(box).not.toBeChecked();
    // It is read before the changes: above them, or in the column before them on a wide screen (DESIGN 8.11).
    const drops = (await page.locator("#plan-drops").boundingBox())!;
    const changes = (await page.locator("#plan-changes").boundingBox())!;
    expect(drops.y < changes.y || drops.x + drops.width <= changes.x).toBe(true);
    await expect(page.locator("#countdown")).toBeVisible();
    // It drops what the save built, so it is the red plan.
    await expect(page.getByRole("button", { name: "Disable 1 mod" })).toHaveClass(/button--danger/);
    await checkPage(page);
    await page.screenshot({ path: `../screenshots/i-plan-drop-${test.info().project.name}.png`, fullPage: true });

    // Without the box: a field error, the focus on the summary whose link goes to the box, and nothing applied.
    await page.getByRole("button", { name: "Disable 1 mod" }).click();
    const summary = page.locator("#error-summary");
    await expect(summary).toBeFocused();
    await expect(summary).toContainText("Tick the box to confirm that the game deletes what foreman-test built, or cancel.");
    await expect(box).toHaveAttribute("aria-invalid", "true");
    await expect(page.locator("#confirm-drops-error")).toContainText("Tick the box");
    await checkPage(page);
    expect(await creates(g)).toBe(before);
    expect(modEnabled(foreman.dataDir, "foreman-test")).toBe(true);
    await summary.getByRole("link").click();
    await expect(box).toBeFocused();

    // With it: the game restarts without the mod and ends running.
    await box.check();
    await page.getByRole("button", { name: "Disable 1 mod" }).click();
    await expect(doneBox(page)).toContainText(/ Base\. Foreman took the snapshot "Before mod change" first\./, live);
    await expect(stateBadge(page)).toHaveText("Running", live);
    expect(await creates(g)).toBe(before + 1);
    expect(modEnabled(foreman.dataDir, "foreman-test")).toBe(false);
    await expect(page.getByRole("link", { name: "Undo this mod change" })).toBeVisible();
  });

  test("a mod the save does not use turns off with no warning", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, { ...withMod, mods: { ...withMod.mods, "fp-extra": "2.1" } });
    await page.goto("/worlds/base/mods/plan?kind=disable&name=fp-extra");
    await expect(page.getByRole("heading", { level: 1, name: "Disable fp-extra in Base?" })).toBeVisible();
    await expect(page.locator("#confirm-drops")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Disable 1 mod" })).toBeVisible();
  });

  // SPEC 9.4: a running game saves every enabled mod when it stops, so a mod installed since the save on disk counts too.
  test("on a running world, a mod the save on disk lacks still asks first", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, { ...withMod, mods: { ...withMod.mods, "fp-extra": "2.1" }, start: true });
    await page.goto("/worlds/base/mods/plan?kind=disable&name=fp-extra");
    await expect(page.locator("#plan-drops")).toContainText("The save that loads uses fp-extra, which this change disables.");
    await page.locator("#confirm-drops").check();
    await page.getByRole("button", { name: "Disable 1 mod" }).click();
    await expect(doneBox(page)).toContainText(/ Base\. Foreman took the snapshot "Before mod change" first\./, live);
    await expect(stateBadge(page)).toHaveText("Running", live);
    expect(modEnabled(foreman.dataDir, "fp-extra")).toBe(false);
  });
});

// SPEC 7.4, 9.4: a drop confirmed on a stopped world is remembered for that
// world, so the next Start goes through with no "start anyway"; a Space Age
// mismatch, which is not a mod problem, is confirmed in the same box.
test.describe("a drop confirmed on a stopped world", () => {
  const cases = [
    { what: "a mod the save uses", seed: withMod, mod: "foreman-test", warning: "The save that loads uses foreman-test, which this change disables." },
    {
      what: "Space Age content on a world with it off",
      seed: { version: version20, fixture: "2.0.77-space-age.zip", spaceAge: false, mods: { "fp-extra": "2.0" } },
      mod: "fp-extra",
      warning: "Space Age is off for this world, and the save that loads uses 3 of its mods: elevated-rails, quality, space-age.",
    },
  ];
  for (const c of cases) {
    test(`lets the next Start go: ${c.what}`, async ({ page, foreman, fakeGame }) => {
      await setUpModsWorld(page, foreman, fakeGame!, c.seed);
      await page.goto(`/worlds/base/mods/plan?kind=disable&name=${c.mod}`);
      await expect(page.locator("#plan-drops")).toContainText(c.warning);
      await checkPage(page);
      await page.locator("#confirm-drops").check();
      await page.getByRole("button", { name: "Disable 1 mod" }).click();
      await expect(doneBox(page)).toContainText(/ Base\. Foreman took the snapshot "Before mod change" first\./, live);
      await expect(stateBadge(page)).toHaveText("Stopped");
      await page.getByRole("button", { name: "Start server" }).click();
      await expect(stateBadge(page)).toHaveText("Running", live);
      await expect(page.locator("summary", { hasText: "Or start anyway" })).toHaveCount(0);
    });
  }
});

test("a start the check refuses leads to the plan that matches the mods to the save", async ({ page, foreman, fakeGame }) => {
  await setUpModsWorld(page, foreman, fakeGame!, { fixture: save, spaceAge: true });
  await page.getByRole("button", { name: "Start server" }).click();
  const link = page.getByRole("link", { name: "Match the mods to the save" });
  await expect(link).toBeVisible(live);
  await expect(page.locator("summary", { hasText: "Or start anyway" })).toBeVisible();
  await checkPage(page);

  await link.click();
  await expect(page).toHaveURL("/worlds/base/mods/plan?kind=sync");
  await expect(page.getByRole("heading", { level: 1, name: "Match the mods of Base to the save base.zip?" })).toBeVisible();
  await expect(page.getByRole("group", { name: "The mod portal does not have foreman-test 0.1.0" })).toBeVisible();
});

test("an import of a save that uses a mod links to the same plan", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUpModsWorld(page, foreman, fakeGame!);
  const src = join(foreman.dataDir, "import", "modded-saves");
  mkdirSync(src, { recursive: true });
  copyFileSync(join(import.meta.dirname, "..", "..", "internal", "savefile", "testdata", save), join(src, "a.zip"));

  await page.goto("/import");
  const form = page.locator("form", { has: page.getByRole("heading", { name: "Import a folder" }) });
  await form.getByLabel("World name").fill("Modded");
  // The typed version is behind its disclosure, which opens by itself only when the version list cannot be fetched.
  const other = form.locator("details.disclosure:has(input[name=game_version_typed])");
  if (!(await other.evaluate((d) => (d as HTMLDetailsElement).open))) await other.locator("summary").click();
  await form.getByLabel("Or type a version").fill("2.1.24");
  await form.getByLabel("Download the game image", { exact: false }).uncheck();
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL(/\/worlds\/modded(\?imported=1.*)?$/);
  const link = page.getByRole("link", { name: "Match this world's mods to its save" });
  await expect(link).toBeVisible();
  await checkPage(page);

  await link.click();
  await expect(page).toHaveURL("/worlds/modded/mods/plan?kind=sync");
  await expect(page.getByRole("heading", { level: 1, name: /^Match the mods of Modded to the save/ })).toBeVisible();
  await checkPage(page);
});
