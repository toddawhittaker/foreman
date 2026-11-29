import { test, expect, checkPage, setUpModsWorld, showModsView, version20, motionDone } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 6, Motion; decision (2026-11-29): a list that changes in place
// (an htmx swap, no page load) eases what it shifts. The parts after a
// change slide to their new place with a transform only, a new part fades
// and slides in, one that goes fades out, all over 330 ms; under reduced
// motion it lands at once. The part that holds focus never slides. The
// projects run each case in both themes, at desktop and at 320 px.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };

test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
  const portal = fakePortal!;
  await portal.add("fp-core", "1.0.0");
  await portal.add("fp-lib", "1.0.0");
  await portal.add("fp-rails", "1.0.0", ["base >= 2.0", "fp-core", "fp-lib"]);
  await portal.add("fp-trains", "1.0.0", ["base >= 2.0", "fp-core"]);
  for (const n of ["fp-rail-a", "fp-rail-b", "fp-rail-c"]) await portal.add(n, "1.0.0");
  // fp-opt, offered by fp-main, recommends fp-lane: ticking it brings a new offer in.
  await portal.add("fp-lane", "1.0.0");
  await portal.add("fp-opt", "1.0.0", ["base >= 2.0", "+ fp-lane"]);
  await portal.add("fp-main", "1.0.0", ["base >= 2.0", "? fp-opt"]);
  await setUpModsWorld(page, foreman, fakeGame!, world);
});

// What a change does: a click, or text typed into a box.
type Act = { click: string } | { type: string; text: string };
type Result = {
  scripted: number;
  durations: number[];
  moved: string[];
  unkeyed: string[];
  eased: string[];
  came: string[];
  gone: string[];
  ghosts: number;
  held: string[];
  heldMoves: boolean;
  focused: string;
  left: number;
  ghostsLeft: number;
  transforms: string[];
};

// Makes the change from inside the page and reads, in the same task as the
// swap, which parts are animating; then, once every slide has had time to
// end, where each part ends. parts lists the parts of the list that is
// swapped, as listmotion.js does, plus what is around it.
function change(page: Page, zone: string, parts: string, act: Act): Promise<Result> {
  return page.evaluate(
    async ({ zone, parts, act }) => {
      const tracked = () =>
        [...document.querySelectorAll<HTMLElement>(parts)].filter((el) => {
          const r = el.getBoundingClientRect();
          return (r.width || r.height) && !el.matches(".visually-hidden") && !el.closest("[data-ghost]");
        });
      const own = (el: HTMLElement) => el.dataset.flip || el.id;
      // A part is known by its key and the keys of the parts that hold it.
      const key = (el: HTMLElement, all: HTMLElement[]) => {
        const path = [own(el)];
        for (let up = el.parentElement; up; up = up.parentElement) if (all.includes(up)) path.unshift(own(up));
        return path.join("/");
      };
      const boxes = () => {
        const all = tracked();
        // In the window and on the page: a scroll moves a part in the one only.
        return new Map(
          all.map((el) => {
            const r = el.getBoundingClientRect();
            return [key(el, all), { left: r.left, top: r.top, pageLeft: r.left + scrollX, pageTop: r.top + scrollY }];
          }),
        );
      };
      const unkeyed = tracked()
        .filter((el) => !own(el))
        .map((el) => el.outerHTML.slice(0, 80));
      // Where each part shows as the reply is swapped in: a change can show
      // it is working first (modsearch.js), which is not the list's move.
      let before = boxes();
      const isZone = (e: Event) => (e as CustomEvent).detail.target?.id === zone;
      document.addEventListener("htmx:beforeSwap", function seen(e) {
        if (!isZone(e)) return;
        document.removeEventListener("htmx:beforeSwap", seen);
        before = boxes();
      });
      const scripted = () => document.getAnimations().filter((a) => a.constructor === Animation);
      const swapped = new Promise((r) =>
        window.addEventListener("htmx:afterSwap", function seen(e) {
          if (!isZone(e)) return;
          window.removeEventListener("htmx:afterSwap", seen);
          r(null);
        }),
      );
      if ("click" in act) (document.querySelector(act.click) as HTMLElement).click();
      else {
        const box = document.querySelector(act.type) as HTMLInputElement;
        box.value = act.text;
        box.dispatchEvent(new Event("input", { bubbles: true }));
      }
      await swapped;
      const running = scripted();
      const targets = running.map((a) => (a.effect as KeyframeEffect).target as HTMLElement);
      const now = tracked();
      const nowKeys = new Map(now.map((el) => [el, key(el, now)]));
      const eased = now.filter((el) => targets.includes(el)).map((el) => nowKeys.get(el)!);
      const ghosts = document.querySelectorAll("[data-ghost]").length;
      // Focus lands when the swap settles.
      await new Promise((r) => setTimeout(r, 60));
      const focus = document.activeElement as HTMLElement | null;
      // Every part that holds focus, the list it is in too, lands at once.
      const holders = now.filter((el) => focus && focus !== document.body && el.contains(focus));
      await new Promise((r) => setTimeout(r, 500));
      const after = boxes();
      type Box = { left: number; top: number; pageLeft: number; pageTop: number };
      // A part has moved when it is not where it showed in the window, nor
      // on the page: focus that scrolls the page moves no part, and the list
      // keeping the control in use in the window moves only what it slides.
      const near = (a: Box, b: Box) =>
        (Math.abs(a.left - b.left) < 0.5 && Math.abs(a.top - b.top) < 0.5) || (Math.abs(a.pageLeft - b.pageLeft) < 0.5 && Math.abs(a.pageTop - b.pageTop) < 0.5);
      // A part counts as moved when its box is not where it showed, and it
      // is not inside a part that moved with it or came in.
      const moved: string[] = [];
      const came: string[] = [];
      for (const [k, r] of after) {
        const old = before.get(k);
        const outer = [...after.keys()].find((o) => o !== k && k.startsWith(o + "/") && (!before.has(o) || !near(before.get(o)!, after.get(o)!)));
        if (outer) continue;
        if (!old) came.push(k);
        else if (!near(old, r)) moved.push(k);
      }
      const gone = [...before.keys()].filter((k) => !after.has(k) && ![...before.keys()].some((o) => o !== k && k.startsWith(o + "/") && !after.has(o)));
      return {
        scripted: running.length,
        durations: running.map((a) => (a.effect as KeyframeEffect).getTiming().duration as number),
        moved,
        unkeyed,
        eased,
        came,
        gone,
        ghosts,
        held: holders.map((el) => nowKeys.get(el)!),
        heldMoves: holders.some((el) => targets.includes(el)),
        focused: focus?.id ?? "",
        left: scripted().length,
        ghostsLeft: document.querySelectorAll("[data-ghost]").length,
        transforms: tracked().map((el) => getComputedStyle(el).transform),
      };
    },
    { zone, parts, act },
  );
}

function expectEased(r: Result, label: string) {
  expect(r.unkeyed, `${label}: parts with no key`).toEqual([]);
  expect(r.moved.length + r.came.length + r.gone.length, `${label}: something moved`).toBeGreaterThan(0);
  // Each part that moved or came in is itself an animation's target.
  for (const k of [...r.moved, ...r.came]) {
    if (r.held.includes(k)) continue;
    expect(r.eased, `${label}: ${k} jumped`).toContain(k);
  }
  // A part that went fades out where it was.
  if (r.gone.length) expect(r.ghosts, `${label}: ${r.gone.join(", ")} went at once`).toBeGreaterThan(0);
  for (const d of r.durations) expect(d, label).toBe(330);
  expect(r.heldMoves, `${label}: the part holding focus (${r.held}) slides`).toBe(false);
  // Every slide has ended, each part at its final box with no transform left.
  expect(r.left, label).toBe(0);
  expect(r.ghostsLeft, label).toBe(0);
  for (const t of r.transforms) expect(t, label).toBe("none");
}

function expectAtOnce(r: Result, label: string) {
  expect(r.scripted, label).toBe(0);
  expect(r.ghosts, label).toBe(0);
  expect(r.eased, label).toEqual([]);
}

const phone = (page: Page) => (page.viewportSize()?.width ?? 1280) < 1024;
// The Plan panel's parts (listmotion.js), and what is around it.
const panelParts = "#plan-panel > :not(details), #plan-list > :not(ul), .plan-tree__pick, .plan-tree__dep, .plan-tree__note, .plan-tree__warn, .hit, #results";
const resultParts = "#results > :not(.mod-found__list), .mod-found__list > :not(ul), .hit, #plan-panel";
const add = (name: string) => `#mod-${name}-hit .hit__form button`;
const remove = (name: string) => `#mod-${name}-unpick`;

async function findView(page: Page, query: string) {
  await page.goto("/worlds/base/mods");
  await showModsView(page, "find");
  await page.locator("#mod-search").fill(query);
  await expect(page.locator("#results-count")).toBeVisible();
  // htmx readies the swapped-in "+" when the swap settles; a click before
  // that would send the form without script.
  await expect(page.locator("#results")).not.toHaveClass(/htmx-settling/);
  await motionDone(page);
}

for (const reduced of [false, true]) {
  const how = reduced ? "under reduced motion lands at once" : "eases what it moves";
  const check = reduced ? expectAtOnce : expectEased;

  test(`the Plan panel ${how} when a mod is picked or taken out`, { tag: "@looks" }, async ({ page }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await findView(page, "fp-");
    // A first pick brings the list in, with what it needs under it.
    const first = await change(page, "plan-panel", panelParts, { click: add("fp-rails") });
    await expect(page.locator("#plan-panel")).toContainText("fp-lib");
    if (phone(page)) await page.locator("#plan-list").evaluate((d) => ((d as HTMLDetailsElement).open = true));
    check(first, "first pick");
    if (!reduced) expect(first.came.join(" "), "the pick fades in").toMatch(/pick-fp-rails/);
    // A second goes first, and the first slides down under it.
    const second = await change(page, "plan-panel", panelParts, { click: add("fp-trains") });
    await expect(page.locator(".plan-tree__pick")).toHaveCount(2);
    check(second, "second pick");
    if (!reduced) expect(second.moved.join(" "), "the older pick slides").toMatch(/pick-fp-rails/);
    await expect(page.locator(add("fp-trains")).or(page.locator("#mod-fp-trains-hit .plan-toggle"))).toBeFocused();
    // Taking the newer out fades it and slides the other up into its place.
    const out = await change(page, "plan-panel", panelParts, { click: remove("fp-trains") });
    await expect(page.locator(".plan-tree__pick")).toHaveCount(1);
    check(out, "taken out");
    if (!reduced) {
      expect(out.gone.join(" "), "the pick that went").toMatch(/pick-fp-trains/);
      expect(out.moved.join(" "), "the pick that stays slides up").toMatch(/pick-fp-rails/);
    }
    await checkPage(page);
  });

  test(`the search results ${how} when the search changes`, { tag: "@looks" }, async ({ page }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await findView(page, "fp-rail");
    const fewer = await change(page, "results", resultParts, { type: "#mod-search", text: "fp-rail-a" });
    await expect(page.locator(".hit")).toHaveCount(1);
    check(fewer, "fewer results");
    if (!reduced) expect(fewer.gone.length, "the rows that went").toBeGreaterThan(0);
    const more = await change(page, "results", resultParts, { type: "#mod-search", text: "fp-rail" });
    await expect(page.locator(".hit").first()).toBeVisible();
    check(more, "more results");
    if (!reduced) expect(more.came.length, "the rows that came").toBeGreaterThan(0);
    await expect(page.locator("#mod-search")).toBeFocused();
    await checkPage(page);
  });

  test(`the plan review ${how} when a tick brings an offer in`, { tag: "@looks" }, async ({ page }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/worlds/base/mods/plan?kind=install&name=fp-main");
    const opt = page.getByRole("checkbox", { name: "fp-opt offered by fp-main" });
    const id = await opt.getAttribute("id");
    await opt.focus();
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
    const ticked = await change(page, "mod-plan", parts, { click: `#${id}` });
    await expect(page.getByRole("checkbox", { name: "fp-lane recommended by fp-opt" })).toBeChecked();
    check(ticked, "ticked");
    if (!reduced) expect(ticked.came.join(" "), "the new offer fades in").toMatch(/offer-/);
    // The box in use keeps focus and its row never slides.
    expect(ticked.focused).toBe(id);
    await expect(page.locator(`#${id}`)).toBeFocused();
    const unticked = await change(page, "mod-plan", parts, { click: `#${id}` });
    await expect(page.getByRole("checkbox", { name: "fp-lane recommended by fp-opt" })).toHaveCount(0);
    check(unticked, "unticked");
    expect(unticked.focused).toBe(id);
    await checkPage(page);
  });
}
