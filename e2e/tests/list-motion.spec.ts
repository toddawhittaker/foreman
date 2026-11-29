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
  // cl-clash cannot be used with cl-war-a nor cl-war-b: two warnings on one pick.
  for (const n of ["cl-war-a", "cl-war-b"]) await portal.add(n, "1.0.0");
  await portal.add("cl-clash", "1.0.0", ["base >= 2.0", "! cl-war-a", "! cl-war-b"]);
  // Enough results for a second page.
  for (let i = 0; i < 12; i++) await portal.add(`pg-${String(i).padStart(2, "0")}`, "1.0.0");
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
  ghostTexts: string[];
  held: string[];
  scrolled: number;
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
      // Where the window was: a change in view leaves it there.
      let y0 = scrollY;
      const isZone = (e: Event) => (e as CustomEvent).detail.target?.id === zone;
      document.addEventListener("htmx:beforeSwap", function seen(e) {
        if (!isZone(e)) return;
        document.removeEventListener("htmx:beforeSwap", seen);
        before = boxes();
        y0 = scrollY;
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
      const ghostTexts = [...document.querySelectorAll("[data-ghost]")].map((g) => g.textContent!.replace(/\s+/g, " ").trim());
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
        ghostTexts,
        held: holders.map((el) => nowKeys.get(el)!),
        scrolled: scrollY - y0,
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
  // The part that holds focus too: it slides with its neighbours.
  for (const k of [...r.moved, ...r.came]) expect(r.eased, `${label}: ${k} jumped`).toContain(k);
  // A part that went fades out where it was.
  if (r.gone.length) expect(r.ghosts, `${label}: ${r.gone.join(", ")} went at once`).toBeGreaterThan(0);
  for (const d of r.durations) expect(d, label).toBe(330);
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
    // The new offer shows in the window, so the window stays and the box in
    // use moves with its row; it keeps focus.
    expect(ticked.scrolled, "the window stayed").toBe(0);
    expect(ticked.focused).toBe(id);
    await expect(page.locator(`#${id}`)).toBeFocused();
    const unticked = await change(page, "mod-plan", parts, { click: `#${id}` });
    await expect(page.getByRole("checkbox", { name: "fp-lane recommended by fp-opt" })).toHaveCount(0);
    check(unticked, "unticked");
    expect(unticked.scrolled, "the window stayed").toBe(0);
    expect(unticked.focused).toBe(id);
    await checkPage(page);
  });
}

// Puts mods in the plan as the "+" does, oldest first, from a page of the world.
async function seed(page: Page, names: string[]) {
  await page.goto("/worlds/base/mods");
  await page.evaluate(async (names) => {
    for (const name of names) {
      const r = await fetch(location.pathname + "/plan/mods", { method: "POST", body: new URLSearchParams({ name, op: "add" }) });
      if (!r.ok) throw new Error(`seed ${name}: ${r.status}`);
    }
  }, names);
}

async function openPlanList(page: Page) {
  if (phone(page)) await page.locator("#plan-list").evaluate((d) => ((d as HTMLDetailsElement).open = true));
}

// What each ghost shows of itself: its box cut by every box above it that
// clips what overflows, in the window.
function ghostsShown(page: Page, act: string) {
  return page.evaluate(async (act) => {
    const swapped = new Promise((r) =>
      window.addEventListener("htmx:afterSwap", function seen(e) {
        if ((e as CustomEvent).detail.target?.id !== "plan-panel") return;
        window.removeEventListener("htmx:afterSwap", seen);
        r(null);
      }),
    );
    (document.querySelector(act) as HTMLElement).click();
    await swapped;
    const box = document.querySelector(".plan-tree")!;
    const tree = box.getBoundingClientRect();
    return {
      treeScrolled: box.scrollTop,
      tree: { top: tree.top, bottom: tree.bottom, left: tree.left, right: tree.right },
      ghosts: [...document.querySelectorAll<HTMLElement>("[data-ghost]")].map((g) => {
        const r = g.getBoundingClientRect();
        let [top, bottom, left, right] = [r.top, r.bottom, r.left, r.right];
        for (let up = g.parentElement; up; up = up.parentElement) {
          const cs = getComputedStyle(up);
          if (cs.overflowX === "visible" && cs.overflowY === "visible") continue;
          const c = up.getBoundingClientRect();
          [top, bottom, left, right] = [Math.max(top, c.top), Math.min(bottom, c.bottom), Math.max(left, c.left), Math.min(right, c.right)];
        }
        return { top, bottom, left, right, text: g.textContent!.trim().slice(0, 40) };
      }),
    };
  }, act);
}

test("a pick that goes from a scrolled plan list fades out inside the list's box", { tag: "@looks" }, async ({ page }) => {
  const picks = ["fp-rail-a", "fp-rail-b", "fp-rail-c", "fp-core", "fp-lib", "fp-lane", "fp-opt", "fp-main", "fp-trains", "cl-war-a", "cl-war-b", "fp-rails"];
  await seed(page, picks);
  // The newest pick shows at the top of the list, scrolled out of its box.
  await findView(page, "fp-rails");
  await openPlanList(page);
  const tree = page.locator(".plan-tree");
  const room = await tree.evaluate((t) => t.scrollHeight - t.clientHeight);
  expect(room, "the plan list scrolls").toBeGreaterThan(100);
  await tree.evaluate((t) => (t.scrollTop = t.scrollHeight));
  const r = await ghostsShown(page, "#mod-fp-rails-hit .hit__form button");
  await expect(page.locator(".plan-tree__pick")).toHaveCount(picks.length - 1);
  expect(r.treeScrolled, "the list keeps its scroll").toBeGreaterThan(0);
  for (const g of r.ghosts) {
    if (g.bottom <= g.top || g.right <= g.left) continue;
    expect(g.top, `${g.text} shows above the list`).toBeGreaterThanOrEqual(r.tree.top - 0.5);
    expect(g.bottom, `${g.text} shows below the list`).toBeLessThanOrEqual(r.tree.bottom + 0.5);
  }
  await motionDone(page);
  await checkPage(page);
});

test("a warning that goes fades out, and the one after it slides into its place", { tag: "@looks" }, async ({ page }) => {
  await seed(page, ["cl-war-a", "cl-war-b", "cl-clash"]);
  await findView(page, "cl-clash");
  await openPlanList(page);
  const warns = page.locator('[data-flip="pick-cl-clash"] > .plan-tree__warn');
  await expect(warns).toHaveCount(2);
  const [first, second] = (await warns.allTextContents()).map((t) => t.replace(/\s+/g, " ").trim());
  const goes = /cl-war-a/.test(first) ? "cl-war-a" : "cl-war-b";
  const r = await change(page, "plan-panel", panelParts, { click: remove(goes) });
  await expect(warns).toHaveCount(1);
  await expect(warns).toHaveText(second);
  expectEased(r, "a warning goes");
  expect(r.ghostTexts.join(" | "), "the warning that went fades out").toContain(first);
  expect(r.ghostTexts.join(" | "), "the one that stays does not fade out").not.toContain(second);
  expect(r.moved.join(" "), "the one that stays slides").toMatch(/pick-cl-clash\/warn-/);
  await checkPage(page);
});

test("taking a pick out from the middle puts focus on the next one, which slides into the gap", { tag: "@looks" }, async ({ page }) => {
  // Shown newest first: c, b, a.
  await seed(page, ["fp-rail-a", "fp-rail-b", "fp-rail-c"]);
  await findView(page, "fp-rail");
  await openPlanList(page);
  const r = await change(page, "plan-panel", panelParts, { click: remove("fp-rail-b") });
  await expect(page.locator(".plan-tree__pick")).toHaveCount(2);
  expectEased(r, "the middle goes");
  expect(r.focused).toBe("mod-fp-rail-a-unpick");
  expect(r.held.join(" ")).toMatch(/pick-fp-rail-a/);
  await expect(page.locator("#mod-fp-rail-a-unpick")).toBeFocused();
  // The last goes: focus to the one above it.
  await change(page, "plan-panel", panelParts, { click: remove("fp-rail-a") });
  await expect(page.locator("#mod-fp-rail-c-unpick")).toBeFocused();
  await checkPage(page);
});

test("a pick fading out is out of reach: hidden, inert, and Tab never lands in it", { tag: "@looks" }, async ({ page }) => {
  await seed(page, ["fp-rail-a", "fp-rail-b"]);
  await findView(page, "fp-rail");
  await openPlanList(page);
  await page.locator(remove("fp-rail-b")).focus();
  await page.keyboard.press("Enter");
  const ghost = page.locator("[data-ghost]").first();
  await expect(ghost).toBeAttached();
  const g = await ghost.evaluate((el) => ({ inert: (el as HTMLElement).inert, hidden: el.getAttribute("aria-hidden") }));
  expect(g).toEqual({ inert: true, hidden: "true" });
  await expect(page.locator("#mod-fp-rail-a-unpick")).toBeFocused();
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press("Tab");
    expect(await page.evaluate(() => !!document.activeElement?.closest("[data-ghost]")), "Tab lands in a ghost").toBe(false);
  }
  await motionDone(page);
});

test("the bottom pager keeps the window still while the next page slides in", { tag: "@looks" }, async ({ page }) => {
  await findView(page, "pg-");
  const next = page.getByRole("navigation", { name: "Result pages, below the list" }).getByRole("link", { name: "Next page" });
  await next.scrollIntoViewIfNeeded();
  expect(await page.locator("#results-heading").evaluate((h) => h.getBoundingClientRect().bottom), "the heading is above the window").toBeLessThan(0);
  const tops = await page.evaluate(async () => {
    const swapped = new Promise((r) =>
      window.addEventListener("htmx:afterSwap", function seen(e) {
        if ((e as CustomEvent).detail.target?.id !== "results") return;
        window.removeEventListener("htmx:afterSwap", seen);
        r(null);
      }),
    );
    document.querySelector<HTMLElement>('.result-pager[data-flip="pager-bottom"] a[rel="next"]')!.click();
    await swapped;
    const out = [scrollY];
    const end = performance.now() + 450;
    while (performance.now() < end) {
      await new Promise((r) => requestAnimationFrame(r));
      out.push(scrollY);
    }
    return out;
  });
  expect(new Set(tops).size, `the window moved during the slide: ${tops.join(", ")}`).toBe(1);
  await expect(page.locator("#results-heading")).toBeFocused();
  await motionDone(page);
  await checkPage(page);
});

test("a change made while ghosts still fade clears them first", { tag: "@looks" }, async ({ page }) => {
  await findView(page, "fp-rail");
  const left = await page.evaluate(async () => {
    const swap = (zone: string) =>
      new Promise((r) =>
        window.addEventListener("htmx:afterSwap", function seen(e) {
          if ((e as CustomEvent).detail.target?.id !== zone) return;
          window.removeEventListener("htmx:afterSwap", seen);
          r(null);
        }),
      );
    const box = document.querySelector<HTMLInputElement>("#mod-search")!;
    const fewer = swap("results");
    box.value = "fp-rail-a";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    await fewer;
    const old = [...document.querySelectorAll("[data-ghost]")];
    for (const g of old) g.setAttribute("data-old", "");
    // While those still fade, a "+" changes the plan.
    await new Promise((r) => setTimeout(r, 30));
    const picked = swap("plan-panel");
    document.querySelector<HTMLElement>("#mod-fp-rail-a-hit .hit__form button")!.click();
    await picked;
    return { faded: old.length, left: document.querySelectorAll("[data-old]").length };
  });
  expect(left.faded, "the search left ghosts fading").toBeGreaterThan(0);
  expect(left.left, "ghosts of the last change still show").toBe(0);
  await motionDone(page);
});

// A part that goes fades out where it showed, the whole fade. htmx rewrites
// a swapped box's style when the swap settles (some 20 ms in), so a ghost
// placed by an inline style on its box jumped up and left mid-fade.
test("a part that goes stays where it showed through the swap's settle", { tag: "@looks" }, async ({ page }) => {
  await page.goto("/worlds/base/mods/plan?kind=install&name=fp-main");
  const id = (await page.getByRole("checkbox", { name: "fp-opt offered by fp-main" }).getAttribute("id"))!;
  await page.locator(`#${id}`).click();
  await expect(page.getByRole("checkbox", { name: "fp-lane recommended by fp-opt" })).toBeChecked();
  await motionDone(page);
  const drift = await page.evaluate(async (id) => {
    const swapped = new Promise((r) =>
      window.addEventListener("htmx:afterSwap", function seen(e) {
        if ((e as CustomEvent).detail.target?.id !== "mod-plan") return;
        window.removeEventListener("htmx:afterSwap", seen);
        r(null);
      }),
    );
    document.getElementById(id)!.click();
    await swapped;
    const ghosts = [...document.querySelectorAll<HTMLElement>("[data-ghost]")];
    const at = new Map(ghosts.map((g) => [g, g.getBoundingClientRect()]));
    // Past the settle, still in the fade.
    await new Promise((r) => setTimeout(r, 150));
    return {
      count: ghosts.length,
      moved: ghosts
        .filter((g) => g.isConnected)
        .map((g) => {
          const a = at.get(g)!;
          const b = g.getBoundingClientRect();
          return Math.abs(a.left - b.left) > 0.5 || Math.abs(a.top - b.top) > 0.5 ? `"${g.textContent!.trim().slice(0, 30)}" moved by (${b.left - a.left}, ${b.top - a.top})` : "";
        })
        .filter(Boolean),
    };
  }, id);
  expect(drift.count, "the untick left parts fading out").toBeGreaterThan(0);
  expect(drift.moved).toEqual([]);
  await motionDone(page);
});
