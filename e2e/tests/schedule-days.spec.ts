import { test, expect, checkPage, createAdmin, seedWorld, image21, live, type FakeGame } from "./foreman.js";
import type { Page } from "@playwright/test";

// SPEC 7.12: the restart schedule's days and Skip next restart, on the
// schedule page and beside the next restart on the Server page.

test.use({ timezoneId: "UTC" });

const days = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

async function running(page: Page, f: Parameters<typeof seedWorld>[0], g: FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
  await expect.poll(async () => (await page.request.get("/")).text(), live).toContain("state--running");
}

test("the days are all ticked at first, and a schedule runs on the days left ticked", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  const group = page.getByRole("group", { name: "Days" });
  for (const day of days) await expect(group.getByLabel(day)).toBeChecked();
  await checkPage(page);

  for (const day of ["Tuesday", "Wednesday", "Friday", "Saturday", "Sunday"]) await group.getByLabel(day).uncheck();
  await page.getByRole("button", { name: "Save schedule" }).click();
  await expect(page.locator("#toasts .toast--success")).toContainText("Saved. The next restart is");
  await expect(page.locator("#schedule-state")).toContainText("Foreman restarts the active world at 04:00 (UTC) on the days ticked below. Next restart:");
  // The next restart falls on a Monday or a Thursday.
  const next = await page.locator("#schedule-state time").getAttribute("datetime");
  expect([1, 4]).toContain(new Date(next!).getUTCDay());
  await expect(group.getByLabel("Monday")).toBeChecked();
  await expect(group.getByLabel("Thursday")).toBeChecked();
  await expect(group.getByLabel("Sunday")).not.toBeChecked();
  await checkPage(page);
});

test("a schedule with no day ticked is refused", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  const group = page.getByRole("group", { name: "Days" });
  for (const day of days) await group.getByLabel(day).uncheck();
  await page.getByRole("button", { name: "Save schedule" }).click();
  const summary = page.locator("#error-summary");
  await expect(summary).toBeFocused();
  await expect(summary.getByRole("link")).toHaveText(["Tick at least one day."]);
  await expect(page.locator("#schedule-days-error")).toContainText("Tick at least one day.");
  await expect(group.getByLabel("Monday")).toHaveAttribute("aria-invalid", "true");
  await checkPage(page);
  // The summary's link takes focus to the first day.
  await summary.getByRole("link").click();
  await expect(group.getByLabel("Monday")).toBeFocused();
  await page.goto("/settings/restart-schedule");
  await expect(page.locator("#schedule-state")).toHaveText("No restart is scheduled.");
});

test("skip the next restart on the schedule page, then undo it", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  await page.getByRole("button", { name: "Save schedule" }).click();
  await expect(page.locator("#schedule-state")).toContainText("every day at 04:00 (UTC)");
  const first = await page.locator("#schedule-state time").getAttribute("datetime");

  await page.getByRole("button", { name: "Skip next restart" }).click();
  await expect(page.locator("#toasts .toast--success", { hasText: "Skipped the restart at" })).toBeVisible();
  // Focus moves to the control that replaced the one pressed (SPEC 17.9).
  await expect(page.getByRole("button", { name: "Undo skip" })).toBeFocused();
  const note = page.locator("#schedule-skip-note");
  await expect(note).toContainText("is skipped, so the next one is");
  await expect(note.locator("time").first()).toHaveAttribute("datetime", first!);
  // The next restart is now the day after the skipped one.
  const after = new Date(new Date(first!).getTime() + 24 * 3600 * 1000).toISOString().replace(".000Z", "Z");
  await expect(page.locator("#schedule-state time")).toHaveAttribute("datetime", after);
  await checkPage(page);

  // It is stored: a fresh load still shows it.
  await page.goto("/settings/restart-schedule");
  await expect(note).toBeVisible();
  await page.getByRole("button", { name: "Undo skip" }).click();
  await expect(note).toHaveCount(0);
  await expect(page.locator("#schedule-state time")).toHaveAttribute("datetime", first!);
  await expect(page.getByRole("button", { name: "Skip next restart" })).toBeFocused();

  // Saving the schedule clears a skip.
  await page.getByRole("button", { name: "Skip next restart" }).click();
  await expect(note).toBeVisible();
  await page.getByRole("button", { name: "Save schedule" }).click();
  // The first save's toast can still be showing, carried over the reload
  // above. Its "in N hours" differs from this one's when the two saves fall
  // either side of a half hour, so match only the toast this save made.
  await expect(page.locator("#toasts .toast--success:not([data-carried])", { hasText: "Saved. The next restart is" })).toBeVisible();
  await expect(note).toHaveCount(0);
});

test.describe("with a running game", () => {
  test.use({ fakeGameOn: true });

  test("skip the next restart on the Server page, then undo it", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await running(page, foreman, fakeGame!);
    expect(
      (await page.request.post("/settings/restart-schedule", { form: { enabled: "on", time: "04:00", zone: "UTC", limit_hours: "1" }, maxRedirects: 0 })).status(),
    ).toBe(303);
    await page.goto("/");
    const next = page.locator("#act-schedule time");
    const first = await next.getAttribute("datetime");

    await page.getByRole("button", { name: "Skip next restart" }).click();
    const note = page.locator("#schedule-skip-note");
    await expect(note).toContainText("is skipped, so the next one is");
    await expect(page.locator("#toasts .toast--success", { hasText: "Skipped the restart at" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Undo skip" })).toBeFocused();
    await expect(note.locator("time").first()).toHaveAttribute("datetime", first!);
    await expect(next).not.toHaveAttribute("datetime", first!);
    await expect(page).toHaveURL("/");
    await checkPage(page);

    // The schedule page shows the same skip.
    await page.goto("/settings/restart-schedule");
    await expect(page.locator("#schedule-skip-note time").first()).toHaveAttribute("datetime", first!);

    await page.goto("/");
    await page.getByRole("button", { name: "Undo skip" }).click();
    await expect(note).toHaveCount(0);
    await expect(page.locator("#toasts .toast--success", { hasText: "Saved. The next restart is" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Skip next restart" })).toBeFocused();
    await expect(next).toHaveAttribute("datetime", first!);
    await expect(page).toHaveURL("/");
  });
});
