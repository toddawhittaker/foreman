import { test, expect, checkPage, createAdmin, seedWorld, openModTools, setUpModsWorld, showModsView, version20, motionDone } from "./foreman.js";
import type { Page } from "@playwright/test";

// On a wide screen the Plan card sticks in view while the page scrolls,
// alone in its rail: "Match mods to the
// save" sits above Installed mods and the other tools below it, in the main
// column, so nothing passes under the plan (DESIGN 8.11). The projects run
// this in both themes; a phone holds the plan as a bar at the foot instead.
test.use({ fakeGameOn: true });

test("the sticking Plan card stays on top of the cards under it", { tag: "@looks" }, async ({ page, foreman }, info) => {
  test.skip(info.project.name.startsWith("phone"), "the plan is a bar at the foot on a phone");
  await createAdmin(page);
  seedWorld(foreman, { mods: { other: "2.1", b: "2.1", c: "2.1" } });
  await page.setViewportSize({ width: 1440, height: 700 });
  await page.goto("/worlds/base/mods");
  await openModTools(page);
  await expect(page.getByRole("link", { name: "Match mods to the save" })).toBeVisible();
  const sync = page.locator('section[aria-labelledby="sync-heading"]');
  for (const by of [150, 300, 500]) {
    await page.evaluate((by) => window.scrollTo(0, by), by);
    const covered = await page.evaluate(() => {
      const plan = document.querySelector("#plan-panel")!;
      const r = plan.getBoundingClientRect();
      const out: string[] = [];
      for (let y = r.top + 2; y < r.bottom - 2; y += 8)
        for (let x = r.left + 2; x < r.right - 2; x += 24) {
          const el = document.elementFromPoint(x, y);
          if (!el || !plan.contains(el)) out.push(`${Math.round(x)},${Math.round(y)} ${el?.tagName}.${el?.className}`);
        }
      return out;
    });
    expect(covered, `scrolled ${by} px`).toEqual([]);
  }
  // The plan is alone in its rail; Match sits in the main column above
  // Installed mods, and Upload below it.
  expect(await page.evaluate(() => [...document.querySelector(".mod-side")!.children].map((el) => el.id))).toEqual(["plan-panel"]);
  const planBox = (await page.locator("#plan-panel").boundingBox())!;
  const syncBox = (await sync.boundingBox())!;
  const installedBox = (await page.locator('section[aria-labelledby="installed-heading"]').boundingBox())!;
  const uploadBox = (await page.locator('section[aria-labelledby="upload-heading"]').boundingBox())!;
  expect(syncBox.x + syncBox.width).toBeLessThan(planBox.x);
  expect(syncBox.x).toBe(installedBox.x);
  expect(syncBox.y + syncBox.height).toBeLessThan(installedBox.y);
  expect(installedBox.y + installedBox.height).toBeLessThan(uploadBox.y);
  expect(uploadBox.x).toBe(installedBox.x);
  await checkPage(page);
});

// DESIGN 8.11, WCAG 1.3.2 and 2.4.3: the cards' markup order is the order
// they are seen in, on a phone and on a wide screen, so focus follows it, in
// each of the tab's two views: the search, then Match, Installed mods and
// the tools; or the search, then its results.
for (const width of [390, 1280]) {
  test(`at ${width} px the Mods cards are seen in their markup order`, { tag: "@looks" }, async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman, { mods: { other: "2.1", b: "2.1", c: "2.1" } });
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/worlds/base/mods");
    const seenInOrder = async (cards: string[]) => {
      const order = await page.evaluate((cards) => {
        const els = cards.map((id) => {
          const el = document.getElementById(id)!;
          return el.tagName === "H2" ? el.closest("section")! : el;
        });
        const inDom = els.every((el, i) => i === 0 || els[i - 1].compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING);
        const tops = els.map((el) => el.getBoundingClientRect().top + scrollY);
        return { inDom, tops };
      }, cards);
      expect(order.inDom).toBe(true);
      for (let i = 1; i < order.tops.length; i++) expect(order.tops[i], cards[i]).toBeGreaterThan(order.tops[i - 1]);
    };
    await seenInOrder(["search-heading", "sync-heading", "installed-heading", "mod-tools"]);
    if (width < 1024) await expect(page.locator("#mod-tools")).toHaveJSProperty("open", false);
    await checkPage(page);
    await showModsView(page, "find");
    await seenInOrder(["search-heading", "results-heading"]);
    await expect(page.locator("#installed-heading")).toBeHidden();
    await checkPage(page);
  });
}

// WCAG 1.4.10: on a phone, Match mods to the save is one column, and its
// button has a row of its own under the reason, so it never covers the text.
for (const width of [320, 390]) {
  test(`at ${width} px the Match button sits under the reason, clear of it`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, { version: version20, fixture: "2.0.77-no-space-age.zip", mods: { other: "2.0" } });
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/worlds/base/mods");
    await showModsView(page, "installed");
    const button = page.locator("#act-sync");
    await expect(button).toBeVisible();
    const buttonBox = (await button.boundingBox())!;
    for (const part of ["#sync-heading", ".sync-reason", "#sync-heading ~ p:not(#sync-state)"]) {
      const box = (await page.locator(part).first().boundingBox())!;
      expect(buttonBox.y, `${part} ends above the button`).toBeGreaterThanOrEqual(box.y + box.height);
    }
    await checkPage(page);
  });
}

// On a wide screen a long Plan card is never taller than the window: its
// heading and Review stay in view, only its list of mods scrolls, by mouse
// and by keyboard, the newest pick is at the list's top, and no control
// reached by keyboard is ever behind the card (WCAG 2.1.1, 2.4.11). The card
// never scrolls on its own, and in a window too short to hold it, it does
// not stick and Review is still reached.
test.describe("a long plan on a wide screen", () => {
  test.use({ fakePortalOn: true, portalAccountOn: true });
  const caps = Array.from({ length: 8 }, (_, i) => `fp-cap-${i}`);
  const shot = (page: Page, name: string) => page.screenshot({ path: `../screenshots/${name}-${test.info().project.name}.png` });
  const plan = (page: Page) => page.locator("#plan-panel");
  const add = async (page: Page, n: string) => {
    await page.locator(`#mod-${n}-hit`).getByRole("button", { name: `Add ${n} to the plan`, exact: true }).click();
    await expect(page.locator(`#mod-${n}-hit`)).toContainText("In plan");
    await expect(plan(page).locator(".plan-tree__pick")).toHaveCount(caps.indexOf(n) + 1);
    await motionDone(page);
  };
  // The element is inside the window and is what a click at its centre hits.
  const seen = (page: Page, sel: string) =>
    page.evaluate((sel) => {
      const el = document.querySelector(sel)!;
      const r = el.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return r.top >= 0 && r.bottom <= innerHeight && !!hit && (el === hit || el.contains(hit));
    }, sel);

  test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }, info) => {
    test.skip(info.project.name.startsWith("phone"), "the plan is a bar at the foot on a phone");
    // Each pick needs a mod of its own, so each takes two rows in the plan.
    for (const [i, n] of caps.entries()) {
      await fakePortal!.add(`fp-dep-${i}`, "1.0.0");
      await fakePortal!.add(n, "1.0.0", ["base >= 2.0", `fp-dep-${i}`]);
    }
    // A mod the save lacks, so the tools offer "Match mods to the save".
    await setUpModsWorld(page, foreman, fakeGame!, { version: version20, fixture: "2.0.77-no-space-age.zip", mods: { other: "2.0" } });
  });

  test("the card holds to the window, its list scrolls by keyboard, newest first, and no focused control is behind it", { tag: "@looks" }, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-cap");
    const list = plan(page).locator(".plan-tree");
    for (const n of caps.slice(0, -1)) await add(page, n);
    // The list is longer than the card lets it be, so it scrolls inside the card.
    expect(await list.evaluate((el) => el.scrollHeight > el.clientHeight + 20)).toBe(true);

    // Scrolled to its end, then one more "+": the list is back at its top,
    // where the new pick is.
    await list.evaluate((el) => (el.scrollTop = el.scrollHeight));
    const last = caps[caps.length - 1];
    await add(page, last);
    expect(await list.evaluate((el) => el.scrollTop)).toBe(0);
    const picks = plan(page).locator(".plan-tree__pick > .plan-tree__row .plan-tree__name");
    await expect(picks).toHaveText([...caps].reverse().map((n) => new RegExp(`^${n} on the mod portal`)));

    const fits = async () => {
      // The card ends inside the window, its heading and Review are seen, and so is the newest pick.
      const box = (await plan(page).boundingBox())!;
      expect(box.y + box.height).toBeLessThanOrEqual(600 + 1);
      expect(await seen(page, "#plan-heading")).toBe(true);
      expect(await seen(page, "#act-review-plan")).toBe(true);
      expect(await seen(page, `#mod-${last}-unpick`)).toBe(true);
    };
    await fits();
    // Once the page scrolls the card sticks, and still fits.
    await page.evaluate(() => window.scrollTo(0, 400));
    await fits();
    await checkPage(page);
    await shot(page, "mods-plan-capped");

    // The list is reached and scrolled by keyboard: Tab through its crosses
    // to the oldest pick, which the list scrolls into view.
    await page.locator(`#mod-${last}-unpick`).focus();
    for (let i = 0; i < 40; i++) {
      if (await page.evaluate((id) => document.activeElement?.id === id, `mod-${caps[0]}-unpick`)) break;
      await page.keyboard.press("Tab");
    }
    await expect(page.locator(`#mod-${caps[0]}-unpick`)).toBeFocused();
    expect(await list.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
    expect(await seen(page, `#mod-${caps[0]}-unpick`)).toBe(true);

    // Through Match, Installed mods, the search and the tools beside the
    // plan: every control focused is seen, never behind the sticking plan.
    await openModTools(page);
    const visited: string[] = [];
    await page.locator("#act-sync").focus();
    for (let i = 0; i < 80; i++) {
      if (i > 0) await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null;
        if (!el || !el.closest(".split--mods")) return null;
        if (el.closest("#plan-panel")) return { name: "plan", ok: true };
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return { name: el.id || el.textContent!.trim(), ok: r.top >= 0 && r.bottom <= innerHeight && !!hit && (el === hit || el.contains(hit)) };
      });
      if (!at) break;
      if (at.name === "plan") continue;
      expect(at.ok, `${at.name} is seen when focused`).toBe(true);
      visited.push(at.name);
    }
    expect(visited).toContain("act-sync");
    expect(visited).toContain("mod-upload-summary");
    await checkPage(page);
  });

  // SPEC 9.13, DESIGN 8.11: with a long plan, a pointer user scrolls to Mod
  // tools and sees them beside the plan, never under it, while the plan
  // stays in view; nothing needs scrolling past the plan.
  for (const width of [1024, 1280, 1600]) {
    test(`at ${width} px a pointer user sees Mod tools beside a long plan`, { tag: "@looks" }, async ({ page }) => {
      await page.setViewportSize({ width, height: 700 });
      await page.goto("/worlds/base/mods");
      await page.getByLabel("Mod name").fill("fp-cap");
      for (const n of caps) await add(page, n);
      await openModTools(page);
      for (const id of ["mod-upload-summary", "act-settings-edit"]) {
        await page.locator(`#${id}`).evaluate((el) => el.scrollIntoView({ block: "center" }));
        expect(await seen(page, `#${id}`), `${id} is seen and takes the click`).toBe(true);
        const planBox = (await plan(page).boundingBox())!;
        const tool = (await page.locator(`#${id}`).boundingBox())!;
        expect(tool.x + tool.width, `${id} is beside the plan`).toBeLessThan(planBox.x);
        expect(await seen(page, "#act-review-plan"), "Review stays in view").toBe(true);
      }
      await checkPage(page);
    });
  }

  // Hand-test bug: the card showed a second scrollbar of its own beside the
  // list's, which did nothing. Only the list scrolls, with one pick and with many.
  test("only the list scrolls, never the card itself", { tag: "@looks" }, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-cap");
    const cardScrolls = () => plan(page).evaluate((el) => el.scrollHeight > el.clientHeight);
    await add(page, caps[0]);
    expect(await cardScrolls()).toBe(false);
    for (const n of caps.slice(1)) await add(page, n);
    const list = plan(page).locator(".plan-tree");
    expect(await list.evaluate((el) => el.scrollHeight > el.clientHeight + 20)).toBe(true);
    expect(await cardScrolls()).toBe(false);
    // A page drawn whole, not by the "+" redraws, is the same.
    await page.reload();
    expect(await cardScrolls()).toBe(false);
  });

  test("in a window too short for the card, it does not stick and Review is still reached", { tag: "@looks" }, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 420 });
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-cap");
    for (const n of caps) await add(page, n);
    expect(await plan(page).evaluate((el) => getComputedStyle(el).position)).not.toBe("sticky");
    const review = page.locator("#act-review-plan");
    await review.focus();
    expect(await seen(page, "#act-review-plan")).toBe(true);
    await checkPage(page);
    await shot(page, "mods-plan-short");
  });
});

test("on a wide screen the Plan card's top lines up with the first panel under the search bar", { tag: "@looks" }, async ({ page, foreman }, info) => {
  test.skip(info.project.name.startsWith("phone"), "the plan is a bar at the foot on a phone");
  await createAdmin(page);
  seedWorld(foreman, { mods: { other: "2.1" } });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/worlds/base/mods");
  const firstPanel = () =>
    page.evaluate(() => {
      const first = [...document.querySelectorAll<HTMLElement>(".mods-main > *")].find((el) => el.checkVisibility() && el.getBoundingClientRect().height > 0)!;
      return [first.getBoundingClientRect().top, document.querySelector("#plan-panel")!.getBoundingClientRect().top, document.querySelector(".mods-bar")!.getBoundingClientRect().bottom];
    });
  for (const view of ["installed", "find"] as const) {
    await showModsView(page, view);
    if (view === "find") {
      await page.getByLabel("Mod name").fill("other");
      await expect(page.locator("#results")).toBeVisible();
    }
    const [panel, plan, bar] = await firstPanel();
    expect(Math.abs(plan - panel), `${view}: the plan's top is the first panel's`).toBeLessThan(1);
    expect(Math.round(panel - bar), `${view}: 16 px under the bar`).toBe(16);
  }
});

// DESIGN 8.11: a finished world's Find a mod view draws the pair as step 2
// does: before a search, with nothing in the plan, "Mods matching" and "Plan"
// are one height and their blueprint drawings are level. The notes stay at
// the top of "Mods matching"; the empty plan keeps the same room above its
// drawing, so the drawings stay level at every wide width and at large text,
// where the notes wrap.
test("with the plan empty, Find a mod's Mods matching and Plan are one height with their drawings level", { tag: "@looks" }, async ({ page, foreman }, info) => {
  test.skip(info.project.name.startsWith("phone"), "on a phone the plan follows the results");
  await createAdmin(page);
  seedWorld(foreman, { mods: {} });
  const sizes = [
    { width: 1280, font: "" },
    { width: 1600, font: "" },
    { width: 2200, font: "" },
    { width: 2600, font: "200%" },
  ];
  for (const { width, font } of sizes) {
    const at = `${width} px${font ? `, text at ${font}` : ""}`;
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/worlds/base/mods");
    if (font) await page.evaluate((font) => (document.documentElement.style.fontSize = font), font);
    await showModsView(page, "find");
    const [results, plan, resultsArt, planArt, notes, hint] = await page.evaluate(() =>
      ["#results", "#plan-panel", "#results > .empty--art", "#plan-panel > .empty--art", "#results > .mods-find__notes", "#mod-search-hint"].map((sel) => {
        const r = document.querySelector(sel)!.getBoundingClientRect();
        return { top: r.top, height: r.height };
      }),
    );
    expect(Math.abs(results.top - plan.top), `${at}: side by side`).toBeLessThanOrEqual(0.5);
    expect(Math.abs(results.height - plan.height), `${at}: one height`).toBeLessThanOrEqual(0.5);
    expect(Math.abs(resultsArt.top - planArt.top), `${at}: the drawings level`).toBeLessThanOrEqual(0.5);
    // The notes lead the card, above its drawing.
    expect(notes.top + notes.height, `${at}: the notes above the drawing`).toBeLessThanOrEqual(resultsArt.top);
    // At large text the notes take more than one line.
    if (font) expect(notes.height, `${at}: the notes wrap`).toBeGreaterThan(hint.height * 1.5);
  }
  // The Installed mods view is taller; the plan keeps its own height there.
  await page.evaluate(() => (document.documentElement.style.fontSize = ""));
  await showModsView(page, "installed");
  const [main, side] = await page.evaluate(() => [".mods-main", "#plan-panel"].map((sel) => document.querySelector(sel)!.getBoundingClientRect().height));
  expect(side).toBeLessThan(main);
});

// Between 63rem and 64rem the window is wide enough for main's content box
// (1.5rem side padding from 48rem) to meet the split's 60rem container query,
// though it is under 64rem: the Plan card is then either the side column or
// the bar at the foot, never a mix of the two, and the page never scrolls
// sideways (DESIGN 8.11, WCAG 1.4.10).
test.describe("a plan at the width where main meets 60rem", () => {
  test.use({ fakePortalOn: true, portalAccountOn: true });
  for (const width of [1008, 1010, 1020, 1024]) {
    test(`at ${width} px the Plan card is one layout, the column or the bar`, { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
      await fakePortal!.add("fp-one", "1.0.0", ["base >= 2.0"]);
      await setUpModsWorld(page, foreman, fakeGame!, { version: version20, fixture: "2.0.77-no-space-age.zip", mods: { other: "2.0" } });
      await page.setViewportSize({ width, height: 700 });
      await page.goto("/worlds/base/mods");
      await page.getByLabel("Mod name").fill("fp-one");
      await page.locator("#mod-fp-one-hit").getByRole("button", { name: "Add fp-one to the plan", exact: true }).click();
      await expect(page.locator("#mod-fp-one-hit")).toContainText("In plan");
      await motionDone(page);
      for (const by of [0, 300]) {
        await page.evaluate((by) => window.scrollTo(0, by), by);
        const r = await page.evaluate(() => {
          const plan = document.querySelector<HTMLElement>("#plan-panel")!;
          const side = document.querySelector<HTMLElement>(".mod-side")!;
          const main = document.querySelector<HTMLElement>(".mods-main")!;
          const split = document.querySelector<HTMLElement>(".split--mods")!;
          const p = plan.getBoundingClientRect();
          const m = main.getBoundingClientRect();
          const s = split.getBoundingClientRect();
          const cs = getComputedStyle(plan);
          return {
            sideways: document.documentElement.scrollWidth - document.documentElement.clientWidth,
            column: p.left >= m.right && getComputedStyle(side).display !== "contents" && cs.insetBlockEnd !== "0px",
            bar: p.right <= m.right + 1 && Math.abs(p.width - s.width) < 1 && getComputedStyle(side).display === "contents" && cs.position === "sticky" && cs.insetBlockEnd === "0px",
            overlaps: p.left < m.right && m.left < p.right && p.top < m.bottom && m.top < p.bottom && !(p.bottom <= innerHeight + 1 && cs.position === "sticky" && cs.insetBlockEnd === "0px"),
            at: `${p.left},${p.top} ${p.width}x${p.height}; main ${m.left},${m.top} ${m.width}x${m.height}; side ${getComputedStyle(side).display}; ${cs.position} ${cs.insetBlockStart}/${cs.insetBlockEnd}`,
          };
        });
        expect(r.sideways, `scrolled ${by}: the page scrolls sideways`).toBeLessThanOrEqual(0);
        expect(r.column !== r.bar, `scrolled ${by}: one layout (${r.at})`).toBe(true);
        expect(r.overlaps, `scrolled ${by}: the plan overlaps the main column (${r.at})`).toBe(false);
      }
      await checkPage(page);
    });
  }
});
