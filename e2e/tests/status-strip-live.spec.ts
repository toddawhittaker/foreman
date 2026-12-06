import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, image21, live, stateBadge } from "./foreman.js";

// SPEC 16.3, DESIGN 6 (Shell) and 7.5: the status strip follows the server's
// state live on every signed-in page, not only on Server, Console and Chat.
// Signed-out pages open no stream.

test.use({ fakeGameOn: true });

test("the status strip follows the server's state on pages that are not Server", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  const strip = page.locator("header.site #site-state");
  const tab = page.locator("#nav-lamp");

  // A Settings page follows a start made from another tab.
  await page.goto("/settings/general");
  await expect(strip).toContainText("Stopped");
  await expect(page.locator("[sse-connect]")).toHaveCount(1);
  const other = await page.context().newPage();
  await other.goto("/");
  // The Server page keeps its own stream and opens no second one.
  await expect(other.locator("[sse-connect]")).toHaveCount(1);
  await other.getByRole("button", { name: "Start server" }).click();
  await expect(stateBadge(other)).toHaveText("Running", live);
  await other.close();
  await expect(strip).toContainText("Running", live);
  await expect(tab).toContainText("Running", live);

  // Worlds follows a crash.
  await page.goto("/worlds");
  await expect(strip).toContainText("Running");
  await fakeGame!.call("/hold-restarts", { name: "foreman-base", on: true });
  await fakeGame!.call("/crash", { name: "foreman-base" });
  await expect(strip).toContainText("Crashed", live);
  await expect(tab).toContainText("Crashed", live);
  await expect(page.locator("main h1")).toBeVisible();
  await expect(page.locator("#live-lost")).toHaveCount(0);
});

test("signed-out pages open no stream", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("[sse-connect]")).toHaveCount(0);
});

// SPEC 7.9, 16.3: after a switch the strip names the new world with its
// state, on a page with a stream of its own (Console) and on one that follows
// the strip's (Settings), without a reload.
test("after a switch the strip names the new world live", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  const name = page.locator("body > header.site .site-world");
  await page.goto("/settings/general");
  await expect(name).toHaveText("Base");
  const consolePage = await page.context().newPage();
  await consolePage.goto("/console");
  const consoleName = consolePage.locator("body > header.site .site-world");
  await expect(consoleName).toHaveText("Base");

  const other = await page.context().newPage();
  await other.goto("/worlds/second");
  await other.getByRole("link", { name: "Switch to this world" }).click();
  await other.getByRole("button", { name: "Switch to Second" }).click();
  await expect(other.locator("#server-title", { hasText: "Second" })).toBeVisible(live);
  await expect(stateBadge(other)).toHaveText("Running", live);
  await other.close();

  await expect(name).toHaveText("Second", live);
  await expect(page.locator("header.site #site-state")).toContainText("Running", live);
  await expect(consoleName).toHaveText("Second", live);
  await expect(page.locator("#live-lost")).toHaveCount(0);
  await checkPage(page);
  await checkPage(consolePage);
});
