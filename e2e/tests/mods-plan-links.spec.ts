import { test, expect, planRow, checkPage, setUpModsWorld, live, version20, stateBadge } from "./foreman.js";
import { expectBusy } from "./busy.js";
import type { Page } from "@playwright/test";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 14.7, 14.10: over plain HTTP to a host that is not localhost a
// browser sends no Sec-Fetch-Site, so the review page works a plan out at
// once only for an htmx request. Foreman's own links into the plan go with
// htmx, so a person using Foreman never meets the "Show the plan" button.
// The test serves over localhost, where the browser does send the header,
// so every request drops it here, as a plain HTTP host's would.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };
const panel = (page: Page) => page.locator("#plan-panel");
const hit = (page: Page, name: string) => page.locator(`#mod-${name}-hit`);

// The browser will not let a route drop a Sec-Fetch header, so each request
// for the plan page, the one page that reads it, is sent from the test
// instead, with every header but those, and its answer is handed back.
async function asPlainHTTP(page: Page) {
  await page.route((url) => url.pathname.endsWith("/mods/plan"), async (route) => {
    const headers = { ...(await route.request().allHeaders()) };
    for (const k of Object.keys(headers)) if (k.startsWith("sec-fetch-")) delete headers[k];
    const response = await route.fetch({ headers, maxRedirects: 0 });
    await route.fulfill({ response });
  });
}

// SPEC 16.3, 17.24: a way into the plan draws the whole page as a load of
// its address draws it: the top menu's current tab, the return address of
// the menus' and the token banner's forms, the status strip and the stream
// that keeps it live, the title and the user menu's name. Back to a page
// brings the same back. shell reads those parts; a stream's address is
// compared by path, as its query follows what the page has shown.
async function shell(page: Page) {
  return page.evaluate(() => ({
    title: document.title,
    tabs: Array.from(document.querySelectorAll("header.site nav a[aria-current]"), (a) => `${a.getAttribute("href")} ${a.getAttribute("aria-current")}`),
    returns: Array.from(document.querySelectorAll<HTMLInputElement>('input[name="return"]'), (i) => i.value),
    streams: Array.from(document.querySelectorAll("[sse-connect]"), (s) => `${s.closest("main") ? "main" : "strip"} ${new URL(s.getAttribute("sse-connect")!, location.href).pathname}`),
    strip: document.getElementById("site-strip")?.textContent?.trim(),
    lamp: document.getElementById("nav-lamp")?.textContent?.trim(),
    menu: document.querySelector("details.menu > summary")?.getAttribute("aria-label"),
  }));
}

// The page shown now has the parts a load of its address draws, read from
// a load of it in another tab, which is not plain HTTP, so it gets the plan.
async function expectAsLoaded(page: Page) {
  const loaded = await page.context().newPage();
  await loaded.goto(page.url());
  await expect(loaded.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
  const want = await shell(loaded);
  await loaded.close();
  await expect.poll(() => shell(page)).toEqual(want);
}

test.describe("links into the plan over plain HTTP", () => {
  test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
    for (const [name, versions] of Object.entries({ "fp-up1": ["1.0.0", "1.1.0"], "fp-up2": ["1.0.0", "1.2.0"] })) {
      for (const v of versions) await fakePortal!.add(name, v, ["base >= 2.0"]);
    }
    await fakePortal!.add("fp-lamp", "1.0.0", ["base >= 2.0"]);
    await setUpModsWorld(page, foreman, fakeGame!, { ...world, mods: { "fp-up1": "2.0", "fp-up2": "2.0" } });
    await asPlainHTTP(page);
  });

  test("a page load of the plan's address waits for its button", async ({ page }) => {
    // Proves the header is gone: a load, which sends no HX-Request, asks first.
    await page.goto("/worlds/base/mods/plan?kind=update");
    await expect(page.getByRole("button", { name: "Show the plan" })).toBeVisible();
  });

  test("Update all shows the plan, at its own address, with focus on its heading", { tag: "@looks" }, async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await expect(page.locator("#mod-status")).toContainText("2 mods have an update for this game version.", live);
    await page.getByRole("link", { name: "Update all" }).click();
    const heading = page.getByRole("heading", { level: 1, name: "Update the mods of Base?" });
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused();
    await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?kind=update$/);
    await expect(page).toHaveTitle(/Update the mods of Base\?/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-up1")).toContainText("1.0.0 to 1.1.0");
    await checkPage(page);
    // Back is the Mods tab again.
    await page.goBack();
    await expect(page).toHaveURL(/\/worlds\/base\/mods$/);
    await expect(page.getByRole("link", { name: "Update all" })).toBeVisible();
  });

  test("Review and install shows the plan", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-lamp");
    await hit(page, "fp-lamp").getByRole("button", { name: "Add fp-lamp to the plan", exact: true }).click();
    await expect(hit(page, "fp-lamp")).toContainText("In plan");
    await panel(page).getByRole("link", { name: "Review and install 1 mod" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Install fp-lamp in Base?" })).toBeVisible();
    await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?kind=install$/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-lamp")).toBeVisible();
  });

  // A plan drawn into the page by a link answers its controls at once: the
  // version is chosen the moment the select shows, before htmx's settle
  // delay would have passed (SPEC 9.14).
  test("a version chosen right after Change version redraws the plan", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByRole("row", { name: /fp-up1/ }).locator("details.row-menu > summary").click();
    await page.getByRole("link", { name: "Change version fp-up1", exact: true }).click();
    await page.getByLabel("Version of fp-up1").selectOption("1.1.0");
    await expect(planRow(page, "fp-up1")).toContainText("1.0.0 to 1.1.0");
  });

  test("a link on the Mods tab draws the plan as a load does, and Back draws the tab again", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await expect(page.locator("#mod-status")).toContainText("2 mods have an update for this game version.", live);
    await page.getByRole("link", { name: "Update all" }).click();
    const heading = page.getByRole("heading", { level: 1, name: "Update the mods of Base?" });
    await expect(heading).toBeFocused();
    await expectAsLoaded(page);
    // The top bar came with the page, and its menu and About still work.
    const menu = page.locator("details.menu");
    await menu.locator("> summary").click();
    await expect(menu).toHaveAttribute("open", "");
    await page.keyboard.press("Escape");
    await expect(menu).not.toHaveAttribute("open", "");
    await expect(menu.locator("> summary")).toBeFocused();
    await menu.locator("> summary").click();
    await page.getByRole("link", { name: "About" }).click();
    await expect(page.locator("#about-dialog")).toBeVisible();
    await page.getByRole("button", { name: "Close" }).click();
    await expect(page.locator("#about-dialog")).toBeHidden();
    await expect(menu.locator("> summary")).toBeFocused();

    // Back: the Mods tab as a load draws it, focus on the link that left it, and its search still sends.
    await page.goBack();
    await expect(page).toHaveURL(/\/worlds\/base\/mods$/);
    await expect(page.getByRole("link", { name: "Update all" })).toBeFocused();
    await expectAsLoaded(page);
    await page.getByLabel("Mod name").fill("fp-lamp");
    await expect(hit(page, "fp-lamp")).toBeVisible();
    await checkPage(page);
  });

  // DESIGN 7.1: a link into the plan waits as a button does while the plan
  // loads, says "Working" after a second, and a second press sends nothing
  // and says nothing new.
  test("a link into the plan is busy while the plan loads", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await expect(page.locator("#mod-status")).toContainText("2 mods have an update for this game version.", live);
    let asked = 0;
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route((url) => url.pathname.endsWith("/mods/plan"), async (route) => {
      asked++;
      await held;
      await route.fallback();
    });
    const link = page.getByRole("link", { name: "Update all" });
    await link.click();
    await expectBusy(link);
    await expect(page.locator("#announcer")).toHaveText("Working");
    await link.click({ force: true });
    await page.waitForTimeout(300);
    await expect(page.locator('#toasts [data-toast-key="swap-busy"]')).toHaveCount(0);
    await checkPage(page);
    release();
    await expect(page.getByRole("heading", { level: 1, name: "Update the mods of Base?" })).toBeFocused();
    expect(asked, "the second press is not sent").toBe(1);
    await expect(page.locator("#announcer")).toHaveText("");
  });

  // SPEC 9.2: a plan with a conflict is drawn in place too, with its fix.
  test("a plan with a conflict shows it in place", async ({ page, fakePortal }) => {
    await fakePortal!.add("fp-clash", "1.0.0", ["base >= 2.0", "! fp-up1"]);
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-clash");
    await hit(page, "fp-clash").getByRole("button", { name: "Add fp-clash to the plan", exact: true }).click();
    await expect(hit(page, "fp-clash")).toContainText("In plan");
    await panel(page).getByRole("link", { name: "Review and install 1 mod" }).click();
    await expect(page.locator("#plan-conflicts")).toContainText("cannot run together with");
    await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?kind=install$/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
  });

  // DESIGN 7.1: the Plan panel's buttons wait in the one busy shape, never
  // disabled, so focus stays on them.
  test("a Plan panel button is busy, not disabled, while its change runs", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-lamp");
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route("**/worlds/base/mods/plan/mods", async (route) => {
      await held;
      await route.continue();
    });
    const add = hit(page, "fp-lamp").getByRole("button", { name: "Add fp-lamp to the plan", exact: true });
    await add.click();
    await expectBusy(add);
    release();
    await expect(hit(page, "fp-lamp")).toContainText("In plan");
    const remove = panel(page).getByRole("button", { name: "Remove fp-lamp from the plan" });
    await expect(remove).toBeVisible();
    await expect(remove).not.toHaveAttribute("aria-busy", /.*/);
  });
});

// SPEC 14.10: step 1's post passed the cross-origin check, so it sends the
// person to the plan of a favorite's mods by its draft's address, which
// shows the plan at once over plain HTTP, with no script involved.
test.describe("step 1 from a favorite over plain HTTP", () => {
  const favID = "0123456789abcdef";

  test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
    await fakePortal!.add("fp-signs", "1.0.0", ["base >= 2.0"]);
    await setUpModsWorld(page, foreman, fakeGame!, world);
    const dir = join(foreman.dataDir, "favorites", favID);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "favorite.json"), JSON.stringify({
      name: "Shared pack", created_at: "2026-11-15T00:00:00Z", source_world: "Base", game_version: version20,
      space_age: false, has_map_settings: false, format_version: 1, left_out: [],
      mods: [{ name: "fp-signs", version: "1.0.0", title: "Signs of the Factory" }],
    }));
    await asPlainHTTP(page);
  });

  test("Next: Mods lands on the plan, not its button", async ({ page }) => {

    await page.goto("/favorites");
    await page.getByRole("link", { name: "Generate a world from Shared pack" }).click();
    await page.getByLabel("World name").fill("From pack");
    await page.getByRole("button", { name: "Next: Mods" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Install fp-signs in From pack?" })).toBeVisible();
    await expect(page).toHaveURL(/\/worlds\/from-pack\/mods\/plan\?draft=[\w-]+$/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-signs")).toContainText("1.0.0");
    await expect(page.locator("#toasts [data-toast]")).toContainText("Generated From pack from the favorite.");
  });

  // SPEC 14.10: a plan the portal cannot answer says so, and its Try again,
  // an htmx request that passes the gate, draws the same address again,
  // in place of its own history entry. The portal has not been asked about
  // fp-signs, so nothing Foreman kept answers for it.
  test("Try again draws the plan the portal failed, without a new history entry", async ({ page, fakePortal }) => {
    await fakePortal!.setDown(true);
    await page.goto("/favorites");
    await page.getByRole("link", { name: "Generate a world from Shared pack" }).click();
    await page.getByLabel("World name").fill("From pack");
    await page.getByRole("button", { name: "Next: Mods" }).click();
    const retry = page.getByRole("link", { name: "Try again" });
    await expect(retry).toBeVisible();
    // The toast's one-time parameter leaves the address first (DESIGN 6, "Toasts").
    await expect(page).toHaveURL(/\/worlds\/from-pack\/mods\/plan\?draft=[\w-]+$/);
    const at = page.url();
    const entries = await page.evaluate(() => history.length);
    await fakePortal!.setDown(false);
    await retry.click();
    await expect(planRow(page, "fp-signs")).toContainText("1.0.0");
    await expect(page.getByRole("heading", { level: 1, name: "Install fp-signs in From pack?" })).toBeFocused();
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    expect(page.url()).toBe(at);
    expect(await page.evaluate(() => history.length)).toBe(entries);
  });
});

// SPEC 16.3: the Server page's live stream sits in its <main>. Its offer
// into the plan, taken while the game starts, draws the plan as a load
// does, with the strip's own stream, so the strip still follows the start.
test.describe("an offer on the Server page while the game starts", () => {
  test.use({ fakeGameLoadDelay: "12s" });
  const spaceAge = { version: version20, fixture: "2.0.77-space-age.zip", spaceAge: true };
  const mods = { "visible-planets": { factorio: "2.0", version: "1.5.5", deps: ["base >= 2.0", "space-age >= 2.0"] } };

  test("draws the plan whole, and the strip still follows the game", async ({ page, foreman, fakeGame, fakePortal }) => {
    await fakePortal!.add("visible-planets", "1.7.2", ["base >= 2.0", "space-age >= 2.0"]);
    // The game starts with the mod while the portal cannot be asked (SPEC 7.4).
    await fakePortal!.setDown(true);
    await setUpModsWorld(page, foreman, fakeGame!, { ...spaceAge, mods });
    await asPlainHTTP(page);
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(stateBadge(page)).toHaveText("Starting", live);
    await fakePortal!.setDown(false);
    await page.goto("/");
    await expect(stateBadge(page)).toHaveText("Starting");
    const notice = page.locator("#mods-notice");
    await expect(notice).toContainText("cannot join", live);
    await notice.getByRole("link", { name: "Update visible-planets" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Update visible-planets in Base?" })).toBeFocused();
    await expect(page.locator("header.site #site-state")).toContainText("Starting");
    await expect(page.locator("main [sse-connect]")).toHaveCount(0);
    await expect(page.locator("header.site #site-state")).toContainText("Running", live);
    await expect(page.locator("#nav-lamp")).toContainText("Running");
    await expectAsLoaded(page);
  });
});

// SPEC 16.3, WCAG 2.4.3: Back from the plan to the Server page brings the
// page back with focus on the link that left it, its live stream open
// again, and a player who joined meanwhile said once, not one who joined
// before it left. The mods notice is not drawn again, so a screen reader
// does not read it twice.
test.describe("Back from the plan to the Server page", () => {
  const spaceAge = { version: version20, fixture: "2.0.77-space-age.zip", spaceAge: true };
  const mods = { "visible-planets": { factorio: "2.0", version: "1.5.5", deps: ["base >= 2.0", "space-age >= 2.0"] } };
  const said = (page: Page) => page.evaluate(() => (window as unknown as { said: string[] }).said);

  test("keeps focus and the notice, and says only the new join, once", async ({ page, foreman, fakeGame, fakePortal }) => {
    await fakePortal!.add("visible-planets", "1.7.2", ["base >= 2.0", "space-age >= 2.0"]);
    // The game starts with the mod while the portal cannot be asked (SPEC 7.4).
    await fakePortal!.setDown(true);
    await setUpModsWorld(page, foreman, fakeGame!, { ...spaceAge, mods, start: true });
    await fakePortal!.setDown(false);
    await asPlainHTTP(page);
    await page.goto("/");
    const notice = page.locator("#mods-notice");
    await expect(notice).toContainText("cannot join", live);
    // Every sentence the announcer takes, on this page and the ones htmx
    // draws in its <body>, which stays.
    await page.evaluate(() => {
      const w = window as unknown as { said: string[] };
      w.said = [];
      new MutationObserver((changes) => {
        const a = changes.map((c) => (c.target instanceof Element ? c.target : c.target.parentElement)?.closest("#announcer")).find(Boolean);
        if (a && a.textContent!.trim()) w.said.push(a.textContent!.trim());
      }).observe(document.body, { childList: true, subtree: true, characterData: true });
    });
    await fakeGame!.call("/join", { name: "foreman-base", player: "alice" });
    await expect.poll(async () => (await said(page)).some((s) => s.includes("alice joined.")), live).toBe(true);

    await notice.getByRole("link", { name: "Update visible-planets" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Update visible-planets in Base?" })).toBeFocused();
    await fakeGame!.call("/join", { name: "foreman-base", player: "bob" });
    await page.goBack();
    await expect(page).toHaveURL(/\/$/);
    const link = notice.getByRole("link", { name: "Update visible-planets" });
    await expect(link).toBeFocused();
    await link.evaluate((a) => ((a as unknown as { kept: boolean }).kept = true));
    // The stream is open again: bob shows in the players panel, and is said.
    await expect(page.locator("#server-players")).toContainText("bob", live);
    await expect.poll(async () => (await said(page)).some((s) => s.includes("bob")), live).toBe(true);
    await page.waitForTimeout(1500);
    // One sentence can name several players ("alice, bob joined.").
    const all = await said(page);
    expect(all.filter((s) => s.includes("alice")), "alice's join is said once").toEqual(["alice joined."]);
    expect(all.filter((s) => s.includes("bob")), "bob's join is said once").toEqual(["bob joined."]);
    expect(await link.evaluate((a) => (a as unknown as { kept?: boolean }).kept), "the notice is not drawn again").toBe(true);
    await expect(link).toBeFocused();
    await checkPage(page);
  });
});

// WCAG 2.4.3: Back from the plan gives focus to what was pressed to leave,
// so a keyboard user far down a long Mods list keeps their place: for a
// link in a row's menu, that menu's button. The menu comes back closed, so
// it neither reads as expanded nor covers the next row.
test.describe("Back from the plan on a long Mods list", () => {
  test("focus goes back to the row's menu, closed, where the page was", async ({ page, foreman, fakeGame }) => {
    const mods: Record<string, string> = {};
    for (let i = 1; i <= 30; i++) mods[`fp-m${String(i).padStart(2, "0")}`] = "2.0";
    await setUpModsWorld(page, foreman, fakeGame!, { ...world, mods });
    await asPlainHTTP(page);
    await page.goto("/worlds/base/mods");
    const row = page.locator("details.mod-menu").filter({ has: page.locator('a[href$="name=fp-m30"]') });
    const summary = row.locator("> summary");
    await summary.focus();
    await page.keyboard.press("Enter");
    await expect(row).toHaveAttribute("open", "");
    await row.getByRole("link", { name: /^Disable/ }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    await expect(page).toHaveURL(/kind=disable&name=fp-m30$/);
    await page.goBack();
    await expect(page).toHaveURL(/\/worlds\/base\/mods$/);
    await expect(summary).toBeFocused();
    await expect(page.locator("details.row-menu[open]")).toHaveCount(0);
    expect(await page.evaluate(() => window.scrollY), "the page is where it was").toBeGreaterThan(0);
    await expect(summary).toBeInViewport();

    // What was pressed is given focus once: Forward to the plan and Back
    // again, focus starts at the page's heading, not at mod 30's menu.
    await page.goForward();
    await expect(page).toHaveURL(/kind=disable&name=fp-m30$/);
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    await page.goBack();
    await expect(page).toHaveURL(/\/worlds\/base\/mods$/);
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    await expect(summary).not.toBeFocused();
  });
});
