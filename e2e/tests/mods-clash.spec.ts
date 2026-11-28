import { test, expect, checkPage, setUpModsWorld, version20, tabTo } from "./foreman.js";
import type { Page } from "@playwright/test";

// SPEC 9.1, DESIGN 7.7 and 8.11: a search row whose mod may not run in the
// world carries a caution at its end, a warning toggletip that opens on hover,
// on keyboard focus and on a tap, says why and what to do, and stays after
// the row is redrawn; "+" stays enabled.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const hit = (page: Page, name: string) => page.locator(`#mod-${name}-hit`);
const caution = (page: Page) => hit(page, "fp-clash-sa").getByRole("button", { name: "Why fp-clash-sa may not run here" });
const words = (page: Page) => page.locator("#mod-fp-clash-sa-clash");

test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
  // The world has Space Age off, and this mod needs it.
  await fakePortal!.add("fp-clash-sa", "1.0.0", ["space-age >= 2.0.0"]);
  await fakePortal!.add("fp-clash-ok", "1.0.0");
  await setUpModsWorld(page, foreman, fakeGame!, { version: version20, fixture: "2.0.77-no-space-age.zip" });
});

test("a clashing row's caution opens on hover and on focus, and survives a redraw", { tag: "@looks" }, async ({ page }) => {
  await page.goto("/worlds/base/mods");
  await page.getByLabel("Mod name").fill("fp-clash");
  await expect(hit(page, "fp-clash-ok")).toBeVisible();
  await expect(hit(page, "fp-clash-ok").locator("button.tip")).toHaveCount(0);
  await expect(caution(page)).toBeVisible();
  await expect(words(page)).toBeHidden();
  await expect(hit(page, "fp-clash-sa").getByRole("button", { name: "Add fp-clash-sa to the plan" })).toBeEnabled();

  await caution(page).hover();
  await expect(words(page)).toBeVisible();
  await expect(words(page)).toHaveText("fp-clash-sa needs Space Age. Turn Space Age on for this world, or pick another mod.");
  await checkPage(page);
  await page.mouse.move(0, 0);
  await expect(words(page)).toBeHidden();

  await tabTo(page, caution(page));
  await expect(words(page)).toBeVisible();
  await expect(caution(page)).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.press("Escape");
  await expect(words(page)).toBeHidden();

  // "+" redraws the row in place; the caution comes back with it and still opens.
  await hit(page, "fp-clash-sa").getByRole("button", { name: "Add fp-clash-sa to the plan" }).click();
  await expect(hit(page, "fp-clash-sa")).toContainText("In plan");
  await expect(caution(page)).toBeVisible();
  await caution(page).click();
  await expect(words(page)).toBeVisible();
  await checkPage(page);
});
