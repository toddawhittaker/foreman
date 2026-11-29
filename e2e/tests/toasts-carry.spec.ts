import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, openMenu, pickLanguage } from "./foreman.js";
import type { Page } from "@playwright/test";

// DESIGN 6, "Toasts": a toast still showing when the page goes comes back on
// the next load of the same page, such as a form's redirect back to it, with
// its time left and above the new one; another page drops it, and once it
// closes it is gone. The account menu's theme and language forms go back to
// the page without the result parameters, so they never bring a toast back.

const toasts = (page: Page) => page.locator("#toasts > [data-toast]");
const tops = (page: Page) => toasts(page).evaluateAll((els) => els.map((el) => ({ text: el.textContent!.replace(/\s+/g, " ").trim(), y: el.getBoundingClientRect().top })));

async function bothThemes(page: Page) {
  for (const theme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await checkPage(page);
  }
}

test("two switches on the API tokens page show both toasts, the older above", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(toasts(page)).toHaveText(["Done: Turned MCP access on."]);
  await page.getByRole("button", { name: "Turn on REST API access" }).click();
  await expect(page.locator("#api-state")).toContainText("REST API access is on.");
  // Newest first in the region, drawn newest last: the carried one is above.
  await expect(toasts(page)).toHaveText(["Done: Turned REST API access on.", "Done: Turned MCP access on."]);
  const [rest, mcp] = await tops(page);
  expect(mcp.y).toBeLessThan(rest.y);
  // The carried one was read out on the page it came from, not again.
  await page.waitForTimeout(300);
  await expect(page.locator("#announcer")).toHaveText("Done: Turned REST API access on.");
  await bothThemes(page);

  // Coming to the same page again keeps those still showing; closed, they
  // are gone for good.
  await page.goto("/settings/api-tokens");
  await expect(toasts(page)).toHaveCount(2);
  while ((await toasts(page).count()) > 0) await toasts(page).first().locator("[data-toast-close]").click();
  await page.goto("/settings/api-tokens");
  await expect(page.locator("#api-state")).toContainText("REST API access is on.");
  await expect(toasts(page)).toHaveCount(0);
});

// A reload or Back shows no toast again (DESIGN 6, "Shown once"), carried or not.
test("a reload or Back does not bring a toast back", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/general");
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(toasts(page)).toHaveCount(1);
  await page.reload();
  await expect(page.locator("#mcp-state")).toContainText("MCP access is on.");
  await expect(toasts(page)).toHaveCount(0);
  await page.getByRole("button", { name: "Turn off MCP access" }).click();
  await expect(toasts(page)).toHaveCount(1);
  await page.goto("/settings/general");
  await page.goBack();
  await expect(page.locator("#mcp-state")).toContainText("MCP access is off.");
  await expect(toasts(page)).toHaveCount(0);
});

test("a toast goes with its page: another path drops it", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(toasts(page)).toHaveCount(1);
  await page.goto("/settings/general");
  await expect(page.locator("main h1")).toBeVisible();
  await expect(toasts(page)).toHaveCount(0);
  await page.goto("/settings/api-tokens");
  await expect(toasts(page)).toHaveCount(0);
});

test("a carried toast keeps only the time it had left", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(toasts(page)).toHaveCount(1);
  await page.mouse.move(0, 0);
  await page.waitForTimeout(9_000);
  await page.goto("/settings/api-tokens");
  await expect(toasts(page)).toHaveCount(1);
  // Of its 15 s about 6 are left, so it is gone well before a whole 15 s.
  await expect(toasts(page)).toHaveCount(0, { timeout: 9_000 });
});

test("an error toast still open is carried too", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/general");
  await page.evaluate(() => {
    const t = document.createElement("template");
    t.innerHTML = `<div class="toast toast--error" data-toast><p class="toast__text"><strong>Error:</strong> <span data-toast-text>Kept.</span></p><button type="button" class="toast__close" aria-label="Close this message" data-toast-close></button></div>`;
    document.getElementById("toasts")!.prepend(t.content.firstElementChild!);
  });
  await page.goto("/settings/general");
  await expect(toasts(page)).toHaveText(["Error: Kept."]);
  await page.waitForTimeout(300);
  await expect(page.locator("#alerts")).toHaveText("");
});

test("the page works without storage", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "sessionStorage", { get() { throw new Error("blocked"); } });
  });
  await createAdmin(page);
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(toasts(page)).toHaveText(["Done: Turned MCP access on."]);
  await page.getByRole("button", { name: "Turn off MCP access" }).click();
  await expect(toasts(page)).toHaveText(["Done: Turned MCP access off."]);
});

// The Worlds list's unarchive toast: the theme and the language forms come
// back to /worlds, never to /worlds?unarchived=, so neither shows it again.
test("the theme and language menus never bring an unarchive toast back", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second");
  await page.getByRole("button", { name: "Archive world", exact: true }).click();
  await expect(page.locator("h1 .badge")).toHaveText("Archived");
  await page.goto("/worlds");
  await page.locator("#archived-worlds summary").click();
  await page.locator("#act-unarchive-second").click();
  await expect(toasts(page)).toHaveCount(1);
  await expect(toasts(page)).toContainText("Second is unarchived.");
  await expect(page.locator("details.menu input[name=return]").first()).toHaveValue("/worlds");
  await bothThemes(page);

  // Still showing, it is carried once, not shown twice.
  await openMenu(page);
  await page.getByRole("button", { name: "Dark", exact: true }).click();
  await expect(page).toHaveURL(/\/worlds$/);
  await expect(toasts(page)).toHaveCount(1);
  // Closed, the theme form brings nothing back.
  await toasts(page).locator("[data-toast-close]").click();
  await expect(toasts(page)).toHaveCount(0);
  await openMenu(page);
  await page.getByRole("button", { name: "Light", exact: true }).click();
  await expect(page).toHaveURL(/\/worlds$/);
  await expect(page.locator("ul.worlds > li")).toHaveCount(2);
  await expect(toasts(page)).toHaveCount(0);
  // Nor does the language form.
  await pickLanguage(page, "de");
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
  await expect(page).toHaveURL(/\/worlds$/);
  await expect(toasts(page)).toHaveCount(0);
  await pickLanguage(page, "en");
  await expect(toasts(page)).toHaveCount(0);
});

// A toast is words in the language of the page it was drawn on: the language
// form reloads the page in the new one, so nothing is carried across it
// (DESIGN 6, "Toasts", Carried).
test("a toast still showing is not carried into another language", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second");
  await page.getByRole("button", { name: "Archive world", exact: true }).click();
  await expect(page.locator("h1 .badge")).toHaveText("Archived");
  await page.goto("/worlds");
  await page.locator("#archived-worlds summary").click();
  await page.locator("#act-unarchive-second").click();
  await expect(toasts(page)).toContainText("Second is unarchived.");
  // The toast may cover the menu's buttons for its few seconds (DESIGN 6,
  // "Toasts"), so the language is chosen by keyboard.
  await openMenu(page);
  await page.locator("details.menu__langs > summary").focus();
  await page.keyboard.press("Enter");
  await page.locator('details.menu button[name="lang"][value="de"]').focus();
  await page.keyboard.press("Enter");
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
  await expect(page.locator("ul.worlds > li")).toHaveCount(2);
  await expect(toasts(page)).toHaveCount(0);
});

// A toast that stays until closed (an error, a link) would otherwise come
// back on any later visit to the path: an entry older than 10 s is dropped.
for (const [age, carried] of [[11_000, false], [2_000, true]] as const) {
  test(`an entry ${age / 1000} s old is ${carried ? "carried" : "dropped"}`, async ({ page }) => {
    await createAdmin(page);
    const other = await page.context().newPage();
    await other.addInitScript((ms) => {
      // Seeded after the page that left has gone, once.
      if (sessionStorage.getItem("seeded")) return;
      sessionStorage.setItem("seeded", "1");
      const html = `<div class="toast toast--error" data-toast><p class="toast__text"><strong>Error:</strong> <span data-toast-text>Old news.</span></p><button type="button" class="toast__close" aria-label="Close this message" data-toast-close></button></div>`;
      sessionStorage.setItem("foreman.toasts", JSON.stringify({ path: "/settings/general", at: Date.now() - ms, lang: "en", kept: [{ html, ms: null }] }));
    }, age);
    await other.goto("/settings/general");
    await expect(other.locator("main h1")).toBeVisible();
    await other.waitForTimeout(300);
    await expect(toasts(other)).toHaveCount(carried ? 1 : 0);
    await other.close();
  });
}

// The carried toast lands above the page's own new one and pushes it down:
// that shift slides over 330 ms, the carried one fades in, and with reduced
// motion both land at once (DESIGN 6, "Toasts", Place).
for (const motion of ["no-preference", "reduce"] as const) {
  test(`a carried toast's arrival ${motion === "reduce" ? "moves nothing under reduced motion" : "slides the new toast down"}`, { tag: "@looks" }, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: motion });
    await page.addInitScript(() => {
      const log: { text: string; keys: string; ms: unknown }[] = [];
      (window as unknown as { __anims: typeof log }).__anims = log;
      const real = Element.prototype.animate;
      Element.prototype.animate = function (this: Element, kf: Keyframe[], o?: KeyframeAnimationOptions | number) {
        log.push({ text: (this.textContent || "").replace(/\s+/g, " ").trim(), keys: JSON.stringify(kf), ms: typeof o === "number" ? o : o?.duration });
        return real.call(this, kf, o);
      };
    });
    await createAdmin(page);
    await page.goto("/settings/api-tokens");
    await page.getByRole("button", { name: "Turn on MCP access" }).click();
    await expect(toasts(page)).toHaveCount(1);
    await page.getByRole("button", { name: "Turn on REST API access" }).click();
    await expect(toasts(page)).toHaveText(["Done: Turned REST API access on.", "Done: Turned MCP access on."]);
    const log = await page.evaluate(() => (window as unknown as { __anims: { text: string; keys: string; ms: unknown }[] }).__anims);
    if (motion === "reduce") {
      expect(log).toEqual([]);
      await bothThemes(page);
      return;
    }
    const fresh = log.filter((a) => a.text.includes("REST API access on"));
    expect(fresh.length, "the new toast slides").toBe(1);
    expect(fresh[0].keys).toContain("translateY");
    expect(fresh[0].ms).toBe(330);
    const old = log.filter((a) => a.text.includes("MCP access on"));
    expect(old.length, "the carried toast fades in").toBe(1);
    expect(old[0].keys).toContain("opacity");
    expect(old[0].ms).toBe(330);
    await bothThemes(page);
  });
}
