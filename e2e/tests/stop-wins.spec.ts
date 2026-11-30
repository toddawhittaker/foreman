import { test, expect, checkPage, createAdmin, seedWorld, stateBadge, live, image21 } from "./foreman.js";
import type { Page } from "@playwright/test";

// SPEC 7.6, 17.9, DESIGN 7.3, 7.5: a Stop asked while a start runs wins. The
// admin chose it, so the start's result is a note under its own heading,
// never a failed start in red, and the Stop's success is said as done.
test.use({ fakeGameOn: true, fakeGameLoadDelay: "8s" });

// Every sentence #announcer reads, in order, from now on.
async function recordAnnouncer(page: Page) {
  await page.evaluate(() => {
    const said: string[] = [];
    (window as unknown as { said: string[] }).said = said;
    const region = document.getElementById("announcer")!;
    new MutationObserver(() => {
      const text = region.textContent!.trim();
      if (text) said.push(text);
    }).observe(region, { childList: true, characterData: true, subtree: true });
  });
}
const said = (page: Page) => page.evaluate(() => (window as unknown as { said: string[] }).said);

test("a stop during a start reads as a note, and the stop as done", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);

  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.getByRole("heading", { name: "Starting the server", level: 2 })).toBeVisible(live);
  await expect(page.locator("ol.steps [aria-current=step]")).toContainText("Wait for the game to load", live);
  // The Start button's post loaded the page again; the stop comes after.
  await recordAnnouncer(page);
  expect((await page.request.post("/worlds/base/stop", { form: { countdown: "0" }, maxRedirects: 0 })).status()).toBe(303);

  await expect(stateBadge(page)).toHaveText("Stopped", live);
  const note = page.locator("main .message--note").filter({ hasText: "The start ended because a stop was asked" });
  await expect(note).toBeVisible(live);
  await expect(note.locator("strong").first()).toHaveText("Note:");
  await expect(page.locator("#toasts .toast--success")).toContainText("The server is stopped.", live);
  await expect(page.locator("main .message--error")).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "The start failed" })).toHaveCount(0);

  // The stop's done is read, and nothing is read as an error. The note
  // lands a moment before the stop's result, in an update of its own, so a
  // screen reader may hear the newer sentence in its place, never it twice.
  await expect.poll(async () => (await said(page)).join(" | "), live).toContain("The server is stopped.");
  const all = await said(page);
  expect(all.join(" | ")).not.toContain("Error");
  expect(all.filter((s) => s.includes("The start ended")).length, all.join(" | ")).toBeLessThan(2);
  await checkPage(page);

  // A load after it says the same.
  await page.reload();
  await expect(page.locator("main .message--note")).toContainText("The start ended because a stop was asked");
  await expect(page.locator("main .message--error")).toHaveCount(0);
});
