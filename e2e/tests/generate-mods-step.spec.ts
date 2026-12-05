import { test, expect, checkPage, createAdmin, seedWorld, image21, live, openModTools, motionDone } from "./foreman.js";
import { newMapPath } from "./newmap.js";
import { chooseLanguage } from "./i18n-shared.js";
import type { Locator, Page } from "@playwright/test";

// SPEC 5.6, 9.14, 17.9, 17.10: step 2 of the guided Generate is the world's
// Mods tab and its review, with the step bar and a way on to step 3.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

async function setUp(page: Page, foreman: Parameters<typeof seedWorld>[0], fakeGame: { call: (p: string, b: Record<string, unknown>) => Promise<void> }) {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame.call("/image", { ref: image21, on: true });
}

// Makes an Unfinished world on /generate and returns its id.
async function generate(page: Page, name: string): Promise<string> {
  await page.goto("/generate");
  await page.locator("#generate-name").fill(name);
  await page.locator("#generate-button").click();
  await expect(page).toHaveURL(/\/worlds\/[^/?#]+(\/mods)?(\?|$)/);
  return new URL(page.url()).pathname.split("/")[2];
}

// The link is at least 24 by 24 CSS pixels at 320 px wide (WCAG 2.5.8).
async function expectTarget(page: Page, link: Locator) {
  await page.setViewportSize({ width: 320, height: 800 });
  const box = await link.boundingBox();
  expect(box!.width).toBeGreaterThanOrEqual(24);
  expect(box!.height).toBeGreaterThanOrEqual(24);
}

const steps = (page: Page) => page.getByRole("navigation", { name: "Steps to make the world" });

test("the Mods tab of an Unfinished world has the step bar and skips to step 3", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Flow world");
  await page.goto(`/worlds/${id}/mods`);
  await expect(steps(page).getByRole("link")).toHaveCount(3);
  await expect(steps(page).getByRole("link", { name: "2. Mods" })).toHaveAttribute("aria-current", "step");
  await expect(steps(page).locator("[aria-current]")).toHaveCount(1);
  // Only built-in mods, so step 3 has nothing to set and is plain text (SPEC 5.6).
  await expect(steps(page).getByRole("listitem").nth(2)).toHaveText("3. Mod settings (none)");
  await checkPage(page);
  // The step ends with the wizard's footer: Back to step 1 first, the way on as the primary button (SPEC 5.6).
  const foot = page.locator(".form-foot:has(#flow-back)");
  await expect(foot.getByRole("link")).toHaveText(["Back to the world", "Next: Map settings"]);
  await expect(foot.getByRole("link", { name: "Back to the world" })).toHaveAttribute("href", `/worlds/${id}`);
  await expect(foot.getByRole("link", { name: "Next: Map settings" })).toHaveClass(/button--primary/);
  await page.screenshot({ path: `../screenshots/step2-footer-${test.info().project.name}.png`, fullPage: true });

  const skip = page.getByRole("link", { name: "Skip to map settings" });
  await expect(skip).toHaveAttribute("href", `${newMapPath(id)}/mod-settings`);
  await expectTarget(page, skip);
  await skip.click();
  await expect(page).toHaveURL(`${newMapPath(id)}?skipped=1`);
  await expect(page.locator("#newmap-skipped")).toBeVisible();
  await expect(steps(page).getByRole("link", { name: "4. Map settings" })).toHaveAttribute("aria-current", "step");
  await expect(page.locator("#generate-form")).toBeVisible({ timeout: 60_000 });
});

// DESIGN 8.11: before a search, with nothing in the plan, "Mods matching" and
// "Plan" are a pair on a wide screen: one height, their blueprint drawings
// level. A search's hits and then a pick move neither the plan's top nor its
// drawing; the plan is its own height again once hits come.
test("with the plan empty, step 2's Mods matching and Plan are one height with their drawings level", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  test.skip(test.info().project.name.startsWith("phone"), "on a phone the plan follows the results");
  await fakePortal!.add("fp-pair", "1.0.0", ["base >= 2.0"], "2.1");
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Pair world");
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/worlds/${id}/mods`);
  await expect(page.locator("#mods-view-find")).toBeChecked();
  const where = () =>
    page.evaluate(() => {
      const box = (sel: string) => document.querySelector(sel)?.getBoundingClientRect();
      // How tall the plan's own parts make it: its last part, then its padding and border.
      const plan = document.querySelector("#plan-panel")!;
      const cs = getComputedStyle(plan);
      const own = plan.lastElementChild!.getBoundingClientRect().bottom - plan.getBoundingClientRect().top + parseFloat(cs.paddingBottom) + parseFloat(cs.borderBottomWidth);
      return { results: box("#results")!, plan: box("#plan-panel")!, resultsArt: box("#results > .empty--art"), planArt: box("#plan-panel > .empty--art"), own };
    });
  const before = await where();
  expect(Math.abs(before.results.top - before.plan.top)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(before.results.height - before.plan.height)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(before.resultsArt!.top - before.planArt!.top)).toBeLessThanOrEqual(0.5);
  await page.screenshot({ path: `../screenshots/step2-empty-pair-${test.info().project.name}.png` });

  await page.getByLabel("Mod name").fill("fp-pair");
  await expect(page.locator("#results .hits")).toBeVisible();
  const hits = await where();
  expect(Math.abs(hits.plan.top - before.plan.top)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(hits.planArt!.top - before.planArt!.top)).toBeLessThanOrEqual(0.5);
  // Its own height again, not the hits' column.
  expect(Math.abs(hits.plan.height - hits.own)).toBeLessThanOrEqual(0.5);

  await page.getByRole("button", { name: "Add fp-pair to the plan" }).click();
  await expect(page.locator("#plan-panel")).not.toHaveClass(/plan-panel--empty/);
  expect(Math.abs((await where()).plan.top - before.plan.top)).toBeLessThanOrEqual(0.5);
  await checkPage(page);
});

// DESIGN 8.11, "nothing moves": "Mods matching" leads with what the search
// looks in and the Browse the portal link in every state, so the notes and
// the link keep their box as the results change under them: before a
// search, with hits, with none, a refused search, a pasted link to no mod
// and the portal out of reach. Beside them the empty plan's top and drawing
// stay put too.
test("Mods matching's notes and Browse link keep their place in every state of the results", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  const phone = test.info().project.name.startsWith("phone");
  await fakePortal!.add("fp-notes", "1.0.0", ["base >= 2.0"], "2.1");
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Notes world");
  if (!phone) await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/worlds/${id}/mods`);
  await expect(page.locator("#mods-view-find")).toBeChecked();
  const where = () =>
    page.evaluate(() => {
      const box = (sel: string) => {
        const r = document.querySelector(sel)!.getBoundingClientRect();
        // On the page, not the window: typing on a phone may scroll it.
        return { top: r.top + scrollY, left: r.left + scrollX, width: r.width, height: r.height };
      };
      return {
        notes: box("#results > .mods-find__notes"),
        link: box("#mod-paste-hint > a"),
        plan: box("#plan-panel"),
        planArt: document.querySelector("#plan-panel > .empty--art") ? box("#plan-panel > .empty--art") : null,
      };
    });
  const before = await where();
  const box = page.getByLabel("Mod name");
  // The portal out of reach first, before a search fills Foreman's cache.
  const states: [string, string, () => Promise<void>][] = [
    ["unreachable", "fp-down", () => expect(page.locator("#results .message--error")).toBeVisible()],
    ["hits", "fp-notes", () => expect(page.locator("#results .hits")).toBeVisible()],
    ["no hits", "zz-nothing", () => expect(page.locator("#results > .empty")).toContainText("No mod for Factorio")],
    ["refused", "a".repeat(150), () => expect(page.locator("#mod-search-error")).toBeVisible()],
    ["missed link", "https://mods.factorio.com/mod/fp-not-there", () => expect(page.locator("#results > .empty")).toContainText("fp-not-there")],
  ];
  for (const [state, query, shown] of states) {
    // At phone width the heading quotes the pasted link over more lines,
    // which moves what follows it; that is the heading's own words.
    if (phone && state === "missed link") continue;
    await fakePortal!.failApi(state === "unreachable" ? 500 : 0);
    await box.fill(query);
    await shown();
    await motionDone(page);
    const now = await where();
    expect(now.notes, `${state}: the notes`).toEqual(before.notes);
    expect(now.link, `${state}: Browse the portal`).toEqual(before.link);
    if (phone) continue;
    expect(Math.abs(now.plan.top - before.plan.top), `${state}: the plan's top`).toBeLessThanOrEqual(0.5);
    expect(Math.abs(now.planArt!.top - before.planArt!.top), `${state}: the plan's drawing`).toBeLessThanOrEqual(0.5);
  }
  // A pick ends the pair; the notes stay where they were.
  await box.fill("fp-notes");
  await page.getByRole("button", { name: "Add fp-notes to the plan" }).click();
  await expect(page.locator("#plan-panel")).not.toHaveClass(/plan-panel--empty/);
  await motionDone(page);
  const picked = await where();
  expect(picked.notes, "a pick: the notes").toEqual(before.notes);
  expect(picked.link, "a pick: Browse the portal").toEqual(before.link);
});

// SPEC 5.6: with a plan, step 2's main button is "Next: Review N mods". The
// review keeps step 2 current and ends with the step's footer; its Next
// installs the plan with the same checks and snapshot as Install, shows the
// install's progress, then goes on to step 3 with the mod installed.
test("step 2's Next reviews the plan, and the review's Next installs it and goes on to step 3", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-flow", "1.0.0", ["base >= 2.0"], "2.1");
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Flow world");
  await page.goto(`/worlds/${id}/mods`);
  await page.getByLabel("Mod name").fill("fp-flow");
  await page.getByRole("button", { name: "Add fp-flow to the plan" }).click();
  const foot = page.locator(".form-foot:has(#flow-back)");
  // The footer's main button now reviews the plan, and the panel has no Review of its own.
  const next = foot.getByRole("link", { name: "Next: Review 1 mod" });
  await expect(next).toHaveClass(/button--primary/);
  await expect(page.getByRole("link", { name: /Review and install/ })).toHaveCount(0);
  await motionDone(page);
  // At the top of the page nothing covers it; on a phone the plan bar does not hold to the foot over it.
  await page.evaluate(() => window.scrollTo(0, 0));
  expect(await next.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
  })).toBe(true);
  await checkPage(page);
  const phone = test.info().project.name.startsWith("phone");
  const shot = (name: string) => page.screenshot({ path: `../screenshots/${name}-${test.info().project.name}.png` });
  if (!phone) await page.setViewportSize({ width: 1280, height: 900 });
  await shot("step2-plan");
  await next.click();

  await expect(page.getByRole("heading", { level: 1, name: "Install fp-flow in Flow world?" })).toBeVisible();
  await expect(steps(page).getByRole("link", { name: "2. Mods" })).toHaveAttribute("aria-current", "step");
  // Back first, the skip as the secondary way on, then the install, which
  // says what it does and where it lands; no Cancel or Install of its own.
  await expect(foot.locator("a, button")).toHaveText(["Back to the mods", "Skip to mod settings", "Install 1 mod, then mod settings"]);
  await expect(foot.getByRole("link", { name: "Back to the mods" })).toHaveAttribute("href", `/worlds/${id}/mods`);
  await expect(foot.getByRole("link", { name: "Skip to mod settings" })).toHaveAttribute("href", `${newMapPath(id)}/mod-settings`);
  await expect(page.getByRole("button", { name: /^Install/ })).toHaveCount(1);
  await expect(page.getByRole("link", { name: "Cancel, change nothing" })).toHaveCount(0);
  // What Next does is said beside it: the snapshot first, then the change.
  await expect(page.locator("#plan-steps + ol")).toContainText('Take a snapshot labeled "Before mod change".');
  // The install goes on to step 3, so the page promises no Undo beside a result.
  await expect(page.locator("#mod-plan")).not.toContainText("one-click Undo");
  await checkPage(page);
  await expectTarget(page, foot.getByRole("link", { name: "Skip to mod settings" }));
  if (!phone) await page.setViewportSize({ width: 1280, height: 900 });
  await shot("step2-review");

  await foot.getByRole("button", { name: "Install 1 mod, then mod settings" }).click();
  // The fake game gives every modded world startup settings, so step 3 shows them.
  await expect(page).toHaveURL(`${newMapPath(id)}/mod-settings`, live);
  await expect(page.getByLabel("fm-sta-int")).toBeVisible(live);
  await expect(steps(page).getByRole("link", { name: "3. Mod settings" })).toHaveAttribute("aria-current", "step");
  await page.goto(`/worlds/${id}/mods`);
  await expect(page.locator('section[aria-labelledby="installed-heading"]')).toContainText("fp-flow");
  await expect(page.locator("#plan-panel")).toHaveClass(/plan-panel--empty/);

  // With the mod installed, a review that changes nothing offers Next too.
  await page.goto(`/worlds/${id}/mods/plan?kind=update`);
  const nothing = page.getByRole("link", { name: "Next: Mod settings" });
  await expect(page.getByText("Nothing needs to change")).toBeVisible();
  await expect(nothing).toHaveAttribute("href", `${newMapPath(id)}/mod-settings`);
  await expect(page.getByRole("link", { name: /Skip to (mod|map) settings/ })).toHaveCount(0);
  await checkPage(page);
  // The fake game gives every modded world startup settings, so step 3 shows them.
  await nothing.click();
  await expect(page).toHaveURL(`${newMapPath(id)}/mod-settings`);
  await expect(page.getByLabel("fm-sta-int")).toBeVisible(live);
});

// SPEC 17.2, 22.7, DESIGN 6: at 320 px in Russian, whose words run long,
// the review's footer wraps: the install button stays inside the page and
// covers neither the skip link nor Back.
test("the review's footer wraps at 320 px in Russian", async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-flow", "1.0.0", ["base >= 2.0"], "2.1");
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Flow world");
  await page.goto(`/worlds/${id}/mods`);
  await page.getByLabel("Mod name").fill("fp-flow");
  await page.getByRole("button", { name: "Add fp-flow to the plan" }).click();
  await page.locator(".form-foot:has(#flow-back)").getByRole("link", { name: "Next: Review 1 mod" }).click();
  await expect(page.locator("#act-apply")).toBeVisible();
  await chooseLanguage(page.context(), "ru", foreman.url);
  await page.setViewportSize({ width: 320, height: 800 });
  await page.reload();
  const apply = page.locator(".form-foot #act-apply");
  await expect(apply).toHaveText("Установить 1 мод, затем настройки модов");
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await motionDone(page);
  const width = await page.evaluate(() => document.documentElement.clientWidth);
  const a = (await apply.boundingBox())!;
  expect(a.x).toBeGreaterThanOrEqual(0);
  expect(a.x + a.width, "the install button overflows the page").toBeLessThanOrEqual(width);
  expect(await apply.evaluate((el) => el.scrollWidth <= el.clientWidth), "the button's words overflow it").toBe(true);
  for (const other of ["#plan-skip", "#flow-back"]) {
    const o = (await page.locator(`.form-foot ${other}`).boundingBox())!;
    const overlap = a.x < o.x + o.width && o.x < a.x + a.width && a.y < o.y + o.height && o.y < a.y + a.height;
    expect(overlap, `the install button covers ${other}`).toBe(false);
  }
  await checkPage(page);
});

// SPEC 5.6, 9.14: skipping step 2 with a plan installs nothing and keeps
// the plan, so the Worlds list's Continue opens step 2 again with it; the
// review's Back to the mods keeps it too.
// Step 2 opens on Find a mod, but a refused upload's error is in the mod
// tools under Installed mods, so the refused page shows that view, with the
// error and its field in sight.
test("a refused mod upload in step 2 shows its error", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await generate(page, "Refused");
  await expect(page.locator("#mods-view-find")).toBeChecked();
  await openModTools(page);
  await page.locator("#mod-upload > summary").click();
  await page.locator("#mod-file").setInputFiles({ name: "junk.zip", mimeType: "application/zip", buffer: Buffer.from("not a zip") });
  await page.getByRole("button", { name: "Upload mod", exact: true }).click();
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(page.locator("#mods-view-installed")).toBeChecked();
  await expect(page.locator("#mod-file-error")).toBeVisible();
  await expect(page.locator("#mod-file-error")).toContainText("This file is not a mod zip");
  await page.locator("#error-summary a").first().click();
  await expect(page.locator("#mod-file")).toBeFocused();
  await checkPage(page);
});

test("a skip or Back with a plan keeps the plan for Continue", async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-kept", "1.0.0", ["base >= 2.0"], "2.1");
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Kept world");
  await page.goto(`/worlds/${id}/mods`);
  await page.getByLabel("Mod name").fill("fp-kept");
  await page.getByRole("button", { name: "Add fp-kept to the plan" }).click();
  await page.locator(".form-foot:has(#flow-back)").getByRole("link", { name: "Next: Review 1 mod" }).click();
  await page.locator(".form-foot:has(#flow-back)").getByRole("link", { name: "Back to the mods" }).click();
  await expect(page).toHaveURL(`/worlds/${id}/mods`);
  await expect(page.locator("#plan-panel .plan-tree__pick")).toHaveCount(1);
  await page.getByRole("link", { name: "Skip to map settings" }).click();
  await expect(page).toHaveURL(new RegExp(`${newMapPath(id)}`));
  await page.goto("/worlds");
  await page.getByRole("link", { name: "Continue setting up Kept world" }).click();
  await expect(page).toHaveURL(`/worlds/${id}/mods`);
  await expect(page.locator("#plan-panel .plan-tree__pick")).toHaveCount(1);
  await expect(page.locator(".form-foot:has(#flow-back)").getByRole("link", { name: "Next: Review 1 mod" })).toBeVisible();
});

test("a world with a save has no step bar on its Mods tab or review", async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-made", "1.0.0", ["base >= 2.0"]);
  await setUp(page, foreman, fakeGame!);
  await page.goto("/worlds/base/mods");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(steps(page)).toHaveCount(0);
  await expect(page.getByRole("link", { name: /Skip to (mod|map) settings/ })).toHaveCount(0);
  await page.goto("/worlds/base/mods/plan?kind=install&name=fp-made");
  await expect(page.getByRole("heading", { level: 1, name: /Install fp-made/ })).toBeVisible();
  await expect(steps(page)).toHaveCount(0);
  await expect(page.getByRole("link", { name: /Skip to (mod|map) settings/ })).toHaveCount(0);
});

// SPEC 5.6 (Todd's ruling, 2026-11-28): once step 4 is saved the world is
// Ready, so its Mods tab and review are the world's own: its tabs, no step
// bar and no way on through the flow.
test("a Ready world's Mods tab and review have its tabs, not the step bar", async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-ready", "1.0.0", ["base >= 2.0"]);
  await setUp(page, foreman, fakeGame!);
  const id = await generate(page, "Ready world");
  await page.goto(newMapPath(id));
  await expect(page.locator("#generate-form")).toBeVisible({ timeout: 60_000 });
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.locator("#world-ready")).toBeVisible();

  await page.goto(`/worlds/${id}/mods`);
  await expect(page.getByRole("navigation", { name: "World pages" }).getByRole("link", { name: "Mods" })).toBeVisible();
  await expect(steps(page)).toHaveCount(0);
  await expect(page.locator("#flow-back, #mods-skip")).toHaveCount(0);
  await page.goto(`/worlds/${id}/mods/plan?kind=install&name=fp-ready`);
  await expect(page.getByRole("heading", { level: 1, name: /Install fp-ready/ })).toBeVisible();
  await expect(steps(page)).toHaveCount(0);
  await expect(page.locator("#flow-back, #plan-skip, #plan-next")).toHaveCount(0);
});

// DESIGN 8.11: step 2 shares the Mods tab's split, so from 63rem to 63.99rem
// it is the phone layout (the plan folded into the page, one column), not the
// column the 60rem container query alone would give; from 64rem it is two
// columns, and the page never scrolls sideways (WCAG 1.4.10).
for (const width of [1010, 1024]) {
  test(`step 2 at ${width} px is one layout, the phone's or the two columns`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    const id = await generate(page, "Width world");
    await page.setViewportSize({ width, height: 700 });
    await page.goto(`/worlds/${id}/mods`);
    await expect(steps(page).getByRole("link", { name: "2. Mods" })).toHaveAttribute("aria-current", "step");
    await motionDone(page);
    const r = await page.evaluate(() => {
      const split = document.querySelector<HTMLElement>(".split--mods")!;
      const side = split.querySelector<HTMLElement>(".mod-side")!;
      return {
        sideways: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        columns: getComputedStyle(split).gridTemplateColumns.split(" ").length,
        side: getComputedStyle(side).display,
      };
    });
    expect(r.sideways, "the page scrolls sideways").toBeLessThanOrEqual(0);
    if (width < 1024) expect([r.columns, r.side], "the phone layout").toEqual([1, "contents"]);
    else expect([r.columns, r.side !== "contents"], "the two columns").toEqual([2, true]);
  });
}
