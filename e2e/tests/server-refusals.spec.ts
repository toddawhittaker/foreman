import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, setUpModsWorld, stateBadge, live, image21, recordSaid, said, type Foreman, type FakeGame } from "./foreman.js";
import type { Page } from "@playwright/test";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

// The Server page's refusals and failures (SPEC 7, 7.3, 8.2, 10.3, 16.3,
// 17.9, DESIGN 7.5) against the fake game: every refusal lists what ran, a
// failed update download says what to do next, a failure while the live
// stream was away is still read out, an unreadable admin list is said, and
// a rename shows on an open page.
test.use({ fakeGameOn: true });

// A save that uses a mod the world has no file for: the pre-start check
// refuses, and offers to go ahead anyway (SPEC 7.4).
const mismatched = "2.1.24-space-age-testmod.zip";
const image2125 = image21.replace(/:.*$/, ":2.1.25");

async function setUp(page: Page, f: Foreman, g: FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
}

// The step list after a refusal: titled for the action, with the check that
// refused it as its one step, and the refusal inside that step.
async function expectRefusalList(page: Page, heading: string, box: string) {
  await expect(page.getByRole("heading", { name: heading, level: 2 })).toBeVisible(live);
  const steps = page.locator("ol.steps").first();
  await expect(steps.locator("> li")).toHaveCount(1);
  await expect(steps.locator("> li .step-name").first()).toHaveText("Check the world");
  await expect(steps.locator("> li > .step-state")).toHaveText("Refused");
  await expect(steps.locator("> li")).toContainText(box);
  await expect(steps).not.toContainText("Skipped");
}

// SPEC 7.3: a refused restart lists the check that ran, as a refused start
// does, with the refusal in it.
test("a refused restart lists the step that ran", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUpModsWorld(page, foreman, fakeGame!, { fixture: mismatched, spaceAge: true });
  await page.getByRole("button", { name: "Start server" }).click();
  const first = page.locator(".message--warning").filter({ hasText: "does not match the world" });
  await expect(first).toBeVisible(live);
  await first.locator("summary", { hasText: "Or start anyway" }).click();
  await first.getByRole("button", { name: "Start anyway" }).click();
  await expect(stateBadge(page)).toHaveText("Running", live);

  await page.getByRole("link", { name: "Restart server" }).click();
  await page.getByRole("button", { name: "Restart server" }).click();
  await expectRefusalList(page, "Restart refused", "does not match the world");
  await expect(page.locator(".steps .message--warning summary")).toHaveText("Or restart anyway");
  await expect(stateBadge(page)).toHaveText("Running");
  await checkPage(page);
});

// SPEC 10.3, 17.9: an update whose image download fails says nothing
// changed, and offers to try the same update again.
test("a failed update download says nothing changed and offers to try again", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await setUp(page, foreman, g);
  await g.call("/pull-fail", { ref: image2125, text: "toomanyrequests: You have reached your pull rate limit." });
  // The daemon's words go to the log, where the page sends the admin.
  foreman.expectError(/"action":"game-update".*could not pull/);

  await page.goto("/worlds/base/update");
  await page.getByLabel("Or type a version").fill("2.1.25");
  await page.getByRole("button", { name: "Update game version" }).click();

  await expect(page.getByRole("heading", { name: "The update failed", level: 2 })).toBeVisible(live);
  const error = page.locator(".steps .message--error");
  await expect(error).toContainText(`Foreman could not download ${image2125}, so nothing changed. The details are in Foreman's log.`);
  // The daemon's own words stay in the log (SPEC 14).
  await expect(page.locator("main")).not.toContainText("pull rate limit");
  const retry = page.getByRole("link", { name: "Try the update to 2.1.25 again" });
  await expect(retry).toHaveAttribute("href", "/worlds/base/update?game_version=2.1.25");
  await expect(stateBadge(page)).toHaveText("Stopped");
  await checkPage(page);

  // The next step opens the same update, ready to confirm.
  await retry.click();
  await expect(page.locator("#update-version-select, input[name=game_version]").first()).toBeVisible();
  await expect(page.getByLabel("Or type a version")).toHaveValue("2.1.25");
});

// SPEC 10.3, 17.9: a version Docker Hub has no image for says so, and the
// next step is to choose another.
test("an update to a version with no image says so and offers another version", async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await setUp(page, foreman, g);
  await g.call("/pull-fail", { ref: image2125, text: "" });

  await page.goto("/worlds/base/update");
  await page.getByLabel("Or type a version").fill("2.1.25");
  await page.getByRole("button", { name: "Update game version" }).click();

  const error = page.locator(".message--error").filter({ hasText: "Docker Hub has no image with that version" });
  await expect(error).toContainText(`Foreman could not download ${image2125}: Docker Hub has no image with that version.`, live);
  await expect(page.getByRole("link", { name: "Choose another version." })).toHaveAttribute("href", "/worlds/base/update");
  await expect(page.getByRole("link", { name: /Try the update/ })).toHaveCount(0);
  await checkPage(page);
});

// DESIGN 7.5: a failure that lands while the page's live stream is away is
// read out with its reason once the stream is back, not only as a state.
test("a failure while the live stream is away is read out when it comes back", async ({ page, foreman, fakeGame }) => {
  await setUpModsWorld(page, foreman, fakeGame!, { fixture: mismatched, spaceAge: true });
  const stream = "**/worlds/base/events?**";
  await page.route(stream, (route) => route.abort());
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped");

  expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
  // The refusal is stored before the stream comes back.
  await expect.poll(async () => (await page.request.get("/")).text(), live).toContain("does not match the world");

  await page.unroute(stream);
  await expect(page.locator(".message--warning")).toContainText("does not match the world", live);
  await expect(page.locator("#announcer")).toHaveText(/^Warning: Foreman did not start the game, because the save that would load does not match the world/, live);
  await expect(page.locator("#announcer")).not.toContainText("Server is now");
  await checkPage(page);
});

// SPEC 7.3, 7.9, 17.9: a switch whose check refuses the new world after the
// stop, because a problem came up during the countdown, shows the steps that
// ran, the check that refused it with the refusal in it and the way to go
// ahead anyway, and leaves the old world active. A refusal before any
// operation cannot be drawn here: the switch page runs the same checks first.
test("a switch the check refuses shows its steps and the way on", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(stateBadge(page)).toHaveText("Running", live);
  // A stop with nobody online skips its countdown, and the switch's check would then run before
  // the save below changes. With a player on, the 5 s countdown runs first.
  await g.call("/join", { name: "foreman-base", player: "alice" });

  await page.goto("/worlds/second/switch");
  await page.getByLabel("Countdown in seconds").fill("5");
  await page.getByRole("button", { name: "Switch to Second" }).click();
  // The new world's save uses a mod it has no file for, as the countdown runs.
  seedSecond(foreman, { fixture: mismatched, spaceAge: true });

  await expect(page.getByRole("heading", { name: "The switch from Base to Second failed", level: 2 })).toBeVisible(live);
  const check = page.locator("ol.steps > li").filter({ hasText: "Check the world" });
  await expect(check).toContainText("Failed");
  await expect(check).toContainText("does not match that world");
  await expect(check.locator("summary", { hasText: "Or switch anyway" })).toBeVisible();
  await expect(page.locator("main")).toContainText("Nothing was switched. Base is still the active world.");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
  await checkPage(page);
});

// SPEC 7.3, 10.3: an update the check refuses lists that check, as a refused
// start does.
test("a refused update lists the step that ran", async ({ page, foreman, fakeGame }) => {
  await setUpModsWorld(page, foreman, fakeGame!, { fixture: mismatched, spaceAge: true });
  await page.goto("/worlds/base/update");
  await page.getByLabel("Or type a version").fill("2.1.25");
  await page.getByRole("button", { name: "Update game version" }).click();
  await expectRefusalList(page, "Update refused", "because the save does not match Base on Factorio 2.1.25");
  await expect(page.locator(".steps .message--warning summary")).toHaveText("Or update anyway");
  await checkPage(page);
});

// SPEC 8.2, 8.3: an admin list Foreman cannot read is said in the players
// panel, rather than Make admin and Remove admin going without a word.
test("an unreadable admin list is said in the players panel", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await setUp(page, foreman, g);
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(stateBadge(page)).toHaveText("Running", live);
  writeFileSync(join(foreman.dataDir, "worlds", "base", "config", "server-adminlist.json"), '{"not": "a list"}');
  await g.call("/join", { name: "foreman-base", player: "alice" });
  await page.goto("/");
  await expect(page.locator("#ps-alice")).toBeVisible(live);
  await page.locator("#ps-alice").click();
  await expect(page.locator("#pd-alice .actions").locator("a, button")).toHaveText(["Kick alice", "Ban alice"]);
  // Each action carries the note as its description, with no unnamed group
  // around them (SPEC 17).
  for (const action of await page.locator("#pd-alice .actions").locator("a, button").all()) {
    await expect(action).toHaveAccessibleDescription(/^Foreman cannot read the admin list/);
  }
  await expect(page.locator("#pd-alice [role=group]")).toHaveCount(0);
  await expect(page.locator("#server-players-adminlist")).toHaveText(
    "Foreman cannot read the admin list, server-adminlist.json, so Make admin and Remove admin are not offered. The details are in Foreman's log.",
  );
  await checkPage(page);
});

// A rename an open page follows is shown, not said, and leaves focus where
// it was (DESIGN 7.5, SPEC 16.3).
async function renameQuietly(page: Page, held: string) {
  await page.locator(held).focus();
  await recordSaid(page);
  expect((await page.request.post("/worlds/base/rename", { form: { name: "Renamed base" }, maxRedirects: 0 })).status()).toBe(303);
  await expect(page.locator("#server-title")).toContainText("Renamed base", live);
  await expect(page.locator('.crumb [aria-current="page"]')).toHaveText("Renamed base", live);
  await page.waitForTimeout(300);
  await expect(page.locator(held)).toBeFocused();
  expect(await said(page)).toEqual([]);
  await checkPage(page);
}

// SPEC 16.3: renaming the active world shows the new name on an open
// Server page, without a reload.
test("a rename shows on an open Server page", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await expect(page.locator("#server-title")).toContainText("Base");
  await renameQuietly(page, "#act-start");
});

// SPEC 16.3: the Console tab's heading and crumb follow a rename too, as it
// shares the Server page's stream.
test("a rename shows on an open Console page", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/console");
  await expect(page.locator('.crumb [aria-current="page"]')).toHaveText("Base");
  await renameQuietly(page, "#log-find");
});
