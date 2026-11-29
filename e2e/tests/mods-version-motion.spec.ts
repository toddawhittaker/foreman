import { test, expect, checkPage, setUpModsWorld, version20, planRow } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 8.11, Motion; decision (2026-11-28), issue #1024: on the mod plan
// review, choosing another release can bring a dependency offer in or take
// one out, which moves the rows, steps and buttons after it. They ease to
// their new place over 330 ms with a transform only (decision 2026-11-29);
// a new row fades and slides in, and one that goes fades out. The chosen list keeps its place in the window and its focus.
// Under reduced motion all of it lands at once. A tick still moves nothing
// (mods-review-layout.spec.ts); one that brings an offer in eases it
// (list-motion.spec.ts).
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
  durations: number[];
  focused: string;
  topBefore: number;
  topAfter: number;
  leftBefore: number;
  leftAfter: number;
  leftSettled: number;
  held: string;
  unkeyed: string[];
  doubled: string[];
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
      // The parts listmotion.js measures on this page, as it lists them.
      const parts = [
        "#mod-plan > :not(section)",
        ".confirm__main > :not(fieldset)",
        ".confirm__main fieldset > :not(input)",
        ".confirm__side > :not(ol)",
        "ol.plan-steps > li",
        ".confirm__act > :not(.actions)",
        ".confirm__act > .actions > *",
        ".confirm__changes > :not(dl, details, noscript)",
        ".plan-groups dt",
        ".plan-row",
        ".confirm__changes>details>summary",
        ".form-foot > *",
      ].join(", ");
      const tracked = () =>
        [...document.querySelectorAll<HTMLElement>(parts)].filter((el) => {
          const r = el.getBoundingClientRect();
          return r.width || r.height;
        });
      const key = (el: HTMLElement) => el.dataset.flip || el.id;
      const boxes = () => tracked().map((el) => ({ key: key(el), x: el.getBoundingClientRect().left, y: el.getBoundingClientRect().top }));
      // Every part is keyed, and by a key no other part has, so none is paired by its words.
      const keys = () => tracked().map(key);
      const unkeyed = tracked()
        .filter((el) => !key(el))
        .map((el) => el.outerHTML.slice(0, 80));
      // Only the script's own animations count, not a colour's transition.
      const scripted = () => document.getAnimations().filter((a) => a.constructor === Animation);
      const select = document.getElementById(id) as HTMLSelectElement;
      select.focus();
      const before = boxes();
      const topBefore = select.getBoundingClientRect().top;
      const leftBefore = select.getBoundingClientRect().left;
      const swapped = new Promise((r) => window.addEventListener("htmx:afterSwap", r, { once: true }));
      select.value = value;
      select.dispatchEvent(new Event("change", { bubbles: true }));
      await swapped;
      // A part counts as eased only when it is itself an animation's target.
      const running = scripted().map((a) => (a.effect as KeyframeEffect).target as Element);
      const moving = tracked()
        .filter((el) => running.includes(el))
        .map(key);
      const list = document.getElementById(id)!;
      const held = key(tracked().find((el) => el.contains(list))!);
      const leftAfter = list.getBoundingClientRect().left;
      const doubled = keys().filter((k, i, all) => k && all.indexOf(k) !== i);
      const count = running.length;
      const durations = scripted().map((a) => (a.effect as KeyframeEffect).getTiming().duration as number);
      const focused = document.activeElement?.id ?? "";
      const topAfter = document.getElementById(id)!.getBoundingClientRect().top;
      const settled = boxes();
      await new Promise((r) => setTimeout(r, 500));
      const now = document.getElementById(id)!.getBoundingClientRect();
      const doc = document.documentElement;
      return {
        before,
        final: boxes(),
        moving,
        scripted: count,
        durations,
        focused,
        topBefore,
        topAfter,
        leftBefore,
        leftAfter,
        leftSettled: now.left,
        held,
        unkeyed,
        doubled,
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
  expect(r.unkeyed, `${label}: parts with no key`).toEqual([]);
  expect(r.doubled, `${label}: keys met twice`).toEqual([]);
  const was = new Map(r.before.map((b) => [b.key, b]));
  let moved = 0;
  for (const b of r.final) {
    // The row holding the list in use is checked by expectListKept.
    if (b.key === r.held) continue;
    const old = was.get(b.key);
    // A part that is new, or that moved in the window, is animating right after the swap.
    if (!old || !near(old, b)) {
      moved++;
      expect(r.moving, `${label}: ${b.key} ${old ? `moved from ${JSON.stringify(old)} to ${JSON.stringify(b)}` : "came in"} without easing`).toContain(b.key);
    }
  }
  expect(moved, `${label}: something moved`).toBeGreaterThan(0);
  // Each slide and fade takes 330 ms (decision 2026-11-29).
  for (const d of r.durations) expect(d, `${label}: duration`).toBe(330);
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

function expectListKept(r: Result, id: string, label: string, sideways: boolean) {
  expect(r.focused, label).toBe(id);
  // The row holding the list in use never slides: it is where it lands from
  // the swap on.
  expect(r.moving, `${label}: the list's row slides`).not.toContain(r.held);
  expect(r.leftAfter, `${label}: the list slides sideways`).toBeCloseTo(r.leftSettled, 1);
  // It keeps its column unless the choices column came or went and the
  // columns flipped (DESIGN 8.11); then it is there at once.
  if (!sideways) expect(r.leftAfter, `${label}: the list moved sideways`).toBeCloseTo(r.leftBefore, 1);
  // The chosen list stays where it was in the window, unless the page is at
  // an end and cannot scroll further; then it is still in view.
  if (Math.abs(r.topAfter - r.topBefore) > 0.5) {
    expect(r.atEnd, `${label}: list moved ${r.topAfter - r.topBefore} px`).toBe(true);
    expect(r.inView, label).toBe(true);
  }
}

const cases = [
  { mod: "fp-main", what: "an offer column that stays", flips: false },
  { mod: "fp-flat", what: "the choices column coming and going", flips: true },
];

for (const { mod, what, flips } of cases) {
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
    expectListKept(out, id!, "taken out", flips);
    // A screen reader hears which offer went (DESIGN 8.11).
    await expect(page.locator("#announcer")).toContainText(/No longer offered: [^.]*fp-rec/i);

    const back = await choose(page, id!, "");
    await expect(rec).toBeChecked();
    await expect(planRow(page, "fp-rec")).toContainText("(recommended by");
    expectEased(back, "brought back");
    expect(back.moving, "the new offer slides in").toContain("offer-" + (await rec.getAttribute("id")));
    expectListKept(back, id!, "brought back", flips);
    await expect(page.locator(`#${id}`)).toBeFocused();
    await expect(page.locator("#announcer")).toContainText(/Now offered: [^.]*fp-rec[^.]* \(recommended, ticked\)/i);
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
    expectListKept(out, id!, "taken out", flips);

    const back = await choose(page, id!, "");
    await expect(rec).toBeChecked();
    expectAtOnce(back, "brought back");
    expectListKept(back, id!, "brought back", flips);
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
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => document.getAnimations().filter((a) => a.constructor === Animation).length)).toBe(0);
  const transforms = await page.locator("#mod-plan [data-flip], #mod-plan [id]").evaluateAll((els) => els.map((el) => getComputedStyle(el).transform));
  for (const t of transforms) expect(t).toBe("none");
  await expect(version).toBeFocused();
});
