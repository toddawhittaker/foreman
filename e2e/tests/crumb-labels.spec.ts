import { test, expect, checkPage, createAdmin, seedWorld } from "./foreman.js";
import type { Locator } from "@playwright/test";

// The breadcrumb is navigation (DESIGN 6), and labels are sentence case at
// 13 px with capitals kept for the overline (DESIGN 2).

const style = (l: Locator, prop: "textDecorationLine" | "textDecorationColor" | "textTransform" | "fontSize") =>
  l.evaluate((el, p) => getComputedStyle(el)[p], prop);

test("the breadcrumb is a navigation landmark holding an ordered list", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/worlds/base/saves");

  const crumb = page.getByRole("navigation", { name: "Breadcrumb" });
  const items = crumb.locator("ol > li");
  await expect(items).toHaveCount(3);
  await expect(items.last().locator('[aria-current="page"]')).toHaveText("Saves");
  await expect(crumb.locator("[aria-current]")).toHaveCount(1);

  // Links carry an underline at rest; the current page has none.
  const link = crumb.getByRole("link", { name: "Worlds" });
  expect(await style(link, "textDecorationLine")).toBe("underline");
  expect(await style(link, "textDecorationColor")).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
  expect(await style(crumb.locator("[aria-current]"), "textDecorationLine")).toBe("none");
  await checkPage(page);

  // The chevron is a mask; with forced colours it is painted in the text
  // colour, so it does not vanish into the page.
  await page.emulateMedia({ forcedColors: "active" });
  const paint = await link.evaluate((el) => [getComputedStyle(el, "::after").backgroundColor, getComputedStyle(document.body).backgroundColor]);
  expect(paint[0], "the chevron's paint differs from the page").not.toBe(paint[1]);
  expect(paint[0], "the chevron is in the text colour").toBe(await page.evaluate(() => getComputedStyle(document.body).color));
  await page.emulateMedia({ forcedColors: "none" });
});

test("column heads, fact names and the context row over a title are sentence case", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);

  await page.goto("/worlds/base/saves");
  const head = page.locator('main table th[scope="col"]').first();
  expect(await style(head, "textTransform")).toBe("none");
  expect(await style(head, "fontSize")).toBe("13px");

  await page.goto("/worlds/base");
  const fact = page.locator("main .facts dt").first();
  expect(await style(fact, "textTransform")).toBe("none");
  expect(await style(fact, "fontSize")).toBe("13px");

  await page.goto("/worlds");
  expect(await style(page.locator("main .eyebrow").first(), "textTransform")).toBe("none");
  await checkPage(page);
});

test("a Settings page opens with its breadcrumb in place of the overline", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  const crumb = page.getByRole("navigation", { name: "Breadcrumb" });
  await expect(crumb.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/settings/general");
  await expect(crumb.locator('li:last-child [aria-current="page"]')).toHaveText("Restart schedule");
  await expect(page.locator("main .eyebrow")).toHaveCount(0);
  await checkPage(page);
});

test("an area's own page names the area where its sub-pages' breadcrumb does", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  const box = async (l: Locator) => {
    const b = await l.evaluate((el) => {
      const r = document.createRange();
      r.selectNodeContents(el);
      const t = r.getBoundingClientRect();
      return { x: t.x, y: t.y, h: t.height, size: getComputedStyle(el).fontSize };
    });
    return b;
  };

  await page.goto("/worlds");
  const plain = await box(page.locator("main .pagehead__crumb .eyebrow"));
  await page.goto("/favorites");
  const linked = await box(page.getByRole("navigation", { name: "Breadcrumb" }).getByRole("link", { name: "Worlds" }));

  expect(plain.size, "the same text size").toBe(linked.size);
  expect(Math.abs(plain.x - linked.x), "the same left edge").toBeLessThan(0.5);
  expect(Math.abs(plain.y - linked.y), "the same top").toBeLessThan(0.5);
  expect(Math.abs(plain.h - linked.h), "the same line height").toBeLessThan(0.5);
});
