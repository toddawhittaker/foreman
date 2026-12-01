import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, redrawn, recordSaid, said } from "./foreman.js";
import type { Page } from "@playwright/test";
import { rmSync } from "node:fs";
import { join } from "node:path";

// A form whose answer is its own page swaps <main> in place (swap.js): no
// reload, no new history entry, the toasts on screen stay, a refusal shows
// in place with the error summary focused, the pressed button is busy while
// the post runs, and a post that gets no answer says so and changes nothing
// (SPEC 17, DESIGN 6 "Toasts", DESIGN 7.1). The World page's Rename form is
// the pilot.

const nameField = (page: Page) => page.getByLabel("Name", { exact: true });
const renameButton = (page: Page) => page.getByRole("button", { name: "Rename world" });
const toasts = (page: Page) => page.locator("#toasts > [data-toast]");

async function openSecond(page: Page, foreman: Parameters<typeof seedWorld>[0]) {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second");
  await expect(page.locator("main h1")).toHaveText("Second");
}

async function rename(page: Page, to: string) {
  await nameField(page).fill(to);
  await redrawn(page, "main", () => renameButton(page).click());
}

const mark = (page: Page) => page.evaluate(() => (window as unknown as { __mark?: number }).__mark);

// Holds every post of the rename until release() is called.
async function holdRename(page: Page) {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/worlds/second/rename", async (route) => {
    await held;
    await route.continue();
  });
  return release;
}

test("a rename swaps the page in place and keeps the toasts on screen", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  const before = await page.evaluate(() => history.length);
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));

  await rename(page, "Second base");
  await expect(page.locator("main h1")).toHaveText("Second base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Second base."]);
  expect(await mark(page), "the page did not reload").toBe(1);
  expect(await page.evaluate(() => history.length), "no history entry").toBe(before);
  await expect(page).toHaveURL(/\/worlds\/second$/);
  // Focus comes back to the button that was pressed.
  await expect(renameButton(page)).toBeFocused();

  // The first toast is still showing, so it stays, under the new one, and
  // does not slide in again. Only the new one is read out.
  await recordSaid(page);
  await rename(page, "Main base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Main base.", "Done: Renamed to Second base."]);
  await expect(toasts(page).nth(1)).toHaveAttribute("data-carried", "");
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Main base.");
  expect((await said(page)).join(" "), "the carried toast is not read again").not.toContain("Second base");
  expect(await mark(page)).toBe(1);
  expect(await page.evaluate(() => history.length)).toBe(before);
  await checkPage(page);
});

test("a refused rename swaps in place and its error summary takes focus", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));
  const before = await page.evaluate(() => history.length);

  await rename(page, "BASE");
  await expect(page.locator("#error-summary")).toContainText("Another world already has this name");
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(nameField(page)).toHaveAttribute("aria-invalid", "true");
  await expect(page.locator("main h1")).toHaveText("Second");
  expect(await mark(page)).toBe(1);
  expect(await page.evaluate(() => history.length)).toBe(before);
  await checkPage(page);
});

test("a rename on a world gone since swaps in the error page and its heading takes focus", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));
  rmSync(join(foreman.dataDir, "worlds", "second"), { recursive: true, force: true });

  await rename(page, "Gone base");
  const heading = page.locator("main h1");
  await expect(heading).not.toHaveText("Second");
  await expect(heading, "the error page's name is read first").toBeFocused();
  expect(await mark(page)).toBe(1);
  await checkPage(page);
});

test("an error page's heading above the window is brought into view as it takes focus", async ({ page, foreman }) => {
  await page.setViewportSize({ width: 1280, height: 400 });
  await openSecond(page, foreman);
  // A long error page, so the window's place still lies below its heading.
  const long = `<!doctype html><html lang="en"><body><main id="main"><h1>Gone</h1>${"<p>A line of the error page.</p>".repeat(200)}</main></body></html>`;
  await page.route("**/worlds/second/rename", (route) => route.fulfill({ status: 404, contentType: "text/html", body: long }));
  await nameField(page).fill("Gone base");
  await renameButton(page).scrollIntoViewIfNeeded();
  expect(await page.evaluate(() => window.scrollY), "the form is down the page").toBeGreaterThan(0);
  await redrawn(page, "main", () => renameButton(page).click());
  const heading = page.locator("main h1");
  await expect(heading).toHaveText("Gone");
  await expect(heading).toBeFocused();
  await expect(heading).toBeInViewport();
});

test("a rename back on this page takes the answer's address, not the old query", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second?setup=done");
  await page.evaluate(() => {
    const w = window as unknown as { __urls: string[] };
    w.__urls = [];
    const replace = history.replaceState.bind(history);
    history.replaceState = (state, unused, url) => {
      if (url) w.__urls.push(String(url));
      replace(state, unused, url);
    };
  });
  await rename(page, "Second base");
  const urls = await page.evaluate(() => (window as unknown as { __urls: string[] }).__urls);
  expect(urls[0], "the answer's own address and query").toBe("/worlds/second?renamed=Second+base");
  // The toast then drops its own parameter.
  await expect(page).toHaveURL(/\/worlds\/second$/);
});

test("a refused rename keeps the page's address", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second?setup=done");
  await rename(page, "BASE");
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(page).toHaveURL(/\/worlds\/second\?setup=done$/);
});

test("an answer on another page loads it, with the answer's one-time toast", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));
  // The post goes to the other world's rename, so its answer is that
  // world's page. Its toast stands for one a page draws only once: the
  // page's own load, the second, does not draw it.
  await page.route("**/worlds/second/rename", (route) => route.continue({ url: route.request().url().replace("/second/", "/base/") }));
  let loads = 0;
  await page.route("**/worlds/base?renamed=*", async (route) => {
    loads++;
    const answer = await route.fetch();
    const body = (await answer.text()).replace('<div class="toast toast--success" data-toast', '<div hidden data-drawn-once');
    await route.fulfill({ response: answer, body });
  });
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  await expect(page.locator("main h1")).toContainText("Moved base");
  expect(await mark(page), "another page is a full load").toBeUndefined();
  expect(loads, "the page itself loaded once").toBe(1);
  await expect(page.locator("[data-drawn-once]"), "the load drew no toast").toHaveCount(1);
  await expect(toasts(page)).toHaveText(["Done: Renamed to Moved base."]);
  await expect(toasts(page)).not.toHaveAttribute("data-carried", "");
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Moved base.");
});

test("an answer's toasts kept for a load that never went are not carried later", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await rename(page, "Second base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Second base."]);
  // As swap.js keeps an answer's toasts just before a load that a leave
  // prompt then cancels.
  await page.evaluate(() => {
    const t = document.createElement("div");
    t.className = "toast toast--success";
    t.setAttribute("data-toast", "");
    t.innerHTML = '<p class="toast__text">Done: Stale.</p>';
    (window as unknown as { foremanCarry: (path: string, toasts: Element[]) => void }).foremanCarry(location.pathname, [t]);
  });
  await page.waitForTimeout(2300);
  // A later load of the page carries the toasts showing, not the stale ones.
  await page.evaluate(() => location.assign(location.pathname + "?later=1"));
  await expect(page).toHaveURL(/later=1$/);
  await expect(toasts(page)).toHaveText(["Done: Renamed to Second base."]);
  await expect(toasts(page)).toHaveAttribute("data-carried", "");
});

test("a rename past a second says Working once; a quick end says nothing", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await recordSaid(page);
  const release = await holdRename(page);
  await nameField(page).fill("Slow base");
  const swapped = redrawn(page, "main", () => renameButton(page).click());
  await page.waitForTimeout(500);
  expect(await said(page), "nothing within the first second").toEqual([]);
  await expect.poll(() => said(page)).toEqual(["Working"]);
  release();
  await swapped;
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Slow base.");

  // A slow refusal: the Working said is not left in the announcer.
  await page.unrouteAll();
  const refuse = await holdRename(page);
  await recordSaid(page);
  await nameField(page).fill("BASE");
  const refused = redrawn(page, "main", () => renameButton(page).click());
  await expect.poll(() => said(page)).toEqual(["Working"]);
  refuse();
  await refused;
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(page.locator("#announcer")).toHaveText("");

  await page.unrouteAll();
  await page.route("**/worlds/second/rename", (route) => route.abort());
  await recordSaid(page);
  await nameField(page).fill("Lost base");
  await renameButton(page).click();
  await expect(page.locator("#toasts > .toast--error")).toHaveCount(1);
  await page.waitForTimeout(1500);
  expect(await said(page)).not.toContain("Working");
});

// Holds each post of the rename until its own release() is called.
async function holdEachRename(page: Page) {
  const gates: Array<() => void> = [];
  await page.route("**/worlds/second/rename", async (route) => {
    await new Promise<void>((done) => gates.push(done));
    await route.continue();
  });
  return async () => {
    await expect.poll(() => gates.length).toBeGreaterThan(0);
    gates.shift()!();
  };
}

// Rename's button drawn as the other buttons a swapped form may have: one
// with an icon before its words from buttons.css (a red ghost), and one from
// a page's own sheet (a Server page action), whose ring takes the icon's
// place and size (DESIGN 7.1).
const dress: Record<string, (page: Page) => Promise<unknown>> = {
  "with no icon": async () => {},
  "with a red ghost's icon": (page) => page.evaluate(() => document.getElementById("rename-submit")!.classList.add("button--remove")),
  "with a Server action's icon": (page) =>
    page.evaluate(() => {
      const b = document.getElementById("rename-submit")!;
      b.classList.add("server-act--snapshot");
      b.parentElement!.classList.add("server-actions");
    }),
};

// What a busy button shows: its words, in their own colour, and a ring before
// them, not over them.
const busyLook = (page: Page) =>
  renameButton(page).evaluate((b) => {
    const s = getComputedStyle(b);
    const ring = getComputedStyle(b, "::before");
    const words = document.createRange();
    words.selectNodeContents(b);
    const box = b.getBoundingClientRect();
    return {
      fill: s.webkitTextFillColor,
      ring: ring.content,
      ringEdge: ring.borderTopColor,
      ringStyle: ring.borderTopStyle,
      mask: ring.getPropertyValue("mask-image"),
      ringSize: parseFloat(ring.inlineSize),
      wordsFrom: words.getBoundingClientRect().left - box.left,
    };
  });

for (const width of [1280, 320]) {
  for (const forced of [false, true]) {
    test(`a busy button keeps its size and its words at ${width} px wide${forced ? " in forced colours" : ""}`, async ({ page, foreman }) => {
      await page.setViewportSize({ width, height: 800 });
      if (forced) await page.emulateMedia({ forcedColors: "active" });
      await openSecond(page, foreman);
      const release = await holdEachRename(page);
      let n = 0;
      for (const [kind, dressed] of Object.entries(dress)) {
        await dressed(page);
        await nameField(page).fill(`Slow base ${++n}`);
        await renameButton(page).scrollIntoViewIfNeeded();
        const before = await renameButton(page).boundingBox();
        const idle = await renameButton(page).evaluate((b) => getComputedStyle(b, "::before").inlineSize);
        const swapped = redrawn(page, "main", () => renameButton(page).click());
        await expect(renameButton(page)).toHaveAttribute("aria-busy", "true");
        expect(await renameButton(page).boundingBox(), `${kind}: nothing shifts`).toEqual(before);
        const look = await busyLook(page);
        expect(look.fill, `${kind}: the words show`).not.toBe("rgba(0, 0, 0, 0)");
        expect(look.ring, `${kind}: a ring`).toBe('""');
        expect(look.ringStyle).toBe("solid");
        expect(look.ringEdge, `${kind}: the ring is drawn`).not.toBe("rgba(0, 0, 0, 0)");
        expect(look.mask, `${kind}: no icon under the ring`).toBe("none");
        if (kind !== "with no icon") expect(`${look.ringSize}px`, `${kind}: the ring takes the icon's size`).toBe(idle);
        expect(look.wordsFrom, `${kind}: the ring sits before the words`).toBeGreaterThan(look.ringSize);
        await expect(renameButton(page), "busy keeps the button's name").toHaveAccessibleName("Rename world");
        await release();
        await swapped;
        await expect(renameButton(page)).not.toHaveAttribute("aria-busy", "true");
      }
    });
  }
}

test("under reduced motion a busy button's ring stands still beside its words", async ({ page, foreman }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openSecond(page, foreman);
  const release = await holdRename(page);
  await nameField(page).fill("Still base");
  const swapped = redrawn(page, "main", () => renameButton(page).click());
  await expect(renameButton(page)).toHaveAttribute("aria-busy", "true");
  const look = await busyLook(page);
  expect(look.fill).not.toBe("rgba(0, 0, 0, 0)");
  await expect(renameButton(page)).toHaveText("Rename world");
  expect(await renameButton(page).evaluate((b) => getComputedStyle(b, "::before").animationName)).toBe("none");
  release();
  await swapped;
});

test("the pressed button is busy while the rename runs, and stays enabled", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  const release = await holdRename(page);
  await nameField(page).fill("Slow base");
  const swapped = redrawn(page, "main", () => renameButton(page).click());
  await expect(renameButton(page)).toHaveAttribute("aria-busy", "true");
  await expect(renameButton(page)).toBeEnabled();
  await expect(renameButton(page)).toBeFocused();
  release();
  await swapped;
  await expect(page.locator("main h1")).toHaveText("Slow base");
  await expect(renameButton(page)).not.toHaveAttribute("aria-busy", "true");
});

test("a rename that gets no answer shows the error toast and changes nothing", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));
  let posts = 0;
  await page.route("**/worlds/second/rename", (route) => {
    posts++;
    return route.abort();
  });
  await nameField(page).fill("Lost base");
  await renameButton(page).click();
  const failed = page.locator("#toasts > .toast--error");
  await expect(failed).toHaveText("Error: Foreman's answer did not arrive. Reload the page to see whether the change was made.");
  await expect(page.locator("#alerts")).toContainText("Foreman's answer did not arrive.");
  await expect(page.locator("main h1")).toHaveText("Second");
  await expect(nameField(page)).toHaveValue("Lost base");
  await expect(renameButton(page)).not.toHaveAttribute("aria-busy", "true");
  expect(await mark(page)).toBe(1);
  expect(posts, "the post is never sent again").toBe(1);

  // A second failure replaces the first toast rather than stacking.
  await renameButton(page).click();
  await expect.poll(() => posts).toBe(2);
  await expect(failed).toHaveCount(1);
  await checkPage(page);
});

test.describe("without JavaScript", () => {
  test.use({ javaScriptEnabled: false });

  test("a rename is a plain post that loads the page", async ({ page, foreman }) => {
    await openSecond(page, foreman);
    await nameField(page).fill("Plain base");
    await renameButton(page).click();
    await expect(page).toHaveURL(/\/worlds\/second\?renamed=Plain\+base$/);
    await expect(page.locator("main h1")).toHaveText("Plain base");
    await expect(page.locator("#toasts")).toContainText("Renamed to Plain base.");

    await nameField(page).fill("BASE");
    await renameButton(page).click();
    await expect(page.locator("#error-summary")).toContainText("Another world already has this name");
  });
});
