/// <reference types="node" />
import { test, expect, type Page } from "@playwright/test";
import { checkPage } from "../tests/foreman.js";
import { readdirSync, rmSync, statSync } from "node:fs";
import { join } from "node:path";
import { randomBytes } from "node:crypto";
import {
  atServer,
  containerImage,
  dataDirOf,
  facts,
  gameTimeout,
  image21,
  isRunning,
  noPlayers,
  noteSteps,
  password,
  prefix,
  removeContainer as removeNamed,
  requireImage,
  seedWorld as seedIn,
  startForeman as startIn,
  stateBadge,
  stepsSeen,
} from "./realgame.js";

// The vision's phone scenario against the real 2.1 game: see who is on, warn
// them, restart, and switch to another world and back with no save lost
// (VISION "Success looks like", SPEC 7, 7.9, 8.1, 19.1). It runs through
// `make e2e-game`, inside the Playwright image with the host's Docker socket.
// No game client can join, so the list is only ever seen empty.

// Not a world id anyone would pick, so the container is foreman-e3game-<random>.
const worldID = prefix + randomBytes(3).toString("hex");
const container = "foreman-" + worldID;
// A second world for the switch scenario; its container shares the prefix make e2e-game cleans up.
const worldBID = worldID + "-b";
const containerB = "foreman-" + worldBID;
const dataDir = dataDirOf(worldID);

const removeContainer = (name = container) => removeNamed(name);
const startForeman = () => startIn(dataDir);
const seedWorld = (id = worldID, name = "Phone", active = true) => seedIn(dataDir, id, name, id === worldID ? "phone.zip" : "other.zip", active);

// The newest save's modification time, in milliseconds.
function newestSave(): number {
  const saves = join(dataDir, "worlds", worldID, "saves");
  return Math.max(...readdirSync(saves).filter((n) => n.endsWith(".zip")).map((n) => statSync(join(saves, n)).mtimeMs));
}

const badge = stateBadge;

// Checks the step list if the operation is still on the page.
async function checkMidOperation(page: Page) {
  if (await page.locator(".steps").isVisible()) await checkPage(page);
  else console.log("NOTE the operation ended before its step list could be checked");
}

// The names on a world's Saves page, as a person sees them.
async function savesOf(page: Page, base: string, id: string): Promise<string[]> {
  await page.goto(`${base}/worlds/${id}/saves`);
  await expect(page.getByRole("heading", { level: 2, name: "Saves" })).toBeVisible();
  return (await page.locator("table tbody tr td:first-child a").allTextContents()).map((t) => t.trim()).sort();
}

test("from a phone: start, see who is on, restart with a warning, stop", async ({ page }) => {
  // The image must already be here; nothing is downloaded (SPEC 3.7).
  await requireImage(image21);

  const foreman = await startForeman();
  try {
    await page.addInitScript(noteSteps);
    // First run: make the admin, then sign out and back in.
    await page.goto(foreman.url + "/setup");
    await page.getByLabel("Username").fill("admin");
    await page.getByLabel("Password", { exact: true }).fill(password);
    await page.getByLabel("Confirm password").fill(password);
    await page.getByRole("button", { name: "Create admin account" }).click();
    await expect(page).toHaveURL(foreman.url + "/");
    seedWorld();
    await page.context().clearCookies();
    await page.goto(foreman.url + "/");
    await expect(page).toHaveURL(foreman.url + "/signin");
    await checkPage(page);
    await page.getByLabel("Username").fill("admin");
    await page.getByLabel("Password").fill(password);
    await page.getByRole("button", { name: "Sign in" }).click();

    await page.goto(foreman.url + "/");
    // The page leads with the world name and its state (DESIGN 6).
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(/^Phone /);
    await expect(badge(page)).toHaveText("Stopped", { timeout: 20_000 });
    await expect(page.getByText("Nobody can be online while the game is not running.")).toBeVisible();
    await checkPage(page);

    // Start, and watch the step list run to Running without a reload.
    const t0 = Date.now();
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    await checkMidOperation(page);
    await page.evaluate(() => ((window as unknown as { marker: number }).marker = 1));
    await expect(badge(page)).toHaveText("Running", gameTimeout);
    expect(await stepsSeen(page)).toEqual(expect.arrayContaining([expect.stringContaining("Wait for the game to load"), expect.stringContaining("Check RCON answers")]));
    const startTiming = `start to Running: ${Math.round((Date.now() - t0) / 1000)} s`;
    test.info().annotations.push({ type: "timing", description: startTiming });
    console.log("TIMING " + startTiming);
    // The page followed the game without a reload (SPEC 16.3).
    expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);
    await expect(facts(page)).toContainText("2.1.24");
    // The container is the pinned image, made by Foreman for this world.
    expect(await containerImage(container)).toBe(image21);
    expect(await isRunning(container)).toBe(true);

    // No client can join, so the real RCON answers with no players.
    await expect(page.getByText(noPlayers)).toBeVisible({ timeout: 30_000 });
    await checkPage(page);

    const beforeRestart = newestSave();

    // Restart with a short countdown. Nobody is online, so nobody is warned.
    await page.getByRole("link", { name: "Restart server" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Restart Phone");
    await checkPage(page);
    await page.getByLabel("Countdown in seconds").fill("5");
    await page.getByRole("button", { name: "Restart server" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    await checkMidOperation(page);
    const t1 = Date.now();
    await expect(badge(page)).toHaveText("Running", gameTimeout);
    expect(await stepsSeen(page)).toEqual(expect.arrayContaining([expect.stringContaining("Save the game")]));
    const restartTiming = `restart to Running: ${Math.round((Date.now() - t1) / 1000)} s`;
    test.info().annotations.push({ type: "timing", description: restartTiming });
    console.log("TIMING " + restartTiming);
    await expect(page.getByText(noPlayers)).toBeVisible({ timeout: 30_000 });
    await checkPage(page);

    // Stop, again with a short countdown.
    await page.getByRole("link", { name: "Stop server" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Stop Phone");
    await page.getByLabel("Countdown in seconds").fill("5");
    await page.getByRole("button", { name: "Stop server" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    await expect(badge(page)).toHaveText("Stopped", { timeout: 150_000 });
    await expect(page.getByText(/^(Nobody can be online while the game is not running\.|No one has played this world yet\.)$/)).toBeVisible();
    await checkPage(page);

    // The game saved before it stopped (SPEC 8.1): a save is newer than the one seen while it ran.
    expect(newestSave()).toBeGreaterThan(beforeRestart);
    expect(foreman.logs()).not.toMatch(/"level":"ERROR"/);
  } catch (e) {
    await test.info().attach("foreman-log", { body: foreman.logs(), contentType: "text/plain" });
    throw e;
  } finally {
    // The game outlives Foreman (SPEC 3.8), so remove it through Docker.
    await foreman.stop();
    await removeContainer();
    rmSync(dataDir, { recursive: true, force: true });
  }
});

test("from a phone: switch to another world and back with no save lost", async ({ page }) => {
  await requireImage(image21);

  const foreman = await startForeman();
  try {
    await page.addInitScript(noteSteps);
    await page.goto(foreman.url + "/setup");
    await page.getByLabel("Username").fill("admin");
    await page.getByLabel("Password", { exact: true }).fill(password);
    await page.getByLabel("Confirm password").fill(password);
    await page.getByRole("button", { name: "Create admin account" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    seedWorld();
    seedWorld(worldBID, "Other", false);

    // The Server page names the active world in its heading (DESIGN 6).
    const active = (name: string) => page.getByRole("heading", { level: 1 }).filter({ hasText: name });
    await page.goto(foreman.url + "/");
    await expect(badge(page)).toHaveText("Stopped", { timeout: 20_000 });
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(badge(page)).toHaveText("Running", gameTimeout);
    await expect(page.getByText(noPlayers)).toBeVisible({ timeout: 30_000 });

    const aBefore = await savesOf(page, foreman.url, worldID);
    const bBefore = await savesOf(page, foreman.url, worldBID);
    expect(aBefore).toEqual(["phone.zip"]);
    expect(bBefore).toEqual(["other.zip"]);

    // Switch from A to B with a short countdown (SPEC 7.9).
    const t0 = Date.now();
    await page.goto(foreman.url + `/worlds/${worldBID}`);
    await page.getByRole("link", { name: "Switch to this world" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Switch from Phone to Other?");
    await expect(page.locator("section.confirm")).toBeVisible();
    await checkPage(page);
    await page.getByLabel("Countdown in seconds").fill("5");
    await page.getByRole("button", { name: "Switch to Other" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    await checkMidOperation(page);
    await expect(active("Other")).toBeVisible(gameTimeout);
    await expect(badge(page)).toHaveText("Running", gameTimeout);
    await expect(page.locator("main").getByText("The worlds are switched")).toBeVisible(gameTimeout);
    expect(await stepsSeen(page)).toEqual(
      expect.arrayContaining([expect.stringContaining("Save the game"), expect.stringContaining("Take a snapshot of both worlds")]),
    );
    const toB = `switch A to B, to Running: ${Math.round((Date.now() - t0) / 1000)} s`;
    test.info().annotations.push({ type: "timing", description: toB });
    console.log("TIMING " + toB);
    await expect(page.getByText(noPlayers)).toBeVisible({ timeout: 30_000 });
    await checkPage(page);
    expect(await isRunning(containerB)).toBe(true);
    expect(await isRunning(container)).toBe(false);

    // And back again.
    const t1 = Date.now();
    await page.goto(foreman.url + `/worlds/${worldID}`);
    await page.getByRole("link", { name: "Switch to this world" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Switch from Other to Phone?");
    await checkPage(page);
    await page.getByLabel("Countdown in seconds").fill("5");
    await page.getByRole("button", { name: "Switch to Phone" }).click();
    await expect(page).toHaveURL(atServer(foreman.url));
    await expect(active("Phone")).toBeVisible(gameTimeout);
    await expect(badge(page)).toHaveText("Running", gameTimeout);
    await expect(page.locator("main").getByText("The worlds are switched")).toBeVisible(gameTimeout);
    const back = `switch B back to A, to Running: ${Math.round((Date.now() - t1) / 1000)} s`;
    test.info().annotations.push({ type: "timing", description: back });
    console.log("TIMING " + back);
    await expect(facts(page)).toContainText("2.1.24");
    await expect(page.getByText(noPlayers)).toBeVisible({ timeout: 30_000 });
    await checkPage(page);
    expect(await isRunning(container)).toBe(true);
    expect(await isRunning(containerB)).toBe(false);

    // No save was lost: every save from before is still listed (autosaves may be new).
    for (const [id, before] of [[worldID, aBefore], [worldBID, bBefore]] as const) {
      const after = await savesOf(page, foreman.url, id);
      expect(after, `saves of ${id} after the round trip`).toEqual(expect.arrayContaining(before));
    }
    expect(foreman.logs()).not.toMatch(/"level":"ERROR"/);
  } catch (e) {
    await test.info().attach("foreman-log", { body: foreman.logs(), contentType: "text/plain" });
    throw e;
  } finally {
    await foreman.stop();
    await removeContainer(container);
    await removeContainer(containerB);
    rmSync(dataDir, { recursive: true, force: true });
  }
});
