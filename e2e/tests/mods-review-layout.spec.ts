import { test, expect, checkPage, setUpModsWorld, version20 } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 8.11, SPEC 9.2: the mod plan review's layout. One column reads the
// choices, then the changes, then the steps. On a wide screen the choices hold
// the first column, and the steps with the changes under them hold the second,
// so ticking an offer grows the changes in their own column and moves no tick
// box and no step.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };
const plan = "/worlds/base/mods/plan?kind=install&name=fp-main";

test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
  const portal = fakePortal!;
  await portal.add("fp-rec", "1.0.0");
  await portal.add("fp-opt", "1.0.0");
  await portal.add("fp-opt-two", "1.0.0");
  await portal.add("fp-main", "1.0.0", ["base >= 2.0", "+ fp-rec", "? fp-opt", "? fp-opt-two"]);
  await setUpModsWorld(page, foreman, fakeGame!, world);
});

const box = async (page: Page, selector: string) => (await page.locator(selector).first().boundingBox())!;
const steps = (page: Page) => page.locator("ol.plan-steps > li");
const ticks = (page: Page) => page.locator(".plan-offer input[type=checkbox]");

// Where each tick box and step sits on the page, not in the window, so a scroll is no move.
async function boxes(page: Page) {
  return page.locator(".plan-offer input[type=checkbox], ol.plan-steps > li").evaluateAll((els) =>
    els.map((el) => {
      const r = el.getBoundingClientRect();
      return { x: r.x + scrollX, y: r.y + scrollY };
    }),
  );
}

async function noHorizontalScroll(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
}

test("the choices lead; the steps and the changes share the other column on a wide screen", { tag: "@looks" }, async ({ page }) => {
  await page.goto(plan);
  await expect(page.getByRole("button", { name: "Install 1 mod and 1 recommended" })).toBeVisible();
  const choices = await box(page, "#plan-recommended");
  const will = await box(page, "#plan-steps");
  const last = await box(page, "ol.plan-steps > li:last-child");
  const changes = await box(page, "#plan-changes");
  const groups = await box(page, ".plan-groups");
  if ((page.viewportSize()?.width ?? 0) >= 1200) {
    // The changes sit in the column that starts "This will:", under its last step; the choices are in the other.
    expect(choices.x + choices.width).toBeLessThanOrEqual(will.x);
    expect(Math.abs(groups.x - will.x)).toBeLessThanOrEqual(1);
    expect(changes.y).toBeGreaterThanOrEqual(last.y + last.height);
    expect(Math.abs(choices.y - will.y)).toBeLessThanOrEqual(2);
  } else {
    // One column: choices, then changes, then steps.
    expect(choices.y + choices.height).toBeLessThanOrEqual(changes.y);
    expect(groups.y + groups.height).toBeLessThanOrEqual(will.y);
  }
  await noHorizontalScroll(page);
  await checkPage(page);
});

test("ticking an offer moves no tick box and no step", { tag: "@looks" }, async ({ page }) => {
  await page.goto(plan);
  await expect(ticks(page)).toHaveCount(3);
  const wide = (page.viewportSize()?.width ?? 0) >= 1200;
  const before = await boxes(page);
  await page.getByRole("checkbox", { name: "fp-opt offered by fp-main" }).check();
  await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt" }).first()).toContainText("offered by fp-main");
  await page.getByRole("checkbox", { name: "fp-opt-two offered by fp-main" }).check();
  await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt-two" })).toContainText("offered by fp-main");
  const after = await boxes(page);
  // Every tick box stays put at every width; on a wide screen the steps do too,
  // while on a phone they sit below the changes, which grew.
  const keep = wide ? before.length : await ticks(page).count();
  for (let i = 0; i < keep; i++) {
    expect(Math.abs(after[i].x - before[i].x)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(after[i].y - before[i].y)).toBeLessThanOrEqual(0.5);
  }
  await noHorizontalScroll(page);
  await checkPage(page);
});

// DESIGN 7.1: a step's number lines up with its sentence's first line, however many lines the sentence takes.
test("a step's number lines up with the first line of its sentence", { tag: "@looks" }, async ({ page }) => {
  for (const width of [320, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(plan);
    await expect(steps(page)).toHaveCount(3);
    const rows = await steps(page).evaluateAll((lis) =>
      lis.map((li) => {
        const style = getComputedStyle(li);
        const num = getComputedStyle(li, "::before");
        const top = li.getBoundingClientRect().top;
        // The first line box's middle, from line-height math, and where its letters sit:
        // two empty inline boxes on the baseline, one a capital's height, one a small letter's.
        const probe = (h: string) => {
          const s = document.createElement("span");
          s.style.cssText = `display:inline-block;inline-size:0;block-size:${h};vertical-align:baseline`;
          li.prepend(s);
          const r = s.getBoundingClientRect();
          s.remove();
          return r.top + r.height / 2;
        };
        const range = document.createRange();
        range.selectNodeContents(li);
        const lines = new Set([...range.getClientRects()].filter((r) => r.width > 0).map((r) => Math.round(r.top))).size;
        return {
          box: top + parseFloat(num.top) + parseFloat(num.height) / 2,
          line: top + parseFloat(style.paddingTop) + parseFloat(style.lineHeight) / 2,
          letters: (probe("1cap") + probe("1ex")) / 2,
          lines,
        };
      }),
    );
    // At 320 px the sentences wrap, which is the case that matters.
    if (width === 320) expect(rows.some((r) => r.lines >= 2)).toBe(true);
    for (const r of rows) {
      expect(Math.abs(r.box - r.line)).toBeLessThanOrEqual(0.5);
      expect(Math.abs(r.box - r.letters)).toBeLessThanOrEqual(2);
    }
  }
});

// Before-and-after pictures for the pull request, at 1280 and 390 px.
test("review pictures", async ({ page }, info) => {
  test.skip(info.project.name !== "desktop-dark");
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(plan);
    await expect(ticks(page)).toHaveCount(3);
    await page.getByRole("checkbox", { name: "fp-opt offered by fp-main" }).check();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt" }).first()).toContainText("offered by fp-main");
    await page.screenshot({ path: `../screenshots/review-layout-${width}.png`, fullPage: true });
  }
});
