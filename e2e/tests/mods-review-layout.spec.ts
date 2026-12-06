import { test, expect, checkPage, setUpModsWorld, version20, doneBox, live, pickLanguage } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 8.11, SPEC 9.2: the mod plan review's layout. One column reads the
// choices, then the steps, then the buttons, then the changes. On a wide screen
// the choices, steps and buttons stack in that order in the first column and
// the changes hold the second, with or without choices. A tick grows only the
// changes, which come after every control, so no tick box, step or button
// moves at any width.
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

// Where each tick box, step and button sits on the page, not in the window, so a scroll is no move.
async function boxes(page: Page) {
  return page.locator(".plan-offer input[type=checkbox], ol.plan-steps > li, .confirm__act a, .confirm__act button").evaluateAll((els) =>
    els.map((el) => {
      const r = el.getBoundingClientRect();
      return { x: r.x + scrollX, y: r.y + scrollY };
    }),
  );
}

async function noHorizontalScroll(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
}

test("the choices lead; the steps, the buttons and the changes follow, the changes beside them on a wide screen", { tag: "@looks" }, async ({ page }) => {
  await page.goto(plan);
  await expect(page.getByRole("button", { name: "Install 1 mod and 1 recommended" })).toBeVisible();
  const choices = await box(page, "#plan-recommended");
  const will = await box(page, "#plan-steps");
  const last = await box(page, "ol.plan-steps > li:last-child");
  const act = await box(page, ".confirm__act");
  const changes = await box(page, "#plan-changes");
  const groups = await box(page, ".plan-groups");
  // In every layout the buttons sit under the last step.
  expect(act.y).toBeGreaterThanOrEqual(last.y + last.height);
  if ((page.viewportSize()?.width ?? 0) >= 1200) {
    // The choices, steps and buttons share the first column; the changes are in the second, level with the choices.
    expect(Math.abs(choices.x - will.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(act.x - will.x)).toBeLessThanOrEqual(1);
    expect(choices.y + choices.height).toBeLessThanOrEqual(will.y);
    expect(act.x + act.width).toBeLessThanOrEqual(groups.x);
    expect(Math.abs(changes.y - choices.y)).toBeLessThanOrEqual(2);
  } else {
    // One column: choices, then steps, then the buttons, then the changes.
    expect(choices.y + choices.height).toBeLessThanOrEqual(will.y);
    expect(act.y + act.height).toBeLessThanOrEqual(changes.y);
  }
  await noHorizontalScroll(page);
  await checkPage(page);
});

// DESIGN 7.1: on a wide screen Cancel and the install button share one row in
// the controls' column, in the longer German and Russian labels too.
test("on a wide screen Cancel and Install share one row in every language", { tag: "@looks" }, async ({ page }, info) => {
  test.skip(info.project.name.startsWith("phone"), "the wide layout only");
  await page.setViewportSize({ width: 1280, height: 800 });
  for (const lang of ["en", "de", "ru"]) {
    if (lang !== "en") await pickLanguage(page, lang);
    await page.goto(plan);
    const apply = (await page.locator("#act-apply").boundingBox())!;
    const cancel = (await page.locator('[data-flip="plan-cancel"]').boundingBox())!;
    const mid = (b: { y: number; height: number }) => b.y + b.height / 2;
    expect(Math.abs(mid(apply) - mid(cancel)), `${lang}: Cancel and Install on one row`).toBeLessThanOrEqual(2);
    expect(cancel.x + cancel.width, `${lang}: Cancel before Install`).toBeLessThanOrEqual(apply.x);
    const act = (await page.locator(".confirm__act").boundingBox())!;
    expect(apply.x + apply.width, `${lang}: Install inside its column`).toBeLessThanOrEqual(act.x + act.width + 1);
    await noHorizontalScroll(page);
  }
  await checkPage(page);
});

// SPEC 9.2: a ticked recommended mod is listed under Install, marked, and leaves the list when unticked.
test("a ticked recommended mod is listed under Install", async ({ page }) => {
  await page.goto(plan);
  const install = page.locator("#mod-plan .plan-groups > div", { has: page.locator("dt", { hasText: "Install" }) });
  const row = install.locator(".plan-row", { hasText: "fp-rec" });
  await expect(row).toContainText("(recommended by fp-main)");
  await page.getByRole("checkbox", { name: "fp-rec recommended by fp-main" }).uncheck();
  await expect(page.getByRole("button", { name: "Install 1 mod", exact: true })).toBeVisible();
  await expect(row).toHaveCount(0);
  await page.getByRole("checkbox", { name: "fp-rec recommended by fp-main" }).check();
  await expect(row).toContainText("(recommended by fp-main)");
  await checkPage(page);
});

test("ticking and unticking an offer moves no tick box, step or button", { tag: "@looks" }, async ({ page }) => {
  for (const width of [320, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(plan);
    await expect(ticks(page)).toHaveCount(3);
    const before = await boxes(page);
    expect(before.length).toBeGreaterThan(5);
    const same = async (label: string) => {
      const after = await boxes(page);
      expect(after.length, label).toBe(before.length);
      for (let i = 0; i < before.length; i++) {
        expect(Math.abs(after[i].x - before[i].x), `${label} at ${width} px, box ${i}`).toBeLessThanOrEqual(0.5);
        expect(Math.abs(after[i].y - before[i].y), `${label} at ${width} px, box ${i}`).toBeLessThanOrEqual(0.5);
      }
    };
    const opt = page.getByRole("checkbox", { name: "fp-opt offered by fp-main" });
    const two = page.getByRole("checkbox", { name: "fp-opt-two offered by fp-main" });
    await opt.check();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt" }).first()).toContainText("offered by fp-main");
    await two.check();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt-two" })).toContainText("offered by fp-main");
    await same("after ticking");
    await two.uncheck();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt-two" })).toHaveCount(0);
    await opt.uncheck();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "offered by fp-main" })).toHaveCount(0);
    await same("after unticking");
    await noHorizontalScroll(page);
  }
  await checkPage(page);
});

// Decision 6 (fixes 21), DESIGN 8.11: nothing above the changes moves at any
// frame of a tick's redraw, not only once it settles. A sampler in the page
// reads the steps' and buttons' places every frame and after every change to
// the page, while the redraw swaps the plan in. The world first gets a mod
// change, so the next plan keeps that snapshot and its step names a time: a
// time the page puts in local words, which are longer than the server's.
test("a tick's redraw moves no step or button at any frame", { tag: "@looks" }, async ({ page, fakePortal }) => {
  await fakePortal!.add("fp-first", "1.0.0", ["base >= 2.0"]);
  await page.goto("/worlds/base/mods/plan?kind=install&name=fp-first");
  await page.getByRole("button", { name: "Install 1 mod" }).click();
  await expect(page).toHaveURL("/");
  await expect(doneBox(page)).toContainText("Installed fp-first in Base.", live);
  // The page's clock stands still ten minutes on, so the time's age reads the
  // same before and after the redraw.
  await page.clock.setFixedTime(Date.now() + 10 * 60_000);
  for (const width of [320, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(plan);
    await expect(ticks(page)).toHaveCount(3);
    await expect(steps(page).filter({ hasText: "Keep the snapshot from" })).toContainText("(10 minutes ago)");
    await page.evaluate(() => {
      const w = window as unknown as { samples: number[][]; stopSampling: () => void };
      const read = () =>
        [...document.querySelectorAll("#plan-steps, ol.plan-steps > li, .confirm__act a, .confirm__act button")].map(
          (el) => el.getBoundingClientRect().top + scrollY,
        );
      w.samples = [read()];
      let on = true;
      const frame = () => {
        if (!on) return;
        w.samples.push(read());
        requestAnimationFrame(frame);
      };
      requestAnimationFrame(frame);
      const watch = new MutationObserver(() => w.samples.push(read()));
      watch.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true });
      w.stopSampling = () => {
        on = false;
        watch.disconnect();
      };
    });
    const opt = page.getByRole("checkbox", { name: "fp-opt offered by fp-main" });
    await opt.check();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-opt" }).first()).toContainText("offered by fp-main");
    await opt.uncheck();
    await expect(page.locator("#mod-plan .plan-row", { hasText: "offered by fp-main" })).toHaveCount(0);
    // Let the settle step and a few frames after it pass.
    await page.evaluate(() => new Promise((r) => setTimeout(r, 300)));
    const samples = await page.evaluate(() => {
      const w = window as unknown as { samples: number[][]; stopSampling: () => void };
      w.stopSampling();
      return w.samples;
    });
    const first = samples[0];
    expect(first.length).toBeGreaterThan(4);
    expect(samples.length).toBeGreaterThan(10);
    for (const [n, s] of samples.entries()) {
      expect(s.length, `${width} px, sample ${n}`).toBe(first.length);
      for (let i = 0; i < first.length; i++) {
        expect(Math.abs(s[i] - first[i]), `${width} px, sample ${n} of ${samples.length}, element ${i}`).toBeLessThanOrEqual(0.5);
      }
    }
  }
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
    await expect(page.locator("#mod-plan .plan-row", { hasText: "fp-rec" })).toContainText("recommended by fp-main");
    await page.screenshot({ path: `../screenshots/review-layout-${width}.png`, fullPage: true });
  }
});
