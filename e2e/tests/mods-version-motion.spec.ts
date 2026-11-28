import { test, expect, checkPage, setUpModsWorld, version20, planRow } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 8.11, Motion; decision (2026-11-28), issue #1024: on the mod plan
// review, choosing another release can bring a dependency offer in or take
// one out, which moves the rows, steps and buttons after it. They ease to
// their new place over 150 ms with a transform only; a new row fades and
// slides in. The chosen list keeps its place in the window and its focus.
// Under reduced motion all of it lands at once. A tick still moves nothing
// (mods-review-layout.spec.ts).
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };

test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
  const portal = fakePortal!;
  await portal.add("fp-rec", "1.0.0");
  await portal.add("fp-opt", "1.0.0");
  // 2.0.0 recommends fp-rec; 1.0.0 does not. fp-main always offers fp-opt.
  await portal.add("fp-main", "1.0.0", ["base >= 2.0", "? fp-opt"]);
  await portal.add("fp-main", "2.0.0", ["base >= 2.0", "? fp-opt", "+ fp-rec"]);
  // fp-flat 1.0.0 offers nothing, so its plan has no choices column at all.
  await portal.add("fp-flat", "1.0.0", ["base >= 2.0"]);
  await portal.add("fp-flat", "2.0.0", ["base >= 2.0", "+ fp-rec"]);
  await setUpModsWorld(page, foreman, fakeGame!, world);
});

type Box = { key: string; x: number; y: number };
type Result = {
  before: Box[];
  final: Box[];
  moving: string[];
  scripted: number;
  focused: string;
  topBefore: number;
  topAfter: number;
  atEnd: boolean;
  inView: boolean;
  left: number;
  settled: Box[];
  transforms: string[];
};

// Chooses a release in the list with this id from inside the page and reads,
// in the same task as the swap, which parts are animating; then, once every
// slide has had time to end, where each part ends.
function choose(page: Page, id: string, value: string): Promise<Result> {
  return page.evaluate(
    async ({ id, value }) => {
      const tracked = () => [...document.querySelectorAll<HTMLElement>("#mod-plan [data-flip], .confirm__act .actions > *")];
      const key = (el: HTMLElement) => el.dataset.flip || el.id || el.textContent!.trim();
      const boxes = () =>
        tracked()
          .map((el) => ({ el, r: el.getBoundingClientRect() }))
          .filter(({ r }) => r.width || r.height)
          .map(({ el, r }) => ({ key: key(el), x: r.left, y: r.top }));
      // Only the script's own animations count, not a colour's transition.
      const scripted = () => document.getAnimations().filter((a) => a.constructor === Animation);
      const select = document.getElementById(id) as HTMLSelectElement;
      select.focus();
      const before = boxes();
      const topBefore = select.getBoundingClientRect().top;
      const swapped = new Promise((r) => window.addEventListener("htmx:afterSwap", r, { once: true }));
      select.value = value;
      select.dispatchEvent(new Event("change", { bubbles: true }));
      await swapped;
      const running = scripted().map((a) => (a.effect as KeyframeEffect).target as Element);
      const moving = tracked()
        .filter((el) => running.some((t) => t.contains(el)))
        .map(key);
      const count = running.length;
      const focused = document.activeElement?.id ?? "";
      const topAfter = document.getElementById(id)!.getBoundingClientRect().top;
      const settled = boxes();
      await new Promise((r) => setTimeout(r, 400));
      const now = document.getElementById(id)!.getBoundingClientRect();
      const doc = document.documentElement;
      return {
        before,
        final: boxes(),
        moving,
        scripted: count,
        focused,
        topBefore,
        topAfter,
        atEnd: scrollY <= 0 || scrollY + innerHeight >= doc.scrollHeight - 1,
        inView: now.top >= 0 && now.bottom <= innerHeight,
        left: scripted().length,
        settled,
        transforms: tracked().map((el) => getComputedStyle(el).transform),
      };
    },
    { id, value },
  );
}

const near = (a: Box, b: Box) => Math.abs(a.x - b.x) < 0.5 && Math.abs(a.y - b.y) < 0.5;

function expectEased(r: Result, label: string) {
  const was = new Map(r.before.map((b) => [b.key, b]));
  let moved = 0;
  for (const b of r.final) {
    const old = was.get(b.key);
    // A part that is new, or that moved in the window, is animating right after the swap.
    if (!old || !near(old, b)) {
      moved++;
      expect(r.moving, `${label}: ${b.key} ${old ? `moved from ${JSON.stringify(old)} to ${JSON.stringify(b)}` : "came in"} without easing`).toContain(b.key);
    }
  }
  expect(moved, `${label}: something moved`).toBeGreaterThan(0);
  // Every slide has ended, each part at its final box with no transform left.
  expect(r.left, label).toBe(0);
  for (const t of r.transforms) expect(t, label).toBe("none");
}

function expectAtOnce(r: Result, label: string) {
  expect(r.scripted, label).toBe(0);
  expect(r.moving, label).toEqual([]);
  // The boxes right after the swap are the final ones.
  expect(r.final, label).toEqual(r.settled);
}

function expectListKept(r: Result, id: string, label: string) {
  expect(r.focused, label).toBe(id);
  // The chosen list stays where it was in the window, unless the page is at
  // an end and cannot scroll further; then it is still in view.
  if (Math.abs(r.topAfter - r.topBefore) > 0.5) {
    expect(r.atEnd, `${label}: list moved ${r.topAfter - r.topBefore} px`).toBe(true);
    expect(r.inView, label).toBe(true);
  }
}

const cases = [
  { mod: "fp-main", what: "an offer column that stays" },
  { mod: "fp-flat", what: "the choices column coming and going" },
];

for (const { mod, what } of cases) {
  test(`a version change that takes an offer out and brings it back eases what moves (${what})`, { tag: "@looks" }, async ({ page }) => {
    await page.goto(`/worlds/base/mods/plan?kind=install&name=${mod}`);
    const id = await page.getByLabel(`Version of ${mod}`).getAttribute("id");
    const rec = page.getByRole("checkbox", { name: `fp-rec recommended by ${mod}` });
    await expect(rec).toBeChecked();
    await page.locator(`#${id}`).evaluate((el) => el.scrollIntoView({ block: "center" }));

    const out = await choose(page, id!, "1.0.0");
    await expect(rec).toHaveCount(0);
    await expect(planRow(page, "fp-rec")).toHaveCount(0);
    expectEased(out, "taken out");
    expectListKept(out, id!, "taken out");

    const back = await choose(page, id!, "");
    await expect(rec).toBeChecked();
    await expect(planRow(page, "fp-rec")).toContainText("(recommended by");
    expectEased(back, "brought back");
    expect(back.moving, "the new offer slides in").toContain("offer-" + (await rec.getAttribute("id")));
    expectListKept(back, id!, "brought back");
    await expect(page.locator(`#${id}`)).toBeFocused();
    await checkPage(page);
  });

  test(`under reduced motion a version change lands at once (${what})`, { tag: "@looks" }, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto(`/worlds/base/mods/plan?kind=install&name=${mod}`);
    const id = await page.getByLabel(`Version of ${mod}`).getAttribute("id");
    const rec = page.getByRole("checkbox", { name: `fp-rec recommended by ${mod}` });
    await expect(rec).toBeChecked();
    await page.locator(`#${id}`).evaluate((el) => el.scrollIntoView({ block: "center" }));

    const out = await choose(page, id!, "1.0.0");
    await expect(rec).toHaveCount(0);
    expectAtOnce(out, "taken out");
    expectListKept(out, id!, "taken out");

    const back = await choose(page, id!, "");
    await expect(rec).toBeChecked();
    expectAtOnce(back, "brought back");
    expectListKept(back, id!, "brought back");
    await checkPage(page);
  });
}

// htmx readies a swapped-in control when the swap settles, 20 ms on; a
// change before that is not sent, with or without the slides.
const settled = (page: Page) => expect(page.locator("#mod-plan")).not.toHaveClass(/htmx-settling/);

// Several quick choices still end with every part in place.
test("quick version changes still end in place", async ({ page }) => {
  await page.goto("/worlds/base/mods/plan?kind=install&name=fp-main");
  const version = page.getByLabel("Version of fp-main");
  const rec = page.getByRole("checkbox", { name: "fp-rec recommended by fp-main" });
  await version.focus();
  // Each choice waits only for its swap, not for the slides, so the next
  // swap comes while the last one's parts are still moving.
  for (let i = 0; i < 2; i++) {
    await version.selectOption("1.0.0");
    await expect(rec).toHaveCount(0);
    await settled(page);
    await version.selectOption("");
    await expect(rec).toBeChecked();
    await settled(page);
  }
  await page.waitForTimeout(400);
  expect(await page.evaluate(() => document.getAnimations().filter((a) => a.constructor === Animation).length)).toBe(0);
  const transforms = await page.locator("#mod-plan [data-flip], .confirm__act .actions > *").evaluateAll((els) => els.map((el) => getComputedStyle(el).transform));
  for (const t of transforms) expect(t).toBe("none");
  await expect(version).toBeFocused();
});
