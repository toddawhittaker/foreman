import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, redrawn, inPlace, recordSaid, said, version20, makeZip } from "./foreman.js";
import type { Page } from "@playwright/test";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { expectBusy, expectIdle } from "./busy.js";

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
  await inPlace(page, () => renameButton(page).click(), "Rename");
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

  await rename(page, "Second base");
  await expect(page.locator("main h1")).toHaveText("Second base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Second base."]);
  await expect(page).toHaveURL(/\/worlds\/second$/);
  // Focus comes back to the button that was pressed.
  await expect(renameButton(page)).toBeFocused();
  // foremanSay (text.js) fills the announcer a moment after the toast lands;
  // the record starts once the first toast has been read, or it would catch
  // that first reading and take it for a second one.
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Second base.");

  // The first toast is still showing, so it stays, under the new one, and
  // does not slide in again. Only the new one is read out.
  await recordSaid(page);
  await rename(page, "Main base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Main base.", "Done: Renamed to Second base."]);
  await expect(toasts(page).nth(1)).toHaveAttribute("data-carried", "");
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Main base.");
  expect((await said(page)).join(" "), "the carried toast is not read again").not.toContain("Second base");
  await checkPage(page);
});

test("a refused rename swaps in place and its error summary takes focus", async ({ page, foreman }) => {
  await openSecond(page, foreman);

  await rename(page, "BASE");
  await expect(page.locator("#error-summary")).toContainText("Another world already has this name");
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(nameField(page)).toHaveAttribute("aria-invalid", "true");
  await expect(page.locator("main h1")).toHaveText("Second");
  await checkPage(page);
});

test("a rename on a world gone since swaps in the error page and its heading takes focus", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  rmSync(join(foreman.dataDir, "worlds", "second"), { recursive: true, force: true });

  await rename(page, "Gone base");
  const heading = page.locator("main h1");
  await expect(heading).not.toHaveText("Second");
  await expect(heading, "the error page's name is read first").toBeFocused();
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

test("an error page's heading just under the pinned top bar is brought clear of it as it takes focus", async ({ page, foreman }) => {
  // The bar is pinned only on a window at least 40rem tall.
  await page.setViewportSize({ width: 1280, height: 700 });
  await openSecond(page, foreman);
  const long = `<!doctype html><html lang="en"><body><main id="main"><h1>Gone</h1>${"<p>A line of the error page.</p>".repeat(200)}</main></body></html>`;
  await page.route("**/worlds/second/rename", (route) => route.fulfill({ status: 404, contentType: "text/html", body: long }));
  await nameField(page).fill("Gone base");
  // The window's top sits just above where the new heading will start, a
  // few pixels down, under the bar. The button is pressed without scrolling.
  const bar = await page.locator("body > header.site").evaluate((h) => h.getBoundingClientRect().bottom);
  expect(bar, "the top bar is pinned at this width").toBeGreaterThan(0);
  // Scroll anchoring would move the page as <main> is replaced; off, the
  // heading lands just where the old <main>'s content started.
  await page.evaluate(() => {
    document.documentElement.style.overflowAnchor = "none";
    const main = document.getElementById("main")!;
    const top = main.getBoundingClientRect().top + window.scrollY + parseFloat(getComputedStyle(main).paddingTop);
    window.scrollTo({ top: top - 8, behavior: "instant" });
  });
  await redrawn(page, "main", () => renameButton(page).evaluate((b) => (b as HTMLButtonElement).click()));
  const heading = page.locator("main h1");
  await expect(heading).toHaveText("Gone");
  await expect(heading).toBeFocused();
  await expect.poll(() => heading.evaluate((h) => h.getBoundingClientRect().top), { message: "clear of the top bar" }).toBeGreaterThanOrEqual(bar);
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

// Once swap.js loads another page, the old one stays live until that page
// arrives. The pressed button stays busy and the form sends nothing more in
// that time, and a drop zone keeps its bar, so a second press cannot run the
// action twice (#1241).

type Seen = { bar: boolean; busy: string };

// Holds the next page's load at url, and, once it starts, looks at the old
// page, presses the button named press again, and looks once more. Playwright's
// locators and page.evaluate wait for a pending load to finish, so the page
// does this itself, woken by beforeunload, and sends what it saw through an
// exposed function without waiting for its reply.
async function pressWhileLeaving(page: Page, url: string, press: string) {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route(url, async (route) => {
    if (route.request().resourceType() !== "document") return route.continue();
    await held;
    await route.continue();
  });
  const seen: Seen[] = [];
  await page.exposeFunction("__seen", (s: Seen) => void seen.push(s));
  await page.evaluate((press) => {
    const report = (window as unknown as { __seen: (s: Seen) => void }).__seen;
    const look = (): Seen => ({
      bar: !!document.querySelector<HTMLElement>(".dropzone__sending:not([hidden])"),
      busy: document.querySelector("#main button[aria-busy='true']")?.textContent?.trim() ?? "",
    });
    addEventListener("beforeunload", () => {
      setTimeout(() => {
        report(look());
        const button = Array.from(document.querySelectorAll<HTMLButtonElement>("#main button")).find((b) => b.textContent?.trim() === press);
        if (button && button.form) button.form.requestSubmit(button);
        setTimeout(() => report(look()), 500);
      }, 300);
    }, { once: true });
  }, press);
  return { seen, release };
}

test("while another page loads, the pressed button stays busy and a second press sends nothing", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  await page.route("**/worlds/second/rename", (route) => {
    posts++;
    return route.continue({ url: route.request().url().replace("/second/", "/base/") });
  });
  const { seen, release } = await pressWhileLeaving(page, "**/worlds/base?renamed=*", "Rename world");
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(2);
  expect(posts, "the second press is not sent").toBe(1);
  expect(seen[0].busy, "the pressed button stays busy").toBe("Rename world");
  expect(seen[1].busy, "the button is still busy").toBe("Rename world");
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  await expect(page.locator("main h1")).toContainText("Moved base");
  expect(posts).toBe(1);
});

test("while another page loads after an upload, the drop zone keeps its bar", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds/base/saves");
  let posts = 0;
  await page.route("**/worlds/base/saves", (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    return route.fulfill({ status: 303, headers: { Location: "/worlds/base" } });
  });
  const { seen, release } = await pressWhileLeaving(page, "**/worlds/base", "Upload save");
  await page.locator("#save-file").setInputFiles({ name: "held.zip", mimeType: "application/zip", buffer: makeZip({ "level/level.dat0": "x" }) });
  await page.getByRole("button", { name: "Upload save" }).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(2);
  expect(posts, "the second press is not sent").toBe(1);
  expect(seen[0], "the bar and the busy mark stay").toEqual({ bar: true, busy: "Upload save" });
  expect(seen[1]).toEqual({ bar: true, busy: "Upload save" });
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  expect(posts).toBe(1);
});

// A load that is stopped (Esc, the Stop button, window.stop()) never comes,
// so the page is idle again: the button, the drop zone, "Working" and the
// busy toast all end, and a press posts again. Chromium reports the stopped
// load as the Navigation API's navigateerror.

type Look = { bar: boolean; locked: boolean; busy: string; leaving: boolean; busyToasts: number; alerts: string; announcer: string; toasts: string[]; heard: string[] };

// Holds the next page's load at url and, once it starts, runs steps on the
// old page from inside it, as pressWhileLeaving does: "look" sends what the
// page shows, "press NAME" presses that button, "stop" stops the load, and
// "wait MS" waits. heard is every sentence the live regions read since the
// page was set up, in order, as recordSaid keeps them.
async function whileLeaving(page: Page, url: string, steps: string[]) {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route(url, async (route) => {
    if (route.request().resourceType() !== "document") return route.continue();
    await held;
    await route.continue().catch(() => {});
  });
  const seen: Look[] = [];
  await page.exposeFunction("__look", (s: Look) => void seen.push(s));
  await page.evaluate((steps) => {
    const report = (window as unknown as { __look: (s: Look) => void }).__look;
    const text = (id: string) => document.getElementById(id)?.textContent?.trim() ?? "";
    const heard: string[] = [];
    for (const id of ["announcer", "alerts"]) {
      const region = document.getElementById(id);
      if (region) new MutationObserver(() => region.textContent!.trim() && heard.push(region.textContent!.trim())).observe(region, { childList: true, characterData: true, subtree: true });
    }
    const look = (): Look => ({
      bar: !!document.querySelector<HTMLElement>(".dropzone__sending:not([hidden])"),
      locked: !!document.querySelector("#main input[type=file]:disabled"),
      busy: document.querySelector("#main button[aria-busy='true']")?.textContent?.trim() ?? "",
      leaving: !!document.querySelector("form[data-leaving]"),
      busyToasts: document.querySelectorAll('#toasts > [data-toast-key="swap-busy"]').length,
      alerts: text("alerts"),
      announcer: text("announcer"),
      toasts: Array.from(document.querySelectorAll("#toasts > [data-toast]:not([data-closing])"), (t) => t.textContent!.replace(/\s+/g, " ").trim()),
      heard: heard.slice(),
    });
    const run = async () => {
      for (const step of steps) {
        const [what, arg] = [step.split(" ")[0], step.slice(step.indexOf(" ") + 1)];
        if (what === "look") report(look());
        else if (what === "stop") window.stop();
        else if (what === "wait") await new Promise((done) => setTimeout(done, Number(arg)));
        else if (what === "press") {
          const button = Array.from(document.querySelectorAll<HTMLButtonElement>("#main button")).find((b) => b.textContent?.trim() === arg);
          if (button && button.form) button.form.requestSubmit(button);
        }
      }
    };
    addEventListener("beforeunload", () => setTimeout(run, 300), { once: true });
  }, steps);
  return { seen, release };
}

const wait = "Error: Another change is still running. Wait for it to finish, then try again.";

test("a stopped load leaves the page idle, and a press posts again", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  await page.route("**/worlds/second/rename", (route) => {
    posts++;
    return route.continue({ url: route.request().url().replace("/second/", "/base/") });
  });
  const { seen, release } = await whileLeaving(page, "**/worlds/base?renamed=*", [
    "press Rename world",
    "wait 1200",
    "look",
    "stop",
    "wait 100",
    "look",
    "press Rename world",
    "wait 500",
    "look",
  ]);
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(3);
  // The press on the busy button itself is dropped and says nothing new (DESIGN 7.1).
  expect(seen[0], "while it loads").toMatchObject({ busy: "Rename world", leaving: true, busyToasts: 0 });
  expect(seen[1], "once stopped").toMatchObject({ busy: "", leaving: false, busyToasts: 0 });
  expect(seen[1].announcer, "Working is no longer said").not.toBe("Working");
  expect(posts, "one post each press").toBe(2);
  expect(seen[0].announcer, "Working is said again while it loads").toBe("Working");
  expect(seen[2], "the second post loads another page").toMatchObject({ busy: "Rename world", leaving: true });
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  expect(posts).toBe(2);
});

test("a stopped load after an upload ends the drop zone's bar, and a press uploads again", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds/base/saves");
  let posts = 0;
  await page.route("**/worlds/base/saves", (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    return route.fulfill({ status: 303, headers: { Location: "/worlds/base" } });
  });
  const { seen, release } = await whileLeaving(page, "**/worlds/base", ["look", "stop", "wait 100", "look", "press Upload save", "wait 500", "look"]);
  await page.locator("#save-file").setInputFiles({ name: "held.zip", mimeType: "application/zip", buffer: makeZip({ "level/level.dat0": "x" }) });
  await page.getByRole("button", { name: "Upload save" }).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(3);
  expect(seen[0], "while it loads").toMatchObject({ bar: true, locked: true, busy: "Upload save", leaving: true });
  expect(seen[1], "once stopped").toMatchObject({ bar: false, locked: false, busy: "", leaving: false });
  expect(posts, "one post each press").toBe(2);
  expect(seen[2]).toMatchObject({ bar: true, busy: "Upload save", leaving: true });
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  expect(posts).toBe(2);
});

// Adds another in-place form to <main>, with one button, Other, that posts
// to action, which the test answers or aborts.
async function addOtherForm(page: Page, action: string) {
  await page.evaluate((action) => {
    const other = document.createElement("form");
    other.method = "post";
    other.action = action;
    for (const [k, v] of Object.entries({ "hx-post": action, "hx-select": "#main", "hx-target": "#main", "hx-swap": "outerHTML", "hx-sync": "this:drop", "data-in-place": "" })) other.setAttribute(k, v);
    other.innerHTML = '<button type="submit" id="other-submit">Other</button>';
    document.getElementById("main")!.prepend(other);
    (window as unknown as { htmx: { process: (el: Element) => void } }).htmx.process(other);
  }, action);
}

// A held Enter on another control repeats its press every few
// milliseconds; the busy toast shows once and is read once, not glued into
// one long sentence.
test("a burst of presses while another page loads shows and reads the busy toast once", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  await page.route("**/worlds/second/rename", (route) => {
    posts++;
    return route.continue({ url: route.request().url().replace("/second/", "/base/") });
  });
  let others = 0;
  await page.route("**/worlds/second/nowhere", (route) => {
    others++;
    return route.abort();
  });
  await addOtherForm(page, "/worlds/second/nowhere");
  const burst = Array.from({ length: 6 }, () => ["press Other", "wait 30"]).flat();
  const { seen, release } = await whileLeaving(page, "**/worlds/base?renamed=*", [...burst, "wait 300", "look"]);
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(1);
  expect(seen[0]).toMatchObject({ busyToasts: 1, alerts: wait });
  expect(posts).toBe(1);
  expect(others, "the other form is not sent").toBe(0);
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
});

// The change was made, but the page that would say so never came, so the
// page that stays shows the answer's toast and reads it (DESIGN 6 "Toasts").
test("a stopped load shows and reads the answer's toast on the page that stays", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.route("**/worlds/second/rename", (route) => route.continue({ url: route.request().url().replace("/second/", "/base/") }));
  const { seen, release } = await whileLeaving(page, "**/worlds/base?renamed=*", ["stop", "wait 600", "look"]);
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(1);
  expect(seen[0], "the page is idle").toMatchObject({ busy: "", leaving: false });
  expect(seen[0].toasts).toEqual(["Done: Renamed to Moved base."]);
  expect(seen[0].heard, "read once").toEqual(["Done: Renamed to Moved base."]);
  release();
  await expect(page).toHaveURL(/\/worlds\/second$/);
  await expect(toasts(page)).toHaveText(["Done: Renamed to Moved base."]);
  await expect(page.locator("#announcer")).toHaveText("Done: Renamed to Moved base.");
});

// A repeat on another control within 2 s of the busy toast is a held key
// and adds nothing; a press after that is a new one, so the toast is drawn
// and read again (SPEC 17.1).
test("while another page loads, a press 2 s after the busy toast shows and reads it again", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  await page.route("**/worlds/second/rename", (route) => {
    posts++;
    return route.continue({ url: route.request().url().replace("/second/", "/base/") });
  });
  await page.route("**/worlds/second/nowhere", (route) => route.abort());
  await addOtherForm(page, "/worlds/second/nowhere");
  const { seen, release } = await whileLeaving(page, "**/worlds/base?renamed=*", [
    "press Other",
    "wait 300",
    "press Other",
    "wait 300",
    "look",
    "wait 1700",
    "press Other",
    "wait 300",
    "look",
  ]);
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(2);
  const waits = (l: Look) => l.heard.filter((h) => h === wait);
  expect(seen[0], "a repeat at 300 ms").toMatchObject({ busyToasts: 1, alerts: wait });
  expect(waits(seen[0]), "read once").toEqual([wait]);
  expect(seen[1], "a press after 2 s").toMatchObject({ busyToasts: 1, alerts: wait });
  expect(waits(seen[1]), "read again").toEqual([wait, wait]);
  expect(posts).toBe(1);
  release();
  await expect(page).toHaveURL(/\/worlds\/base$/);
});

// A load already under way when the answer comes, such as a link pressed
// while the post ran, is cancelled by the answer's own load, and the
// navigateerror for it comes at once. The post is then leaving for the
// answer's page, so the page stays busy.
test("an answer that cancels a load already under way keeps the page busy", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  let freePost = () => {};
  const postHeld = new Promise<void>((done) => (freePost = done));
  await page.route("**/worlds/second/rename", async (route) => {
    posts++;
    await postHeld;
    await route.continue({ url: route.request().url().replace("/second/", "/base/") });
  });
  let away = false;
  await page.route("**/worlds/second?away=1", async (route) => {
    away = true;
    await new Promise(() => {});
  });
  let freeLoad = () => {};
  const loadHeld = new Promise<void>((done) => (freeLoad = done));
  await page.route("**/worlds/base?renamed=*", async (route) => {
    if (route.request().resourceType() !== "document") return route.continue();
    await loadHeld;
    await route.continue().catch(() => {});
  });
  const seen: { busy: string; leaving: boolean }[] = [];
  await page.exposeFunction("__cancelled", (s: { busy: string; leaving: boolean }) => void seen.push(s));
  await page.evaluate(() => {
    const report = (window as unknown as { __cancelled: (s: { busy: string; leaving: boolean }) => void }).__cancelled;
    (window as unknown as { navigation: EventTarget }).navigation.addEventListener("navigateerror", () =>
      setTimeout(
        () =>
          report({
            busy: document.querySelector("#main button[aria-busy='true']")?.textContent?.trim() ?? "",
            leaving: !!document.querySelector("form[data-leaving]"),
          }),
        300,
      ),
    );
  });
  await nameField(page).fill("Moved base");
  await renameButton(page).click();
  await expect.poll(() => posts).toBe(1);
  await page.evaluate(() => void setTimeout(() => location.assign("/worlds/second?away=1")));
  await expect.poll(() => away).toBe(true);
  freePost();
  await expect.poll(() => seen.length, { timeout: 10_000 }).toBe(1);
  expect(seen[0], "still leaving for the answer's page").toEqual({ busy: "Rename world", leaving: true });
  freeLoad();
  await expect(page).toHaveURL(/\/worlds\/base$/);
  await expect(page.locator("main h1")).toContainText("Moved base");
  expect(posts).toBe(1);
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

// An upload's drop zone reads its own progress (dropzone.js), so a slow post
// that sends a file never says "Working" too (DESIGN 7.10). The file field
// may sit outside its form and name it with form=, as on the review page.
test("a slow post that sends a file from a field outside its form does not say Working", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  await page.evaluate(() => {
    const form = (document.getElementById("rename-submit") as HTMLButtonElement).form!;
    form.id = "rename-form";
    const field = document.createElement("input");
    field.type = "file";
    field.name = "file";
    field.id = "outside-file";
    field.setAttribute("form", "rename-form");
    form.after(field);
  });
  await page.locator("#outside-file").setInputFiles({ name: "mod_1.0.0.zip", mimeType: "application/zip", buffer: Buffer.from("PK") });
  await recordSaid(page);
  const release = await holdRename(page);
  await nameField(page).fill("Slow base");
  await inPlace(page, async () => {
    await renameButton(page).click();
    await page.waitForTimeout(1600);
    release();
  });
  expect(await said(page), "no Working").not.toContain("Working");
});

// Two different forms posting at once: the second answer would land in a
// <main> the first one's swap has already replaced, saved but never shown.
// So the second is not sent while the first runs.
test("a second in-place form is not sent while another one's post runs", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  // A second form on the page, posting to the same handler.
  await page.evaluate(() => {
    const form = (document.getElementById("rename-submit") as HTMLButtonElement).form!;
    const other = form.cloneNode(true) as HTMLFormElement;
    other.id = "other-form";
    other.querySelector("button")!.id = "other-submit";
    other.querySelector("input[name=name]")!.removeAttribute("id");
    form.after(other);
    (window as unknown as { htmx: { process: (el: Element) => void } }).htmx.process(other);
  });
  let posts = 0;
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/worlds/second/rename", async (route) => {
    posts++;
    await held;
    await route.continue();
  });
  await nameField(page).fill("First base");
  await page.locator("#other-form input[name=name]").fill("Other base");
  await inPlace(page, async () => {
    await page.locator("#rename-submit").click();
    await expect.poll(() => posts).toBe(1);
    await recordSaid(page);
    await page.locator("#other-submit").click();
    await page.waitForTimeout(300);
    expect(posts, "the second form is not sent").toBe(1);
    await expect(page.locator("#other-submit")).not.toHaveAttribute("aria-busy", "true");
    // The dropped press says so, seen and heard; a repeat while it shows
    // adds nothing.
    await expect(toasts(page)).toHaveText([wait]);
    await expect.poll(() => said(page)).toEqual([wait]);
    await page.locator("#other-submit").click();
    await page.waitForTimeout(300);
    await expect(toasts(page)).toHaveText([wait]);
    expect(await said(page)).toEqual([wait]);
    expect(posts, "nor the repeat").toBe(1);
    release();
  });
  await expect(page.locator("main h1")).toHaveText("First base");
  // Nothing runs any more, so the busy toast is gone, not left saying so.
  await expect(toasts(page)).toHaveText(["Done: Renamed to First base."]);
  expect(posts).toBe(1);
});

test("a press while an upload runs is not sent and says why", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds/base/saves");
  let uploads = 0;
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/worlds/base/saves", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    uploads++;
    await held;
    await route.continue();
  });
  await page.locator("#save-file").setInputFiles({ name: "held.zip", mimeType: "application/zip", buffer: makeZip({ "level/level.dat0": "x" }) });
  const upload = page.getByRole("button", { name: "Upload save" });
  // Another in-place form of the page, posting nowhere real.
  await addOtherForm(page, "/worlds/base/saves/nowhere");
  let others = 0;
  await page.route("**/worlds/base/saves/nowhere", (route) => {
    others++;
    return route.abort();
  });
  await inPlace(page, async () => {
    await upload.click();
    await expect.poll(() => uploads).toBe(1);
    await page.locator("#other-submit").click();
    await expect(toasts(page)).toHaveText(["Error: Another change is still running. Wait for it to finish, then try again."]);
    expect(others, "the other form is not sent").toBe(0);
    release();
  });
  expect(others).toBe(0);
});

// The active world's name in the top bar sits outside <main>, so an
// in-place rename updates it from the answer (DESIGN 5).
test("renaming the active world in place renames it in the top bar", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds/base");
  const barName = page.locator("body > header.site .site-world");
  await expect(barName).toHaveText("Base");
  await rename(page, "Home base");
  await expect(page.locator("main h1")).toContainText("Home base");
  await expect(barName).toHaveText("Home base");
  await expect(barName).toHaveAttribute("aria-hidden", "true");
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
  "with no icon among the Server actions": (page) => page.evaluate(() => document.getElementById("rename-submit")!.parentElement!.classList.add("server-actions")),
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
        if (!kind.includes("no icon")) expect(`${look.ringSize}px`, `${kind}: the ring takes the icon's size`).toBe(idle);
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

test("the pressed button is busy while the rename runs, keeps focus, and a second press sends nothing", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let posts = 0;
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/worlds/second/rename")) posts++;
  });
  const release = await holdRename(page);
  await nameField(page).fill("Slow base");
  await renameButton(page).focus();
  const swapped = redrawn(page, "main", () => page.keyboard.press("Enter"));
  await expectBusy(renameButton(page), "Rename world");
  // Pressed again by key, by pointer and by Enter in the field: all dropped
  // before htmx sees them, and none says anything new, as the busy look
  // and "Working" already say it runs (DESIGN 7.1).
  await page.keyboard.press("Enter");
  await renameButton(page).click({ force: true });
  await nameField(page).press("Enter");
  await renameButton(page).focus();
  await page.waitForTimeout(300);
  expect(posts, "the second press is not sent").toBe(1);
  await expect(page.locator('#toasts > [data-toast-key="swap-busy"]')).toHaveCount(0);
  await expectBusy(renameButton(page), "Rename world");
  await checkPage(page);
  release();
  await swapped;
  await expect(page.locator("main h1")).toHaveText("Slow base");
  await expectIdle(renameButton(page));
  expect(posts).toBe(1);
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
  // The same button, never swapped, is idle again.
  await expectIdle(renameButton(page));
  expect(await mark(page)).toBe(1);
  expect(posts, "the post is never sent again").toBe(1);

  // A second failure replaces the first toast rather than stacking.
  await renameButton(page).click();
  await expect.poll(() => posts).toBe(2);
  await expect(failed).toHaveCount(1);
  await checkPage(page);
});

// A refused favorite rename puts focus on its field, which its error
// describes, so the refusal is read out where it is (DESIGN 7.2).
test("a refused favorite rename takes focus to its field", async ({ page, foreman }) => {
  await createAdmin(page);
  const ids = { "Shared pack": "0123456789abcdef", "Other pack": "fedcba9876543210" };
  for (const [name, id] of Object.entries(ids)) {
    const dir = join(foreman.dataDir, "favorites", id);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "favorite.json"), JSON.stringify({
      name, created_at: "2026-11-15T00:00:00Z", source_world: "Base", game_version: version20,
      space_age: false, has_map_settings: false, format_version: 1, left_out: [], mods: [],
    }));
  }
  await page.goto("/favorites");
  const id = ids["Shared pack"];
  await page.locator(`#favorite-${id}-rename`).locator("xpath=ancestor::details").locator("summary").click();
  await page.locator(`#favorite-${id}-rename`).fill("other PACK");
  await inPlace(page, () => page.locator(`#act-favorite-rename-${id}`).click(), "Rename");
  const field = page.locator(`#favorite-${id}-rename`);
  await expect(field).toBeFocused();
  await expect(field).toHaveAccessibleDescription(/^Error: Another favorite already has this name\./);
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
