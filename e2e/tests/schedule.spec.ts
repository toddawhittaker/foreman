import { test, expect, checkPage, createAdmin, mainNav, openMenu, pickLanguage, inPlace, recordSaid, said } from "./foreman.js";

// SPEC 7.12, DESIGN 8.15: the restart schedule page, the Foreman settings
// sub-navigation it shares with the account and notifications pages, and
// the main Settings tab that leads to them. Every project runs these, so each holds at 320 px
// and at desktop width, in both themes.

const settingsNav = (page: import("@playwright/test").Page) => page.getByRole("navigation", { name: "Foreman settings" });

// Pin the browser's zone, so no test depends on the host's. The describe
// blocks below that set another zone override this.
test.use({ timezoneId: "UTC" });

test("a new schedule is offered at 04:00 UTC and saves", async ({ page }) => {
  await createAdmin(page);

  await mainNav(page).getByRole("link", { name: "Settings" }).click();
  await expect(page).toHaveURL("/settings/general");
  await settingsNav(page).getByRole("link", { name: "Restart schedule" }).click();
  await expect(page).toHaveURL("/settings/restart-schedule");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Restart schedule");
  await expect(page.locator("#schedule-state")).toHaveText("No restart is scheduled.");
  // How it works comes before the form, as a numbered list.
  await expect(page.getByRole("heading", { name: "How it works" })).toBeVisible();
  await expect(page.locator("main ol:not(.crumb > ol) > li")).toHaveCount(5);
  // A new schedule is offered ticked, at 04:00 UTC with a one-hour limit.
  await expect(page.getByLabel("Restart the active world on a schedule")).toBeChecked();
  await expect(page.getByLabel("Time", { exact: true })).toHaveValue("04:00");
  await expect(page.getByLabel("Time zone")).toHaveValue("UTC");
  await expect(page.getByLabel("Wait for players to leave for up to")).toHaveValue("1");
  await checkPage(page);

  await page.getByRole("button", { name: "Save schedule" }).click();
  // The toast came from the address, which drops its parameter (SPEC 17.21).
  await expect(page.locator("#toasts .toast--success")).toBeVisible();
  await expect(page).toHaveURL("/settings/restart-schedule");
  await expect(page.locator("#toasts .toast--success")).toContainText("Saved. The next restart is");
  await expect(page.locator("#schedule-state")).toContainText("Foreman restarts the active world every day at 04:00 (UTC). Next restart:");
  await expect(page.locator("#schedule-state time")).toHaveAttribute("datetime", /T04:00:00Z$/);
  await checkPage(page);
});

test("change the time, zone and limit, then turn it off", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  await page.getByLabel("Time", { exact: true }).fill("02:30");
  await page.getByLabel("Time zone").selectOption("Europe/London");
  await page.getByLabel("Wait for players to leave for up to").fill("3");
  await page.getByRole("button", { name: "Save schedule" }).click();
  await expect(page.locator("#schedule-state")).toContainText("every day at 02:30 (Europe/London)");
  await expect(page.getByLabel("Time zone")).toHaveValue("Europe/London");
  await expect(page.getByLabel("Wait for players to leave for up to")).toHaveValue("3");

  // Turning it off keeps the fields, so turning it on again is one tick.
  await page.getByLabel("Restart the active world on a schedule").uncheck();
  await page.getByRole("button", { name: "Save schedule" }).click();
  await expect(page.locator("#toasts .toast--success").first()).toContainText("Saved. No restart is scheduled.");
  await expect(page.locator("#schedule-state")).toHaveText("No restart is scheduled.");
  await expect(page.getByLabel("Restart the active world on a schedule")).not.toBeChecked();
  await expect(page.getByLabel("Time", { exact: true })).toHaveValue("02:30");
  await expect(page.getByLabel("Time zone")).toHaveValue("Europe/London");
  await checkPage(page);
});

test("a wrong limit is refused with its error, and nothing is saved", { tag: "@looks" }, async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  await page.getByLabel("Wait for players to leave for up to").fill("13");
  await page.getByRole("button", { name: "Save schedule" }).click();
  const summary = page.locator("#error-summary");
  await expect(summary).toBeFocused();
  await expect(summary.getByRole("link")).toHaveText(["Enter a whole number of hours from 0 to 12."]);
  const limit = page.getByLabel("Wait for players to leave for up to");
  await expect(limit).toHaveAttribute("aria-invalid", "true");
  await expect(limit).toHaveValue("13");
  await expect(page.locator("#schedule-limit-error")).toContainText("Enter a whole number of hours from 0 to 12.");
  await checkPage(page);
  // The summary's link takes focus to the field.
  await summary.getByRole("link").click();
  await expect(limit).toBeFocused();

  await page.goto("/settings/restart-schedule");
  await expect(page.locator("#schedule-state")).toHaveText("No restart is scheduled.");
});

// Saving comes back to this page, so it swaps <main> in place, and so does a
// refusal: no reload, no history entry (SPEC 17, DESIGN 6 "Toasts").
test("saving and a refusal swap the page in place", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  const save = page.getByRole("button", { name: "Save schedule" });

  await page.getByLabel("Time", { exact: true }).fill("03:15");
  await inPlace(page, () => save.click());
  await expect(page.locator("#schedule-state")).toContainText("every day at 03:15 (UTC)");
  await expect(page.locator("#toasts > [data-toast]")).toHaveText([/Done: Saved\. The next restart is/]);
  await expect(save).toBeFocused();

  await page.getByLabel("Wait for players to leave for up to").fill("13");
  await inPlace(page, () => save.click());
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(page.locator("#schedule-limit-error")).toContainText("Enter a whole number of hours from 0 to 12.");
  // The toast still showing stays.
  await expect(page.locator("#toasts > [data-toast]")).toHaveCount(1);

  await expect(page).toHaveURL("/settings/restart-schedule");
  await checkPage(page);
});

// The same save made twice is a new result each time, so the second toast is
// read out too, and replaces the first rather than stacking (DESIGN 6,
// "Toasts"; DESIGN 7.5).
test("the same save twice is read out both times", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/restart-schedule");
  const save = page.getByRole("button", { name: "Save schedule" });
  await page.getByLabel("Time", { exact: true }).fill("03:15");
  await recordSaid(page);
  const saved = async () => (await said(page)).filter((s) => s.startsWith("Done: Saved."));
  await inPlace(page, () => save.click());
  await expect.poll(saved).toHaveLength(1);
  await inPlace(page, () => save.click());
  await expect.poll(saved, { message: "the second save is read out" }).toHaveLength(2);
  const [first, second] = await saved();
  expect(second, "in the same words").toBe(first);
  await expect(page.locator("#toasts > [data-toast]")).toHaveCount(1);
});

test("the Foreman settings pages share one sub-navigation", async ({ page }) => {
  await createAdmin(page);
  for (const [path, current] of [
    ["/settings/general", "General"],
    ["/settings/restart-schedule", "Restart schedule"],
    ["/settings/notifications", "Notifications"],
    ["/settings/public-mods", "Public mods"],
    ["/settings/api-tokens", "API tokens"],
    ["/settings/users", "Users"],
    ["/settings/audit-log", "Audit log"],
    ["/settings/factorio-account", "factorio.com account"],
  ]) {
    await page.goto(path);
    const nav = settingsNav(page);
    await expect(nav.getByRole("link")).toHaveText(["General", "Restart schedule", "Notifications", "Public mods", "API tokens", "Users", "Audit log", "factorio.com account"]);
    await expect(nav.getByRole("link", { name: current })).toHaveAttribute("aria-current", "page");
    await expect(nav.locator("[aria-current]")).toHaveCount(1);
    // It ends the page header, under the heading and its buttons (DESIGN 6, "The page header").
    await expect(page.locator("main > header.pagehead > h1 ~ nav.subnav:last-child")).toHaveCount(1);
  }
  // Moving between them is one click.
  await settingsNav(page).getByRole("link", { name: "Restart schedule" }).click();
  await expect(page).toHaveURL("/settings/restart-schedule");
  await checkPage(page);
});

test("the user menu holds no settings links: the Settings tab is their home", async ({ page }) => {
  await createAdmin(page);
  await openMenu(page);
  // About is the menu's one link.
  await expect(page.locator("details.menu").getByRole("link")).toHaveText(["About"]);
});

test("the page is translated", async ({ page }) => {
  await createAdmin(page);
  await pickLanguage(page, "de");
  await page.goto("/settings/restart-schedule");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Neustart-Zeitplan");
  await expect(page.getByRole("navigation", { name: "Foreman-Einstellungen" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Zeitplan speichern" })).toBeVisible();
});

// DESIGN 8.15: a never-saved schedule preselects the viewer's own zone; a
// saved one keeps its zone; without script the page offers UTC.
test.describe("in the viewer's time zone", () => {
  test.use({ timezoneId: "America/New_York" });

  test("a never-saved schedule preselects the browser's zone", async ({ page }) => {
    await createAdmin(page);
    await page.goto("/settings/restart-schedule");
    await expect(page.getByLabel("Time zone")).toHaveValue("America/New_York");
    await page.getByRole("button", { name: "Save schedule" }).click();
    await expect(page.locator("#schedule-state")).toContainText("every day at 04:00 (America/New_York)");
  });

  test.describe("in Asia/Calcutta", () => {
    test.use({ timezoneId: "Asia/Calcutta" });

    test("a never-saved schedule preselects Asia/Calcutta", async ({ page }) => {
      await createAdmin(page);
      await page.goto("/settings/restart-schedule");
      await expect(page.getByLabel("Time zone")).toHaveValue("Asia/Calcutta");
    });
  });

  test("a saved schedule keeps its saved zone", async ({ page }) => {
    await createAdmin(page);
    await page.goto("/settings/restart-schedule");
    await page.getByLabel("Time zone").selectOption("Europe/London");
    await page.getByRole("button", { name: "Save schedule" }).click();
    await expect(page.locator("#schedule-state")).toContainText("(Europe/London)");
    await page.goto("/settings/restart-schedule");
    await expect(page.getByLabel("Time zone")).toHaveValue("Europe/London");
  });

  test("a refused form keeps the zone that was posted", async ({ page }) => {
    await createAdmin(page);
    await page.goto("/settings/restart-schedule");
    await page.getByLabel("Time zone").selectOption("Asia/Tokyo");
    await page.getByLabel("Wait for players to leave for up to").fill("13");
    await page.getByRole("button", { name: "Save schedule" }).click();
    await expect(page.locator("#error-summary")).toBeVisible();
    await expect(page.getByLabel("Time zone")).toHaveValue("Asia/Tokyo");
  });

  test.describe("without script", () => {
    test.use({ javaScriptEnabled: false });

    test("the zone select offers UTC and the form saves", async ({ page }) => {
      await createAdmin(page);
      await page.goto("/settings/restart-schedule");
      await expect(page.getByLabel("Time zone")).toHaveValue("UTC");
      await page.getByRole("button", { name: "Save schedule" }).click();
      await expect(page.locator("#schedule-state")).toContainText("every day at 04:00 (UTC)");
    });
  });
});
