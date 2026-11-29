import { test, expect, createAdmin, seedWorld, seedSecond, image21 } from "./foreman.js";
import type { Locator, Page } from "@playwright/test";
import { openNewMap } from "./newmap.js";

// A bar stuck to the window's foot never hides the keyboard focus: the page's
// scroll-padding scrolls a focused control clear of it (WCAG 2.4.11, DESIGN 6
// rule 7). Each test puts a control behind its bar, Tabs onto it, and checks
// that it ends fully above the bar's top edge.

test.use({ fakeGameOn: true });

const live = { timeout: 20_000 };

// tallBox: the control before the bar is taller than the bar (the Console's
// game log), so the page stays at its top, where the bar lies over its foot.
async function tabsClearOf(page: Page, bar: Locator, tallBox = false) {
  await expect(bar).toBeVisible();
  const placed = await bar.evaluate((barEl, tallBox) => {
    const tabbable = [...document.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex="0"]',
    )].filter((el) => el.checkVisibility({ visibilityProperty: true }) && !barEl.contains(el));
    // A control in another sticky box (Generate's preview column) never passes under the bar.
    const inSticky = (el: Element) => {
      for (let a = el.parentElement; a; a = a.parentElement) if (getComputedStyle(a).position === "sticky") return true;
      return false;
    };
    const room = barEl.getBoundingClientRect().height - 8;
    // The controls drawn above the bar's own place, in the order they are
    // drawn. The Snapshots bar comes first in the code but is drawn last.
    const top = (el: Element) => el.getBoundingClientRect().top + window.scrollY;
    const stuck = (barEl as HTMLElement).style.position;
    (barEl as HTMLElement).style.position = "static";
    const barTop = top(barEl);
    (barEl as HTMLElement).style.position = stuck;
    // Only a control in the bar's columns can pass under it; a side column's
    // links (a world's settings sections) sit beside the bar, never behind it.
    const bx = barEl.getBoundingClientRect();
    const across = (el: Element) => {
      const r = el.getBoundingClientRect();
      return r.left < bx.right && r.right > bx.left;
    };
    const before = tabbable.filter((el) => top(el) < barTop && !inSticky(el) && across(el)).sort((a, b) => top(a) - top(b));
    const fits = before.filter((el) => el.getBoundingClientRect().height <= room);
    const target = tallBox ? before[before.length - 1] : fits[fits.length - 1];
    if (!target) return { sticky: false, under: false, found: false };
    if (!tallBox) {
      // The last control that fits behind the bar, drawn 4 px under its top.
      // The bar's own place is further down, so the bar is stuck over it.
      window.scrollBy(0, target.getBoundingClientRect().top - (window.innerHeight - barEl.getBoundingClientRect().height + 4));
      window.scrollBy(0, target.getBoundingClientRect().top - (barEl.getBoundingClientRect().top + 4));
    } else {
      window.scrollTo(0, 0);
    }
    const b = barEl.getBoundingClientRect();
    const r = target.getBoundingClientRect();
    target.setAttribute("data-under-bar", "");
    // Focus the control before it without scrolling, so Tab is what moves the page.
    tabbable[tabbable.indexOf(target) - 1].focus({ preventScroll: true });
    return { sticky: getComputedStyle(barEl).position === "sticky", under: r.top < b.bottom && r.bottom > b.top && r.left < b.right && r.right > b.left, found: true };
  }, tallBox);
  expect(placed).toEqual({ sticky: true, under: true, found: true });
  await page.keyboard.press("Tab");
  const target = page.locator("[data-under-bar]");
  await expect(target).toBeFocused();
  const gap = await target.evaluate((el) => {
    const bar = document.querySelector("[data-bar-under-test]")!;
    return bar.getBoundingClientRect().top - el.getBoundingClientRect().bottom;
  });
  expect(gap, "the focused control ends above the bar's top edge").toBeGreaterThanOrEqual(-0.5);
}

async function markBar(bar: Locator) {
  await bar.evaluate((el) => el.setAttribute("data-bar-under-test", ""));
  return bar;
}

test("Generate's action bar never covers the focused control", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await openNewMap(page);
  await tabsClearOf(page, await markBar(page.locator(".generate > .form-foot")));
});

test("step 2's footer on the Mods tab never covers the focused control", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/generate");
  await page.locator("#generate-name").fill("Footer");
  await page.locator("#generate-button").click();
  await expect(page).toHaveURL(/\/worlds\/footer\/mods/);
  await page.setViewportSize({ width: 320, height: 480 });
  await tabsClearOf(page, await markBar(page.locator(".form-foot:has(#flow-back)")));
});

test("a settings save bar never covers the focused control", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  // Players and access is the longest section, so its save bar is stuck over
  // its controls even on a desktop window.
  await page.goto("/worlds/base/settings?section=players");
  await tabsClearOf(page, await markBar(page.locator(".form-foot")));
});

test("the Snapshots selection bar never covers the focused control", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second/snapshots");
  for (let i = 1; i <= 8; i++) {
    await page.getByLabel("Label (optional)").fill(`Snapshot ${i}`);
    await page.getByRole("button", { name: "Take snapshot" }).click();
    await expect(page.locator("#toasts").getByText(`Done: Foreman took the snapshot "Snapshot ${i}".`)).toBeVisible();
  }
  await page.goto("/snapshots");
  await page.locator('input[name="snap"]').first().check();
  await tabsClearOf(page, await markBar(page.locator(".select-bar")));
});

test("the phone Console command bar never covers the focused control", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  test.skip((page.viewportSize()?.width ?? 1000) > 320, "the command bar sticks only on a phone (DESIGN 8.5)");
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
  await page.goto("/console");
  await tabsClearOf(page, await markBar(page.locator(".terminal .console-form")), true);
});

// In a short window the top bar scrolls with the page, so it can never lie
// over a control reached with Shift+Tab: scrolled away, a focused field is
// fully in view (WCAG 2.4.11, DESIGN 4 and 7, "The top bar").
test("the top bar never covers a control reached with Shift+Tab", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  test.skip((page.viewportSize()?.width ?? 0) < 640, "a phone's foot bar is checked by the tests above");
  // Step 1 of Generate is short, so a low window gives it room to scroll.
  await page.setViewportSize({ width: page.viewportSize()!.width, height: 360 });
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/generate");
  const strip = page.locator("header.site");
  expect(await strip.evaluate((el) => getComputedStyle(el).position), "the bar is not held over the page").not.toMatch(/sticky|fixed/);
  const field = page.getByLabel("World name");
  await field.focus();
  await page.keyboard.press("Tab");
  await expect(field).not.toBeFocused();
  // Scroll so the field sits half above the window's top.
  const fieldTop = (await field.boundingBox())!.y;
  await page.evaluate((by) => window.scrollBy(0, by), fieldTop + 20);
  expect((await field.boundingBox())!.y, "the field starts above the window").toBeLessThan(0);

  await page.keyboard.press("Shift+Tab");
  await expect(field).toBeFocused();
  expect((await field.boundingBox())!.y, "the focused field is in view").toBeGreaterThanOrEqual(0);
  // Nothing is drawn over the field's top edge, its middle or its end: what
  // a point there hits is the field itself.
  const covered = await field.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return [r.left + 4, r.left + r.width / 2, r.right - 4].flatMap((x) => {
      const hit = document.elementFromPoint(x, r.top + 2);
      return hit === el || el.contains(hit) ? [] : [`${Math.round(x)}: ${hit?.tagName}.${hit?.className}`];
    });
  });
  expect(covered, "the focused field's top edge is not covered").toEqual([]);
});

// Where the top bar is pinned (at least 64rem wide and 40rem tall, and one
// row), a control reached with Shift+Tab stops below it, and every part that
// sticks to the window's top sticks below it (WCAG 2.4.11; DESIGN 4 and 7,
// "The top bar").
test("where the top bar is pinned, focus and the sticky parts stay below it", async ({ page, foreman, fakeGame }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/generate");
  const bar = page.locator("header.site");
  await expect.poll(() => bar.evaluate((el) => getComputedStyle(el).position)).toBe("sticky");
  // Room below the form to scroll it well up under the bar.
  await page.evaluate(() => document.querySelector("main")!.insertAdjacentHTML("beforeend", '<div style="block-size: 200vh"></div>'));
  const field = page.getByLabel("World name");
  await field.focus();
  await page.keyboard.press("Tab");
  await expect(field).not.toBeFocused();
  const fieldTop = (await field.boundingBox())!.y;
  await page.evaluate((by) => window.scrollBy(0, by), fieldTop - 10);
  const barBottom = (await bar.boundingBox())!;
  expect(barBottom.y, "the bar stays at the window's top").toBe(0);
  expect((await field.boundingBox())!.y, "the field is under the bar").toBeLessThan(barBottom.height);

  await page.keyboard.press("Shift+Tab");
  await expect(field).toBeFocused();
  expect((await field.boundingBox())!.y, "the focused field starts below the bar").toBeGreaterThanOrEqual(barBottom.height);
  const covered = await field.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return [r.left + 4, r.left + r.width / 2, r.right - 4].flatMap((x) => {
      const hit = document.elementFromPoint(x, r.top + 2);
      return hit === el || el.contains(hit) ? [] : [`${Math.round(x)}: ${hit?.tagName}.${hit?.className}`];
    });
  });
  expect(covered, "the focused field's top edge is not covered").toEqual([]);

  // Each part that sticks to the top keeps below the bar.
  const under = await page.evaluate((h) => {
    return [...document.querySelectorAll<HTMLElement>("main *")]
      .filter((el) => getComputedStyle(el).position === "sticky" && getComputedStyle(el).top !== "auto")
      .filter((el) => parseFloat(getComputedStyle(el).top) < h)
      .map((el) => `${el.tagName}.${el.className}: top ${getComputedStyle(el).top}`);
  }, barBottom.height);
  expect(under).toEqual([]);
});

// The bar is pinned only where it fits with room to spare: a narrow window
// (its menu wraps), a short one, or a bar that wraps anyway (a long language,
// large text) has it scroll with the page (WCAG 1.4.10; DESIGN 7, "The top bar").
test("the top bar scrolls with the page when the window is narrow or short, or the bar wraps", async ({ page }) => {
  await createAdmin(page);
  const bar = page.locator("header.site");
  const position = () => bar.evaluate((el) => getComputedStyle(el).position);
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.goto("/");
  await expect.poll(position).toBe("sticky");
  await page.setViewportSize({ width: 1023, height: 720 });
  await expect.poll(position, "narrower than 64rem").not.toMatch(/sticky|fixed/);
  await page.setViewportSize({ width: 1280, height: 639 });
  await expect.poll(position, "shorter than 40rem").not.toMatch(/sticky|fixed/);
  await page.setViewportSize({ width: 1280, height: 720 });
  await expect.poll(position).toBe("sticky");
  // A bar grown past one row, as a wrap would make it.
  await bar.evaluate((el) => (el.style.minBlockSize = "7rem"));
  await expect.poll(position, "taller than one row").not.toMatch(/sticky|fixed/);
  await expect(page.locator("html")).toHaveAttribute("data-bar-tall", "");
  // And the page's top scroll padding drops back to the small gap.
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).scrollPaddingTop)).toBe("12px");
});
