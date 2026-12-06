import { test, expect, createAdmin, seedWorld, image21, live, type Foreman, type FakeGame } from "./foreman.js";
import type { Page } from "@playwright/test";

// The Server page during a stop's countdown (SPEC 7.6, 16.3): the time left
// is the server's, whatever the device's clock says, and the player list is
// who is online now.
test.use({ fakeGameOn: true });

const container = "foreman-base";
const badge = (page: Page) => page.locator("main h1 .state");
const warn = (page: Page) => page.locator(".steps li").filter({ hasText: "Warn players" });

async function stopWithAlice(page: Page, f: Foreman, g: FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(badge(page)).toHaveText("Stopped", live);
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(badge(page)).toHaveText("Running", live);
  await g.call("/join", { name: container, player: "alice" });
  await expect(page.locator("#pr-alice")).toBeVisible(live);
  await page.getByRole("link", { name: "Stop server" }).click();
  await page.locator("#countdown").fill("120");
  await page.getByRole("button", { name: "Stop server" }).click();
  await expect(warn(page)).toContainText(/\d+ seconds left/, live);
}

test("a device whose clock is an hour off still counts down the server's time left", async ({ page, foreman, fakeGame }) => {
  await page.clock.install({ time: Date.now() - 3_600_000 });
  await stopWithAlice(page, foreman, fakeGame!);
  await page.clock.runFor(1_000);
  const n = Number((await warn(page).innerText()).match(/(\d+) seconds left/)![1]);
  expect(n).toBeGreaterThan(100);
  expect(n).toBeLessThanOrEqual(120);
  await page.clock.runFor(10_000);
  const later = Number((await warn(page).innerText()).match(/(\d+) seconds left/)![1]);
  expect(n - later).toBeGreaterThanOrEqual(9);
  expect(n - later).toBeLessThanOrEqual(11);
});

test("the player list follows joins and leaves during the countdown", async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await stopWithAlice(page, foreman, g);
  await g.call("/join", { name: container, player: "bob" });
  await expect(page.locator("#pr-bob")).toBeVisible(live);
  await g.call("/leave", { name: container, player: "alice" });
  await expect(page.locator("#pr-alice")).toHaveCount(0, live);
  await expect(page.getByRole("button", { name: "Cancel stop" })).toBeVisible();
});

// A device that sleeps stops its monotonic clock (performance.now) in some
// browsers; the wall clock still moves, so the count must follow it.
test("the countdown keeps moving while the monotonic clock stands still", async ({ page, foreman, fakeGame }) => {
  await page.addInitScript(() => {
    performance.now = () => 0;
  });
  await stopWithAlice(page, foreman, fakeGame!);
  const first = await warn(page).innerText();
  await expect(warn(page)).not.toHaveText(first, { timeout: 5_000 });
});
