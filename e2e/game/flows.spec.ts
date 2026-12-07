/// <reference types="node" />
import { test, expect, type APIRequestContext, type Page } from "@playwright/test";
import { checkPage, mainNav } from "../tests/foreman.js";
import { readFileSync, readdirSync, rmSync } from "node:fs";
import { join } from "node:path";
import { randomBytes } from "node:crypto";
import {
  atServer,
  consoleUntil,
  containerImage,
  createAdmin,
  dataDirOf,
  facts,
  gameTimeout,
  image11,
  image21,
  noteSteps,
  prefix,
  removeContainer,
  requireImage,
  seedWorld,
  startForeman,
  stateBadge,
  stepsSeen,
  type RealForeman,
} from "./realgame.js";

// The ways a world is made or changed before its first start, each ending in
// a start of the real game: Generate, Clone, a game setting, set_new_map, and
// a 1.1 world's map settings. Each checks the invariant the real-game check
// names (docs/WORKFLOW.md, "Real-game check"): the game reaches InGame with
// the expected save, mods and settings (SPEC 5.6, 5.7, 11, 21.7, 7.4).

const run = randomBytes(3).toString("hex");

// One test's Foreman with the first admin signed in and a stopped, active
// world "Start" holding start.zip, a 2.1 save without Space Age. ids are the
// worlds whose containers the test may make; teardown removes them all.
type Rig = { url: string; dataDir: string; foreman: RealForeman; base: string; ids: string[] };

async function setUp(page: Page, tag: string, image = image21): Promise<Rig> {
  await requireImage(image);
  const base = `${prefix}${run}-${tag}`;
  const dataDir = dataDirOf(base);
  const foreman = await startForeman(dataDir);
  const rig = { url: foreman.url, dataDir, foreman, base, ids: [base] };
  try {
    await page.addInitScript(noteSteps);
    await createAdmin(page, rig.url);
    seedWorld(dataDir, base, "Start", "start.zip", true);
    await page.goto(rig.url + "/");
    await expect(stateBadge(page)).toHaveText("Stopped", { timeout: 20_000 });
  } catch (err) {
    // afterEach sees no rig yet, so stop Foreman and remove its folder here.
    await tearDown(rig);
    throw err;
  }
  return rig;
}

async function tearDown(rig: Rig | undefined) {
  if (!rig) return;
  await test.info().attach("foreman-log", { body: rig.foreman.logs(), contentType: "text/plain" });
  // The game outlives Foreman (SPEC 3.8), so remove it through Docker.
  await rig.foreman.stop();
  for (const id of rig.ids) await removeContainer("foreman-" + id);
  rmSync(rig.dataDir, { recursive: true, force: true });
}

const worldJSON = (rig: Rig, id: string) => JSON.parse(readFileSync(join(rig.dataDir, "worlds", id, "world.json"), "utf8"));

// Step 1 of Generate, by typed version: Docker Hub is unreachable here, so
// the version list says so and the typed field is offered. The image is on
// the host, so nothing is downloaded. Returns the new world's id.
async function generateStep1(page: Page, rig: Rig, name: string, version: string, spaceAge: boolean): Promise<string> {
  await page.goto(rig.url + "/generate");
  await page.locator("#generate-name").fill(name);
  await page.locator("#generate-version-select option[data-unreachable]").waitFor({ state: "attached", timeout: 30_000 });
  const typed = page.getByLabel("Or type a version");
  await typed.fill(version);
  await typed.press("Tab");
  await page.locator("#generate-space-age").setChecked(spaceAge);
  await page.locator("#generate-download").uncheck();
  await page.locator("#generate-button").click();
  await expect(page).toHaveURL(/\/worlds\/[^/?#]+(\/mods)?(\?|$)/);
  const id = new URL(page.url()).pathname.split("/")[2];
  expect(id.startsWith(prefix), `world id ${id} is not one make e2e-game cleans up`).toBe(true);
  rig.ids.push(id);
  return id;
}

// The map settings step of Generate: a preset and a seed, then Finish. The
// form waits for the game to list the world's planets, a real game run.
async function mapStep(page: Page, rig: Rig, id: string, preset: string, seed: number) {
  await page.goto(`${rig.url}/worlds/${id}/new-map`);
  await expect(page.locator("#generate-form")).toBeVisible(gameTimeout);
  await page.locator("#generate-preset").selectOption({ label: preset });
  await page.locator("#generate-seed").fill(String(seed));
  await checkPage(page);
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page).toHaveURL(`${rig.url}/worlds/${id}?setup=done`);
}

// Switches from the stopped "Start" world to another and starts it, as the
// switch page offers by default (SPEC 7.9), and waits for Running.
async function switchAndStart(page: Page, rig: Rig, id: string, name: string) {
  await page.goto(`${rig.url}/worlds/${id}`);
  await page.getByRole("link", { name: "Switch to this world" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(`Switch from Start to ${name}?`);
  const confirm = page.locator("section.confirm");
  await expect(confirm.getByRole("checkbox", { name: `Start ${name} after switching` })).toBeChecked();
  await checkPage(page);
  const t0 = Date.now();
  await confirm.getByRole("button", { name: `Switch to ${name}` }).click();
  await expect(page).toHaveURL(atServer(rig.url));
  await expect(page.locator("#server-title", { hasText: name })).toBeVisible(gameTimeout);
  await expect(stateBadge(page)).toHaveText("Running", gameTimeout);
  expect(await stepsSeen(page)).toEqual(expect.arrayContaining([expect.stringContaining("Check RCON answers")]));
  const timing = `switch to ${name}, to Running: ${Math.round((Date.now() - t0) / 1000)} s`;
  test.info().annotations.push({ type: "timing", description: timing });
  console.log("TIMING " + timing);
}

// What the running game says of its map and mods, read through RCON on the
// Console tab: the seed, whether Space Age is loaded, and Nauvis's iron ore
// richness (1 by default, 2 with Rich resources).
type InGame = { seed: number; spaceAge: boolean; ironRichness: number };

async function inGame(page: Page, rig: Rig): Promise<InGame> {
  const lua =
    "/silent-command local s = game.surfaces.nauvis.map_gen_settings; " +
    'rcon.print("ingame " .. s.seed .. " " .. tostring(script.active_mods["space-age"] ~= nil) .. " " .. s.autoplace_controls["iron-ore"].richness)';
  const m = await consoleUntil(page, rig.url, lua, /ingame (\d+) (true|false) ([\d.]+)/);
  return { seed: Number(m[1]), spaceAge: m[2] === "true", ironRichness: Number(m[3]) };
}

let rig: Rig | undefined;
test.afterEach(async () => {
  await tearDown(rig);
  rig = undefined;
});

test("Generate a world, then start it: its first map has the seed, preset and Space Age chosen", async ({ page }) => {
  rig = await setUp(page, "gen");
  const id = await generateStep1(page, rig, `${prefix}${run} gen new`, "2.1.24", true);
  await mapStep(page, rig, id, "Rich resources", 4242);
  expect(worldJSON(rig, id)).toMatchObject({ game_version: "2.1.24", space_age: true, new_map: { preset: "rich-resources", seed: 4242 } });

  const name = worldJSON(rig, id).name;
  await switchAndStart(page, rig, id, name);
  await expect(facts(page)).toContainText("2.1.24");
  expect(await containerImage("foreman-" + id)).toBe(image21);
  expect(await inGame(page, rig)).toEqual({ seed: 4242, spaceAge: true, ironRichness: 2 });
  expect(rig.foreman.logs()).not.toMatch(/"level":"ERROR"/);
});

test("Clone a world keeping its save, then start the clone: it loads that save", async ({ page }) => {
  rig = await setUp(page, "clone");
  await page.goto(`${rig.url}/worlds/${rig.base}`);
  await page.getByRole("link", { name: "Clone world" }).click();
  await expect(page.getByLabel("Name of the clone")).toHaveValue("Start (copy)");
  await expect(page.getByRole("radio", { name: /^Keep start\.zip, saved / })).toBeChecked();
  await checkPage(page);
  // A name under the prefix, so make e2e-game removes its container too.
  const name = `${prefix}${run} clone copy`;
  await page.getByLabel("Name of the clone").fill(name);
  await page.getByRole("button", { name: "Clone world" }).click();
  await expect(page).toHaveURL(/\/worlds\/[^/?#]+(\?cloned=[^&]+)?$/);
  const id = new URL(page.url()).pathname.split("/")[2];
  expect(id.startsWith(prefix), `world id ${id} is not one make e2e-game cleans up`).toBe(true);
  rig.ids.push(id);
  expect(readdirSync(join(rig.dataDir, "worlds", id, "saves"))).toEqual(["start.zip"]);

  await switchAndStart(page, rig, id, name);
  await expect(facts(page)).toContainText("start.zip");
  const got = await inGame(page, rig);
  expect(got.spaceAge).toBe(false);
  // The fixture save was made with seed 1 on a 64 by 64 map
  // (internal/savefile/testdata/README); a fresh map would have neither.
  expect(got.seed).toBe(1);
  const sizeLua = '/silent-command local s = game.surfaces.nauvis.map_gen_settings; rcon.print("size " .. s.width .. "x" .. s.height)';
  const size = await consoleUntil(page, rig.url, sizeLua, /size (\d+)x(\d+)/);
  expect([size[1], size[2]]).toEqual(["64", "64"]);
  // The source is as it was.
  expect(readdirSync(join(rig.dataDir, "worlds", rig.base, "saves"))).toEqual(["start.zip"]);
  expect(rig.foreman.logs()).not.toMatch(/"level":"ERROR"/);
});

test("Change a game setting, then start: the running game has it", async ({ page }) => {
  rig = await setUp(page, "set");
  await page.getByRole("link", { name: "Game settings" }).click();
  const worldPages = page.getByRole("navigation", { name: "World pages" });
  await worldPages.getByRole("link", { name: "Players and access" }).click();
  await page.getByLabel("Maximum players").fill("7");
  await page.getByRole("button", { name: "Preview changes" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Save these changes to Start?");
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page).toHaveURL(/\/settings(\/[a-z-]+)?\?saved=1/);

  await page.goto(rig.url + "/");
  const t0 = Date.now();
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page).toHaveURL(atServer(rig.url));
  await expect(stateBadge(page)).toHaveText("Running", gameTimeout);
  console.log(`TIMING start to Running: ${Math.round((Date.now() - t0) / 1000)} s`);
  await expect(facts(page)).toContainText("start.zip");
  await consoleUntil(page, rig.url, "/config get max-players", /max.players\D{0,5}\b7\b/i);
  expect(rig.foreman.logs()).not.toMatch(/"level":"ERROR"/);
});

type ToolResult = { isError?: boolean; structuredContent?: Record<string, unknown>; content?: { text?: string }[] };

async function callTool(api: APIRequestContext, endpoint: string, token: string, name: string, args: Record<string, unknown>): Promise<ToolResult> {
  const res = await api.post(endpoint, {
    headers: { Authorization: `Bearer ${token}`, Accept: "application/json, text/event-stream" },
    data: { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } },
  });
  expect(res.status()).toBe(200);
  const body = await res.json();
  expect(body.error, JSON.stringify(body.error)).toBeUndefined();
  return body.result as ToolResult;
}

test("Start after set_new_map: the first map has the seed and control the call saved", async ({ page, playwright }) => {
  rig = await setUp(page, "mcp");
  const id = await generateStep1(page, rig, `${prefix}${run} mcp new`, "2.1.24", true);

  await mainNav(page).getByRole("link", { name: "Settings" }).click();
  await page.getByRole("navigation", { name: "Foreman settings" }).getByRole("link", { name: "API tokens" }).click();
  await page.getByRole("button", { name: "Turn on MCP access" }).click();
  await expect(page.locator("#mcp-state")).toContainText("MCP access is on.");
  await page.getByLabel("Name").fill("Agent");
  await page.getByRole("radio", { name: "Admin" }).check();
  await page.getByRole("button", { name: "Create token" }).click();
  const secret = await page.locator("#token-secret").inputValue();
  const endpoint = await page.locator("#token-endpoint").inputValue();

  const api = await playwright.request.newContext();
  try {
    const r = await callTool(api, endpoint, secret, "set_new_map", {
      world_id: id,
      seed: "777",
      controls: [{ planet: "nauvis", control: "iron-ore", richness: 300 }],
    });
    expect(r.isError, JSON.stringify(r.content)).toBeFalsy();
    expect(r.structuredContent).toMatchObject({ seed: "777", modified: true });
  } finally {
    await api.dispose();
  }

  const name = worldJSON(rig, id).name;
  await switchAndStart(page, rig, id, name);
  expect(await inGame(page, rig)).toEqual({ seed: 777, spaceAge: true, ironRichness: 3 });
  expect(rig.foreman.logs()).not.toMatch(/"level":"ERROR"/);
});

test("Start a 1.1 world from its map settings step: the 1.1 image runs the map chosen", async ({ page }) => {
  await requireImage(image11);
  rig = await setUp(page, "old");
  const id = await generateStep1(page, rig, `${prefix}${run} old new`, "1.1.110", false);
  await mapStep(page, rig, id, "Rich resources", 1111);
  expect(worldJSON(rig, id)).toMatchObject({ game_version: "1.1.110", space_age: false, new_map: { preset: "rich-resources", seed: 1111 } });

  const name = worldJSON(rig, id).name;
  await switchAndStart(page, rig, id, name);
  await expect(facts(page)).toContainText("1.1.110");
  expect(await containerImage("foreman-" + id)).toBe(image11);
  expect(await inGame(page, rig)).toEqual({ seed: 1111, spaceAge: false, ironRichness: 2 });
  expect(rig.foreman.logs()).not.toMatch(/"level":"ERROR"/);
});
