import { test, expect, checkPage, createAdmin, openMenu, seedWorld, signOut } from "./foreman.js";
import type { Page } from "@playwright/test";
import { languages, t } from "./i18n.js";
import { chooseLanguage } from "./i18n-shared.js";

// The header (DESIGN 6, Shell): the rusty wordmark, linking home; the
// nav; the user menu with the languages and Sign out. Every project runs
// these, so they hold at 1280 and 320 px in both themes.

const phone = (page: Page) => (page.viewportSize()?.width ?? 1000) <= 320;

test("the wordmark links home, is named Foreman, and is sharp on a 2x screen", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds");
  const home = page.getByRole("link", { name: "Foreman", exact: true });
  await expect(home).toHaveAttribute("href", "/");
  const logo = home.locator("img");
  // The wordmark's alt text is the link's name.
  await expect(logo).toHaveAttribute("alt", "Foreman");
  // The 296 px file drawn at 148 px, so a 2x screen gets every pixel.
  await expect(logo).toHaveAttribute("src", /wordmark-296\.webp\?v=\w+/);
  const size = (await logo.boundingBox())!;
  // 46 px tall in the bar, 28 px at 320 px, so the live world's name has the room.
  if (phone(page)) expect(size.height).toBe(28);
  else expect(size.height).toBe(46);
  expect(size.width).toBeGreaterThan(size.height * 3);
  await home.click();
  await expect(page).toHaveURL("/");
  await checkPage(page);
});

test("at 200% text the header still fits without sideways scroll", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/");
  await page.evaluate(() => {
    document.documentElement.style.fontSize = "200%";
  });
  const size = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }));
  expect(size.scroll).toBeLessThanOrEqual(size.client);
  await openMenu(page);
  const panel = await page.locator(".menu__panel").boundingBox();
  expect(panel!.x).toBeGreaterThanOrEqual(0);
  expect(panel!.x + panel!.width).toBeLessThanOrEqual(size.client);
});

// SPEC 22.2, DESIGN 6: the menu holds the language row, the theme row and
// Sign out, and opens and closes from the keyboard.
test("the user menu shows who is signed in, the languages and Sign out", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  const menu = page.locator("details.menu");
  await expect(menu.locator(":scope > summary")).toHaveText(/admin\s+English/);
  await openMenu(page);
  await expect(page.getByText("Signed in as admin")).toBeVisible();
  const row = page.locator("details.menu__langs > summary");
  await expect(row).toHaveAccessibleName("Language English");
  await row.click();
  const langs = page.locator("details.menu__langs").getByRole("button");
  await expect(langs).toHaveCount(7);
  await expect(page.getByRole("button", { name: "Deutsch" })).toHaveAttribute("lang", "de");
  await checkPage(page);

  // Escape folds the open list first, then closes the menu, focus on the summary each time.
  await page.getByRole("button", { name: "Deutsch" }).focus();
  await page.keyboard.press("Escape");
  await expect(page.locator("details.menu__langs")).not.toHaveAttribute("open", "");
  await expect(row).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(menu).not.toHaveAttribute("open", "");
  await expect(menu.locator(":scope > summary")).toBeFocused();
  // A click outside closes it too.
  await openMenu(page);
  // The panel covers most of a phone, so the click lands at the very edge.
  await page.mouse.click(2, 300);
  await expect(menu).not.toHaveAttribute("open", "");

  await signOut(page);
  await expect(page).toHaveURL("/signed-out");
  // Signed out, the menu offers the languages and the theme, no Sign out.
  await openMenu(page);
  await expect(page.getByRole("button", { name: "Sign out" })).toHaveCount(0);
  await page.locator("details.menu__langs > summary").click();
  await expect(page.locator("details.menu__langs").getByRole("button")).toHaveCount(7);
});

test.describe("without JavaScript", () => {
  test.use({ javaScriptEnabled: false });

  test("the menu opens and changes the language", { tag: "@looks" }, async ({ page }) => {
    await page.goto("/setup");
    await page.locator("details.menu > summary").click();
    await page.locator("details.menu__langs > summary").click();
    await page.getByRole("button", { name: "Français" }).click();
    await expect(page.locator("html")).toHaveAttribute("lang", "fr");
    await expect(page).toHaveURL("/setup");
  });
});

// DESIGN 6, User menu: the panel is sized for its rows, not its button, so
// every language's name keeps one line and the theme buttons sit inside it,
// on a wide screen and at 390 px.
test("the user menu panel holds its rows on one line at 1920 and 390 px", { tag: "@looks" }, async ({ page }) => {
  test.skip(test.info().project.name.startsWith("phone"), "the widths are set here on desktop");
  await createAdmin(page);
  for (const width of [1920, 390]) {
    await page.setViewportSize({ width, height: 1000 });
    await openMenu(page);
    const panel = (await page.locator(".menu__panel").boundingBox())!;
    expect(panel.x).toBeGreaterThanOrEqual(0);
    expect(panel.x + panel.width).toBeLessThanOrEqual(width);
    const inside = async (sel: string) => {
      for (const b of await page.locator(sel).all()) {
        const r = (await b.boundingBox())!;
        expect(r.x).toBeGreaterThanOrEqual(panel.x);
        expect(r.x + r.width).toBeLessThanOrEqual(panel.x + panel.width);
      }
    };
    await inside(".menu__icon");
    await inside("details.menu__langs > summary");
    await page.locator("details.menu__langs > summary").click();
    // Each name is one line: its box is no taller than one line of its text.
    for (const n of await page.locator(".menu__panel .menu__name").all()) {
      const lines = await n.evaluate((e) => e.getBoundingClientRect().height / parseFloat(getComputedStyle(e).lineHeight));
      expect(lines).toBeLessThan(1.5);
    }
    await inside(".menu__langs .menu__item");
    if (width === 1920) await page.screenshot({ path: `test-results/menu-${test.info().project.name}.png` });
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
  }
});

// SPEC 17.2, 22.7; DESIGN 6, "How the bar lays out": at 320 px the live
// world's name and every state's words fit beside the logo in every
// language, each word whole: none is cut or broken inside itself. From 40 to
// 50rem in German the wordmark, the live world and the menu keep one row.
const stateKeys = ["stopped", "starting", "running", "stopping", "crashed", "crash_looping", "unknown"] as const;

// Puts word in the strip as a live update would, then says which of its
// words show cut or broken over two lines, in the strip's name and state.
const stripWords = (page: Page, word: string) =>
  page.evaluate((w) => {
    const state = document.querySelector("header.site #site-state")!;
    state.innerHTML = `<span class="lamp lamp--stopped"></span>&nbsp;${w}`;
    const bad: string[] = [];
    for (const el of [document.querySelector("header.site .site-world")!, state]) {
      const text = [...el.childNodes].find((n) => n.nodeType === Node.TEXT_NODE && n.textContent!.trim())!;
      if (el.scrollWidth > el.clientWidth + 1) bad.push(`"${el.textContent!.trim()}" is cut`);
      const s = text.textContent!;
      for (const m of s.matchAll(/[^\s ]+/g)) {
        const r = document.createRange();
        r.setStart(text, m.index!);
        r.setEnd(text, m.index! + m[0].length);
        const lines = new Set([...r.getClientRects()].map((b) => Math.round(b.top)));
        if (lines.size > 1) bad.push(`"${m[0]}" breaks over ${lines.size} lines`);
      }
    }
    return bad;
  }, word);

// In each language the header's height is the same in every state, so a
// state change never moves the page under the reader (DESIGN 6, "Controls
// stay put"). Languages may differ: in Spanish the main tabs take two rows.
test("the live world and every state keep their words whole at 320 px, in every language", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.setViewportSize({ width: 320, height: 640 });
  const bad: string[] = [];
  const moved: string[] = [];
  for (const lang of languages) {
    await chooseLanguage(page.context(), lang, foreman.url);
    await page.goto("/worlds");
    const heights = new Set<number>();
    for (const key of stateKeys) {
      for (const b of await stripWords(page, t(`server.state.${key}`, {}, lang))) bad.push(`${lang}: ${b}`);
      heights.add(Math.round((await page.locator("header.site").boundingBox())!.height));
    }
    if (heights.size > 1) moved.push(`${lang}: ${[...heights].join(", ")} px`);
  }
  expect(bad).toEqual([]);
  expect(moved, "header heights that change with the state").toEqual([]);
  await checkPage(page);
});

// Forced colours drop a mask's fill; the person badge keeps its own, or the
// narrow menu button would show only its caret.
test("the menu's person badge shows in forced colours at 320 px", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.setViewportSize({ width: 320, height: 640 });
  await page.emulateMedia({ forcedColors: "active" });
  await page.goto("/worlds");
  const badge = await page.locator("header.site .menu > summary > .menu__user").evaluate((el) => {
    const b = getComputedStyle(el, "::before");
    return { adjust: b.forcedColorAdjust, width: parseFloat(b.width) };
  });
  expect(badge).toEqual({ adjust: "none", width: 24 });
});

test("in German from 40 to 50rem the wordmark, the live world and the menu keep one row", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await chooseLanguage(page.context(), "de", foreman.url);
  for (const width of [640, 720, 800]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/worlds");
    for (const key of stateKeys) {
      await stripWords(page, t(`server.state.${key}`, {}, "de"));
      const [logo, strip, menu] = await Promise.all(["header.site > .product", "header.site #site-state", "header.site > .menu > summary"].map(async (q) => (await page.locator(q).boundingBox())!));
      const mid = (b: { y: number; height: number }) => b.y + b.height / 2;
      expect(Math.abs(mid(strip) - mid(logo)), `${width} px, ${key}: the state's row`).toBeLessThan(4);
      expect(Math.abs(mid(menu) - mid(logo)), `${width} px, ${key}: the menu's row`).toBeLessThan(4);
    }
  }
  await checkPage(page);
});
