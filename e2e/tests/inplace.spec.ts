import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, redrawn } from "./foreman.js";
import type { Page } from "@playwright/test";

// A form whose answer is its own page swaps <main> in place (swap.js): no
// reload, no new history entry, the toasts on screen stay, a refusal shows
// in place with the error summary focused, the pressed button is busy while
// the post runs, and a post that gets no answer says so and changes nothing
// (SPEC 17, DESIGN 6 "Toasts"). The World page's Rename form is the pilot.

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
  // does not slide in again.
  await rename(page, "Main base");
  await expect(toasts(page)).toHaveText(["Done: Renamed to Main base.", "Done: Renamed to Second base."]);
  await expect(toasts(page).nth(1)).toHaveAttribute("data-carried", "");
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

test("the pressed button is busy while the rename runs, and stays enabled", async ({ page, foreman }) => {
  await openSecond(page, foreman);
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/worlds/second/rename", async (route) => {
    await held;
    await route.continue();
  });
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
