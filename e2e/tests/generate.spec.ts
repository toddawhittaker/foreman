import { test, expect, checkPage, createAdmin, seedWorld, image21, tabTo, openPlanetRow, wcagTags } from "./foreman.js";
import AxeBuilder from "@axe-core/playwright";
import { countClicks, expectWithin } from "./clicks.js";
import { expectBusy, expectIdle } from "./busy.js";
import { openNewMap, newMapPath, oldGameStep1, planetPictures, typedVersion } from "./newmap.js";
import type { Page } from "@playwright/test";
import { chmodSync, existsSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

// SPEC 5.6: Generate makes a world that has no save; its map is made when it
// first starts. The map settings are step 3, /worlds/{id}/new-map, which the
// tests reach through openNewMap; step 1 holds the world's name, version and
// Space Age. The fake game stands in for Docker, so the image download the
// form offers has a host to ask.
test.use({ fakeGameOn: true });

const exchange = (name: string) => readFileSync(join(import.meta.dirname, "..", "..", "internal", "mapexchange", "unittestdata", name), "utf8").trim();

const worldJSON = (dataDir: string, id: string) => JSON.parse(readFileSync(join(dataDir, "worlds", id, "world.json"), "utf8"));
const configFile = (dataDir: string, id: string, file: string) => join(dataDir, "worlds", id, "config", file);

// Signs in and seeds the active world "base" (2.1.24), with its image present.
async function setUp(page: Page, foreman: Parameters<typeof seedWorld>[0], fakeGame: { call: (p: string, b: Record<string, unknown>) => Promise<void> }) {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame.call("/image", { ref: image21, on: true });
  await page.goto("/");
}

const mode = (page: Page, name: string) => page.getByRole("radio", { name, exact: true });
// A tab is a radio drawn as a tab; it is picked through its label.
const tab = (page: Page, name: string) => page.locator("label.tab", { hasText: new RegExp(`^\s*${name}\s*$`) });

// Sets a setting of steps through its select, which is what the form sends
// whether the page shows the select or the slider.
async function setStep(page: Page, id: string, code: string) {
  await page.locator(`#${id}`).evaluate((s, v) => {
    (s as HTMLSelectElement).value = v;
    s.dispatchEvent(new Event("change", { bubbles: true }));
  }, code);
}

// Finishes step 4 and waits for the world page's Ready Done box (SPEC 5.6).
async function save(page: Page) {
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.locator("#world-ready")).toBeVisible();
}

test("a world with the defaults takes three clicks from the Server page and lands on its mods", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const clicks = await countClicks(page);
  await clicks.reset();

  await page.getByRole("link", { name: "Worlds", exact: true }).click();
  await page.getByRole("link", { name: "Generate a world" }).click();
  await expect(page).toHaveURL("/generate");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Generate a world");
  // Step 1 asks what the world is; its map settings are step 3's (SPEC 5.6).
  await expect(page.getByLabel("Game version")).toContainText("2.1.24, same as the active world");
  await expect(page.locator("#generate-preset")).toHaveCount(0);
  await expect(page.locator("#exchange-string")).toHaveCount(0);
  await checkPage(page);

  await page.getByLabel("World name").fill("Fresh start");
  await page.getByRole("button", { name: "Next: Mods" }).click();

  await expect(page).toHaveURL(/\/worlds\/fresh-start\/mods(\?generated=1)?$/);
  await expectWithin(clicks, 3, "generate a world with the defaults");
  await checkPage(page);

  const meta = worldJSON(foreman.dataDir, "fresh-start");
  expect(meta).toMatchObject({ game_version: "2.1.24", space_age: true });
  expect(meta.new_map.seed).toEqual(expect.any(Number));
  expect(readdirSync(join(foreman.dataDir, "worlds", "fresh-start", "saves"))).toEqual([]);
  // The default preset needs no settings files.
  expect(existsSync(configFile(foreman.dataDir, "fresh-start", "map-gen-settings.json"))).toBe(false);
  expect(existsSync(configFile(foreman.dataDir, "fresh-start", "map-settings.json"))).toBe(false);
});

// SPEC 5.6: step 1 sent again, as the browser's Back and the same form do,
// goes on to the world it made, never a second one; with other values it
// makes nothing and offers that world.
test("step 1 sent again goes on with the world it made", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  const token = await page.locator('input[name="step_one"]').inputValue();
  await page.getByLabel("World name").fill("Once only");
  await page.getByRole("button", { name: "Next: Mods" }).click();
  await expect(page).toHaveURL(/\/worlds\/once-only\/mods/);

  // The form as the browser's Back restores it: its own token and values.
  const resend = async (name: string) => {
    await page.goto("/generate");
    await page.locator('input[name="step_one"]').evaluate((el, v) => ((el as HTMLInputElement).value = v), token);
    await page.getByLabel("World name").fill(name);
    await page.getByRole("button", { name: "Next: Mods" }).click();
  };
  await resend("Once only");
  await expect(page).toHaveURL("/worlds/once-only/mods");
  await expect(page.getByRole("heading", { level: 1, name: "Mods" })).toBeVisible();

  await resend("Once again");
  const note = page.locator("#generate-made");
  await expect(note).toContainText("Once only was already made from this form, so no second world was made.");
  await expect(note).toBeFocused();
  await expect(page.getByText("Another world already has this name")).toHaveCount(0);
  // The note is the way on; the form keeps no Next that would only bring it back.
  await expect(page.locator("#generate-button")).toHaveCount(0);
  await checkPage(page);
  await note.getByRole("link", { name: "Next: Mods of Once only" }).click();
  await expect(page).toHaveURL("/worlds/once-only/mods");
  expect(readdirSync(join(foreman.dataDir, "worlds")).filter((d) => d.startsWith("once"))).toEqual(["once-only"]);
});

test("a blank seed is filled with a random one", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Random one" });
  await page.locator("#generate-seed").fill("");
  await save(page);
  const seed = worldJSON(foreman.dataDir, id).new_map.seed;
  expect(Number.isInteger(seed) && seed >= 0 && seed <= 4294967295).toBe(true);
});

test("a map exchange string fills the settings, and a bad one is refused on the form", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "From a string" });
  await page.getByText("Fill from a map exchange string").click();
  await expect(page.locator("#exchange-string")).toBeVisible();
  const fill = page.getByRole("button", { name: "Fill the settings" });

  // Empty, then not a string, then one from another game line: each says what to do.
  await fill.click();
  await expect(page.locator("#error-summary")).toContainText("Paste a map exchange string");
  await expect(page).toHaveTitle(/^Error: /);
  await expect(page.locator("#exchange-fill")).toHaveAttribute("open", "");
  await checkPage(page);

  await page.locator("#exchange-string").fill(">>>this is not one<<<");
  await fill.click();
  await expect(page.locator("#error-summary")).toContainText("Foreman could not read this as a map exchange string");
  await page.locator("#error-summary a").click();
  await expect(page.locator("#exchange-string")).toBeFocused();
  await expect(page.locator("#exchange-string")).toHaveValue(">>>this is not one<<<");

  await page.locator("#exchange-string").fill(exchange("2.0.77.txt"));
  await fill.click();
  await expect(page.locator("#error-summary")).toContainText("made by Factorio 2.0.77, but this world uses 2.1.24");
  await checkPage(page);

  await page.locator("#exchange-string").fill(exchange("2.1.24.txt"));
  await fill.click();
  await expect(page.locator("#exchange-string-error")).toHaveCount(0);
  await save(page);
  for (const f of ["map-gen-settings.json", "map-settings.json"]) {
    const doc = JSON.parse(readFileSync(configFile(foreman.dataDir, id, f), "utf8"));
    expect(typeof doc).toBe("object");
  }
  const seed = worldJSON(foreman.dataDir, id).new_map.seed;
  expect(Number.isInteger(seed)).toBe(true);
});

// SPEC 5.6: any change writes both files in full and passes no preset.
test("a changed setting writes both files and no preset", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Custom one" });
  await tab(page, "Advanced").click();
  await page.getByLabel("Width").fill("512");
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  await checkPage(page);
  await save(page);
  expect(JSON.parse(readFileSync(configFile(foreman.dataDir, id, "map-gen-settings.json"), "utf8")).width).toBe(512);
  const ms = JSON.parse(readFileSync(configFile(foreman.dataDir, id, "map-settings.json"), "utf8"));
  expect(ms.enemy_expansion.evolution_group_size_factor).toBe(8);
  expect(worldJSON(foreman.dataDir, id).new_map.preset ?? "").toBe("");
});

test("errors name the field, keep what was typed and make nothing", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  await page.getByLabel("World name").fill("base"); // the name of the active world
  await (await typedVersion(page)).fill("2.1.24");
  await page.getByRole("button", { name: "Next: Mods" }).click();

  const summary = page.locator("#error-summary");
  await expect(summary).toContainText("Another world already has this name");
  await summary.getByRole("link").click();
  await expect(page.getByLabel("World name")).toBeFocused();
  await expect(page.getByLabel("World name")).toHaveValue("base");
  await expect(page.getByLabel("World name")).toHaveAttribute("aria-invalid", "true");
  await checkPage(page);
  expect(readdirSync(join(foreman.dataDir, "worlds")).filter((n) => !n.startsWith("."))).toEqual(["base"]);
});

test("a seed error names the field, keeps what was typed and saves nothing", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page);
  const before = worldJSON(foreman.dataDir, id).new_map;
  await page.locator("#generate-seed").fill("not a number");
  await page.getByRole("button", { name: "Finish" }).click();

  await expect(page.locator("#error-summary")).toContainText("Enter the seed as a whole number");
  await expect(page.locator("#generate-seed")).toHaveValue("not a number");
  // A seed error is in no tab, so the page keeps the tab it was on.
  await expect(page.locator("#panel-resources")).toBeVisible();
  await checkPage(page);
  await expect(page.locator("#world-ready")).toHaveCount(0);
  expect(worldJSON(foreman.dataDir, id).new_map).toEqual(before);
});

test("a long world name fits at any width", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  const name = "A very long world name ".repeat(3).trim().slice(0, 60);
  await page.getByLabel("World name").fill(name);
  await page.getByRole("button", { name: "Next: Mods" }).click();
  // Step 2's title is the step's name, as on the other steps; the world's name is in the crumb (DESIGN 8.6).
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Mods");
  await expect(page.locator(".pagehead__crumb")).toContainText(name);
  await checkPage(page);
});

// DESIGN 8.6: on a desktop Preview size sits above the picture, in reach
// without scrolling; the picture takes the column's width and never shrinks
// for what shows under it (DESIGN 8.8).
for (const [width, height] of [[1920, 950], [1440, 780]] as const) {
  test(`the preview pane keeps Preview size in reach at ${width}x${height}`, { tag: "@looks" }, async ({ page, foreman, fakeGame }, info) => {
    test.skip(info.project.name.startsWith("phone"), "a desktop layout");
    await page.setViewportSize({ width, height });
    await setUp(page, foreman, fakeGame!);
    await openNewMap(page);
    // The page draws One planet by itself; pressing Preview map as well raced its reply on CI.
    await expect(page.locator(".gen-preview .pictures img")).toHaveCount(1);
    // Scroll the page until the pane sticks below the top strip.
    await page.evaluate(() => window.scrollBy(0, document.querySelector(".gen-preview")!.getBoundingClientRect().top - 40));
    const m = await page.evaluate(() => {
      const pane = document.querySelector(".gen-preview")!;
      return {
        top: pane.scrollTop,
        scroll: pane.scrollHeight,
        client: pane.clientHeight,
        slider: document.querySelector(".gen-preview .field.step")!.getBoundingClientRect().bottom,
        bar: document.querySelector(".generate > .form-foot")!.getBoundingClientRect().top,
        picture: document.querySelector(".gen-preview .pictures img")!.getBoundingClientRect().width,
        column: pane.clientWidth - parseFloat(getComputedStyle(pane).paddingLeft) - parseFloat(getComputedStyle(pane).paddingRight),
      };
    });
    expect(m.top).toBe(0);
    // The picture is as wide as the pane's column, whatever the window's height (DESIGN 8.8): the
    // pane scrolls under it rather than shrink it to the room left.
    expect(m.picture).toBeGreaterThan(m.column * 0.9);
    expect(m.slider).toBeLessThanOrEqual(m.bar);
    await expect(page.locator(".gen-preview .field.step")).toBeInViewport({ ratio: 1 });
    // A card narrower than the column sits in its middle.
    const [left, right] = await page.evaluate(() => {
      const f = document.querySelector(".gen-preview .pictures figure")!.getBoundingClientRect();
      const l = document.querySelector(".gen-preview .pictures")!.getBoundingClientRect();
      return [f.left - l.left, l.right - f.right];
    });
    expect(Math.abs(left - right)).toBeLessThanOrEqual(1);
    await page.screenshot({ path: `../screenshots/generate-preview-fit-${width}x${height}-${info.project.name}.png` });
    // It comes before the picture in the code too, so Tab meets it where the eye does (WCAG 2.4.3).
    const before = await page.evaluate(() => {
      const field = document.querySelector("#preview-size-field")!;
      const list = document.querySelector(".gen-preview .pictures")!;
      return Boolean(field.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING);
    });
    expect(before).toBe(true);
    // A step redraws the picture; the control keeps its focus and value across the reply.
    const control = page.locator("#preview-size-field").getByRole(width > 1500 ? "slider" : "combobox");
    await control.focus();
    await page.keyboard.press(width > 1500 ? "ArrowRight" : "ArrowDown");
    await expect(page.locator(".gen-preview .pictures img")).toHaveAttribute("width", "1408");
    await expect(control).toBeFocused();
  });
}

// DESIGN 8.6: side-by-side fields share label, hint and control rows, so a
// control lines up with its neighbour's even when only one has a hint.
test("paired fields line up their controls on a wide screen", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  test.skip(test.info().project.name.startsWith("phone"), "a phone project emulates a phone; the widths are set here on desktop");
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  const box = async (sel: string) => (await page.locator(sel).boundingBox())!;
  const top = async (sel: string) => (await box(sel)).y;
  await page.setViewportSize({ width: 1920, height: 1080 });
  expect(await top("#generate-name")).toBeCloseTo(await top("#generate-version-select"), 0);
  // The narrowest width at which the pair sits side by side: 90rem for name and version.
  for (const width of [1440, 1200, 1100]) {
    await page.setViewportSize({ width, height: 1080 });
    if ((await box("#generate-version-select")).x > (await box("#generate-name")).x)
      expect(await top("#generate-name")).toBeCloseTo(await top("#generate-version-select"), 0);
  }
});

test("the preset and seed line up their controls on a wide screen", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  test.skip(test.info().project.name.startsWith("phone"), "a phone project emulates a phone; the widths are set here on desktop");
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  const box = async (sel: string) => (await page.locator(sel).boundingBox())!;
  const top = async (sel: string) => (await box(sel)).y;
  await page.setViewportSize({ width: 1920, height: 1080 });
  expect(await top("#generate-preset")).toBeCloseTo(await top("#generate-seed"), 0);
  // The narrowest width at which the pair sits side by side: a map section of 40rem for preset and seed.
  for (const width of [1440, 1200, 1100]) {
    await page.setViewportSize({ width, height: 1080 });
    if ((await box("#generate-seed")).x > (await box("#generate-preset")).x)
      expect(await top("#generate-preset")).toBeCloseTo(await top("#generate-seed"), 0);
  }
});

// SPEC 10.7: with no version list, the field to type a version in is open.
test("opens the typed version field while Docker Hub is unreachable", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  await page.waitForLoadState("networkidle");
  await expect(page.locator("#generate-version-select option")).toHaveText(["2.1.24, same as the active world", "Docker Hub cannot be reached; type a version below"]);
  // The list says to type a version, so the field to type it in is open.
  await expect(page.getByLabel("Or type a version")).toBeVisible();
});

// SPEC 5.6: step 1 refuses Space Age on a game line without it, on the field.
test("Space Age is refused for 1.1 on step 1, and the fixed form makes the world", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  await (await typedVersion(page)).fill("1.1.110");
  await page.getByLabel("World name").fill("Old game");
  await page.getByLabel("Download the game image", { exact: false }).uncheck();
  await page.getByRole("button", { name: "Next: Mods" }).click();
  await expect(page.locator("#error-summary")).toContainText("Space Age needs Factorio 2.0 or later");
  await page.getByLabel("Space Age is on").uncheck();
  await page.getByRole("button", { name: "Next: Mods" }).click();
  await expect(page).toHaveURL(/\/worlds\/old-game\/mods(\?generated=1)?$/);
  expect(worldJSON(foreman.dataDir, "old-game")).toMatchObject({ game_version: "1.1.110", space_age: false });
});

// DESIGN 8.6: step 3 lays the map options out for its world's game line.
test("a world's presets and map key follow its game line", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page, { name: "Two one" });
  const presets = page.locator("#generate-preset");
  await expect(presets.locator("option", { hasText: "Lakes" })).toHaveCount(1);
  await expect(page.locator('input[name="map_key"]')).toHaveValue("2.1|1");

  await openNewMap(page, { name: "One one", step1: oldGameStep1 });
  await expect(page.locator('input[name="map_key"]')).toHaveValue("1.1|0");
  await expect(presets.locator("option", { hasText: "Lakes" })).toHaveCount(0);
  await expect(presets.locator("option", { hasText: "Ribbon world" })).toHaveCount(1);
});

// SPEC 5.6, DESIGN 8.7: 1.1's file holds three choices the later lines lack.
test("1.1 offers recipe, technology and research queue choices; 2.1 does not", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page, { name: "Two one" });
  await tab(page, "Advanced").click();
  await expect(page.getByLabel("Recipe difficulty")).toHaveCount(0);
  await expect(page.getByLabel("Spoiling rate")).toHaveValue("100");

  const id = await openNewMap(page, { name: "Old game plus", step1: oldGameStep1 });
  await expect(page.locator('input[name="map_key"]')).toHaveValue("1.1|0");
  await expect(page.locator("#generate-preset option", { hasText: "Ribbon world" })).toHaveCount(1);
  await tab(page, "Advanced").click();
  const recipe = page.getByLabel("Recipe difficulty");
  await expect(recipe).toHaveValue("0");
  await expect(recipe.locator("option")).toHaveText(["Normal", "Expensive"]);
  await expect(page.getByLabel("Technology difficulty")).toHaveValue("0");
  await expect(page.getByLabel("Research queue")).toHaveValue("always");
  await expect(page.getByLabel("Research queue").locator("option")).toHaveText(["After victory", "Always", "Never"]);
  await expect(page.getByLabel("Spoiling rate")).toHaveCount(0);
  await expect(page.locator("#preset-modified")).toHaveText("");
  await recipe.selectOption("1");
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  await page.getByLabel("Research queue").selectOption("never");
  await checkPage(page);

  await save(page);
  const ds = JSON.parse(readFileSync(configFile(foreman.dataDir, id, "map-settings.json"), "utf8")).difficulty_settings;
  // Numbers stay numbers and words stay words.
  expect(ds).toMatchObject({ recipe_difficulty: 1, technology_difficulty: 0, research_queue_setting: "never" });
});


// DESIGN 8.8: the preview is optional and adds no screen to Generate.
test.describe("map preview", () => {
  let id = "";
  test.beforeEach(async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    id = await openNewMap(page, { name: "Previewed" });
  });

  test("shows one picture per planet, keeps the seed it used, and the save keeps that map", async ({ page, foreman }) => {
    await page.getByRole("button", { name: "Preview map" }).click();
    const section = page.getByRole("region", { name: "Map preview" });
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(section.getByRole("img", { name: /^Map preview of Nauvis, seed \d+\. The pin is where players start\.$/ })).toBeVisible();
    await expect(page.locator("#announcer")).toContainText("Map preview ready.");
    // The blank seed now holds the one the pictures used.
    const seed = await page.locator("#generate-seed").inputValue();
    expect(seed).toMatch(/^\d+$/);
    await expect(section).toContainText(`Seed ${seed}`);
    const sizes = await planetPictures(page).evaluateAll((imgs) => (imgs as HTMLImageElement[]).map((i) => i.naturalWidth));
    expect(sizes.every((w) => w > 0)).toBe(true);
    await checkPage(page);

    await save(page);
    expect(worldJSON(foreman.dataDir, id).new_map.seed).toBe(Number(seed));
  });

  test("changed settings take the seed too", async ({ page }) => {
    await setStep(page, "mg-nauvis-iron-ore-size", "200");
    await page.getByRole("button", { name: "Preview map" }).click();
    const section = page.getByRole("region", { name: "Map preview" });
    await expect(planetPictures(page)).toHaveCount(5);
    expect(await page.locator("#generate-seed").inputValue()).toMatch(/^\d+$/);
    await save(page);
  });

  test("a world without Space Age lays out Nauvis alone, and its preview has one picture", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page, { name: "Plain preview", step1: (p) => p.getByLabel("Space Age is on").uncheck() });
    await expect(page.locator("#panel-resources details")).toHaveCount(0);
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(page.getByRole("region", { name: "Map preview" }).getByRole("img")).toHaveCount(1);
    await save(page);
  });

  test("a game that fails says so, and the save still works", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await fakeGame!.call("/preview-mode", { mode: "fail" });
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(page.locator("#preview .message--error")).toContainText("The game could not make the map preview. You can still generate the world.");
    await expect(page.getByRole("button", { name: "Finish" })).toBeEnabled();
    await checkPage(page);
    await save(page);
  });

  // Step 3 keeps its form as typed; the preview slot lists the problems, each linked to its field (SPEC 5.6).
  test("a bad form keeps the form and lists its errors in the preview", { tag: "@looks" }, async ({ page }) => {
    await page.locator("#generate-seed").fill("not a number");
    await page.getByRole("button", { name: "Preview map" }).click();
    const preview = page.locator("#preview");
    await expect(preview).toContainText("Enter the seed as a whole number");
    await expect(page.locator("#generate-seed")).toHaveValue("not a number");
    await preview.getByRole("link", { name: /Enter the seed/ }).click();
    await expect(page.locator("#generate-seed")).toBeFocused();
  });
});

// SPEC 5.6: the settings page reached by Back shows the server's settings
// whole. A browser that put back some fields from the earlier visit, and not
// the hidden ones that say which preset filled them, showed an untouched
// Default as "[modified]" and stopped the first save.
test.describe("coming back to the map settings", () => {
  let id = "";
  test.beforeEach(async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    id = await openNewMap(page, { name: "Again" });
  });

  test("settings changed on the earlier visit are not put back, so Default stays unmodified after Preview map", async ({ page }) => {
    await tab(page, "Advanced").click();
    await page.locator("#ms-pollution-enabled").uncheck();
    await tab(page, "Enemy").click();
    await page.locator("#ms-enemy-expansion-enabled").uncheck();
    await expect(page.locator("#preset-modified")).toHaveText("[modified]");
    await page.goto("/");
    await page.goBack();
    await expect(page.locator("#generate-preset")).toHaveValue("default");
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(page.locator("#ms-pollution-enabled")).toBeChecked();
    await expect(page.locator("#ms-enemy-expansion-enabled")).toBeChecked();
    await expect(page.locator("#preset-modified")).toHaveText("");
    await expect(page.locator("#ach-summary")).toBeHidden();
  });

  // Playwright's Chromium keeps no back-forward cache, so the restore is stood in
  // for: a box changed with no event, then the pageshow such a restore fires.
  test("a page restored from the back-forward cache draws its marks and preview from its fields", async ({ page }) => {
    await expect(page.getByRole("region", { name: "Map preview" }).getByRole("img")).toHaveCount(1);
    const drawn = page.waitForRequest((r) => r.url().endsWith("/generate/preview") && new URLSearchParams(r.postData() ?? "").get("auto") === "1");
    await page.evaluate(() => {
      (document.getElementById("ms-pollution-enabled") as HTMLInputElement).checked = false;
      window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }));
    });
    await expect(page.locator("#preset-modified")).toHaveText("[modified]");
    await expect(page.locator("#ach-summary")).toBeVisible();
    await expect(page.locator("#ms-pollution-enabled-ach")).not.toBeEmpty();
    expect(new URLSearchParams((await drawn).postData() ?? "").has("ms.pollution.enabled")).toBe(false);
  });

  test("a preset chosen on the earlier visit is not put back, so the first save makes the map shown", { tag: "@looks" }, async ({ page, foreman }) => {
    await page.locator("#generate-preset").selectOption({ label: "Ribbon world" });
    await expect(page.locator("#mg-nauvis-iron-ore-size")).not.toHaveValue("100");
    await page.goto("/");
    await page.goBack();
    const shown = await page.locator("#generate-preset").inputValue();
    await save(page);
    // The Default preset is passed as none (SPEC 5.6).
    expect(worldJSON(foreman.dataDir, id).new_map.preset || "default").toBe(shown);
  });
});

// DESIGN 8.8, SPEC 17.3: the person who pressed Preview map keeps their place,
// hears what happened, and is never told about errors they have fixed.
test.describe("the preview keeps focus and says what happened", () => {
  let id = "";
  test.beforeEach(async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    id = await openNewMap(page, { name: "Focus" });
  });

  test("focus stays on Preview map while it runs and after the pictures arrive", { tag: "@looks" }, async ({ page }) => {
    const button = page.getByRole("button", { name: "Preview map" });
    // The answer is held back for a moment, so the busy state can be seen.
    await page.route("**/generate/preview", async (route) => {
      await new Promise((r) => setTimeout(r, 1000));
      await route.continue();
    });
    // Preview map's own posts; htmx names the button that sent each.
    let posts = 0;
    page.on("request", (r) => {
      if (r.method() === "POST" && r.headers()["hx-trigger"] === "preview-button") posts++;
    });
    await button.focus();
    await page.keyboard.press("Enter");
    // Busy is aria-disabled and aria-busy, never disabled, so the button
    // keeps focus and shows the ring (DESIGN 7.1).
    await expectBusy(button, "Preview map");
    await expect(page.locator("#preview-status .working")).toBeVisible();
    // A second press, by key or pointer, sends nothing.
    await page.keyboard.press("Enter");
    await button.click({ force: true });
    await expect(button).toBeFocused();

    await expect(planetPictures(page)).toHaveCount(5);
    await expect(button).toBeFocused();
    await expectIdle(button);
    expect(posts, "the second press is not sent").toBe(1);
    await expect(page.locator("#announcer")).toContainText("Map preview ready.");
  });

  test("a busy save does nothing, even from the Enter key in a text field", async ({ page }) => {
    await page.route("**/generate/preview", async (route) => {
      await new Promise((r) => setTimeout(r, 1500));
      await route.continue();
    });
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(page.getByRole("button", { name: "Preview map" })).toHaveAttribute("aria-disabled", "true");
    // A held action says why it does nothing now: the preview's status
    // describes it, and its own description comes back after (DESIGN 7.1).
    const finish = page.getByRole("button", { name: "Finish" });
    await expect(finish).toHaveAttribute("aria-disabled", "true");
    await expect(finish).toHaveAccessibleDescription(/Drawing the map preview for the current settings/);
    await page.locator("#generate-seed").press("Enter");
    await page.getByRole("button", { name: "Finish" }).click({ force: true });
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(finish).not.toHaveAttribute("aria-disabled", /.*/);
    await expect(finish).not.toHaveAttribute("aria-describedby", /preview-status/);
    // Neither attempt saved: the page is still the form.
    await expect(page).toHaveURL(newMapPath(id));
    await expect(page.locator("#world-ready")).toHaveCount(0);
  });

  test("an old error summary is dropped, and the preview is still announced", { tag: "@looks" }, async ({ page }) => {
    await page.locator("#generate-seed").fill("not a number");
    await page.getByRole("button", { name: "Finish" }).click();
    await expect(page.locator("#error-summary")).toBeFocused();
    await page.locator("#generate-seed").fill("55");
    const button = page.getByRole("button", { name: "Preview map" });
    await button.focus();
    await page.keyboard.press("Enter");
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(page.locator("#error-summary")).toHaveCount(0);
    await expect(page.locator("#announcer")).toContainText("Map preview ready.");
    await expect(button).toBeFocused();
  });

  test("an expired session sends the person to sign-in and announces no success", async ({ page }) => {
    await page.context().clearCookies();
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(page).toHaveURL(/\/signin/);
    await expect(page.locator("#announcer")).not.toContainText("Map preview ready.");
  });

  test("a failed request writes a sentence in the preview and the announcer", { tag: "@looks" }, async ({ page }) => {
    const button = page.getByRole("button", { name: "Preview map" });
    await page.route("**/generate/preview", (route) => route.fulfill({ status: 500, body: "boom" }));
    await button.focus();
    await page.keyboard.press("Enter");
    const message = page.locator("#preview .message--error");
    await expect(message).toContainText("The map preview request failed.");
    await expect(page.locator("#announcer")).toContainText("The map preview request failed.");
    await expect(button).toBeFocused();
    await expectIdle(button);
    await checkPage(page);

    await page.unroute("**/generate/preview");
    await page.route("**/generate/preview", (route) => route.abort("connectionreset"));
    await page.getByRole("button", { name: "Preview map" }).press("Enter");
    await expect(page.locator("#announcer")).toContainText("The map preview request failed.");
    await expect(page.locator("#preview .message--error")).toHaveCount(1);
    // The settings can still be saved.
    await page.unroute("**/generate/preview");
    await save(page);
  });
});

// SPEC 17.3: the map settings can be saved with the keyboard alone.
test("a preset with a seed is saved with the keyboard alone, previewing first", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Keys only" });
  await tabTo(page, page.locator("#generate-preset"));
  await page.keyboard.type("Rich");
  await expect(page.locator("#generate-preset")).toHaveValue("rich-resources");
  await tabTo(page, page.locator("#generate-seed"));
  await page.keyboard.type("777");
  await tabTo(page, page.getByRole("button", { name: "Preview map" }));
  await page.keyboard.press("Enter");
  await expect(planetPictures(page)).toHaveCount(5);
  await expect(page.getByRole("button", { name: "Preview map" })).toBeFocused();
  await expect(page.locator("#generate-seed")).toHaveValue("777");
  // The primary button ends the action row, after Preview map (DESIGN 7.1).
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Finish" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.locator("#world-ready")).toBeVisible();
  expect(worldJSON(foreman.dataDir, id)).toMatchObject({ new_map: { preset: "rich-resources", seed: 777 } });
});

// DESIGN 8.7: choosing a preset fills the tabs with its values, in the game's
// own words for terrain controls; left unchanged it is passed as the preset.
test("a preset fills the tabs and words terrain as the game does", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Rail" });
  await page.locator("#generate-preset").selectOption({ label: "Rail world" });
  await expect(page.locator("#mg-nauvis-iron-ore-size")).toHaveValue("300");
  // The select itself is not redrawn, so it keeps its choice.
  await expect(page.locator("#generate-preset")).toHaveValue("rail-world");
  await expect(page.locator("#mg-nauvis-iron-ore-frequency")).toHaveValue("33");
  await expect(page.locator("#mg-nauvis-water-size")).toHaveValue("150");
  await expect(page.locator("#mg-nauvis-water-frequency")).toHaveValue("200");
  await expect(page.locator("#preset-modified")).toHaveText("");
  await tab(page, "Terrain").click();
  const trees = page.getByRole("group", { name: "Trees", exact: true });
  await expect(trees.getByText("Scale")).toBeVisible();
  await expect(trees.getByText("Coverage")).toBeVisible();
  await expect(trees.getByText("Frequency")).toHaveCount(0);
  await tab(page, "Resources").click();
  const iron = page.getByRole("group", { name: "Iron ore", exact: true }).first();
  await expect(iron.getByText("Frequency")).toBeVisible();
  await checkPage(page);

  await save(page);
  expect(worldJSON(foreman.dataDir, id).new_map.preset).toBe("rail-world");
  expect(existsSync(configFile(foreman.dataDir, id, "map-gen-settings.json"))).toBe(false);
  expect(existsSync(configFile(foreman.dataDir, id, "map-settings.json"))).toBe(false);
});

// SPEC 17.3: a preset change refills the settings in place, so nothing is
// read out over the select that is reading its new option.
test("choosing a preset announces nothing", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  // Step 3 announces its own arrival and its first picture (SPEC 17.19); only what the preset says is looked at.
  await expect(page.getByRole("region", { name: "Map preview" }).getByRole("img")).toHaveCount(1);
  await page.locator("#announcer").evaluate((a) => { a.textContent = ""; });
  await page.locator("#generate-preset").selectOption({ label: "Rail world" });
  await expect(page.locator("#mg-nauvis-iron-ore-size")).toHaveValue("300");
  // The announcer writes 50 ms after a swap; give it time to be wrong.
  await page.waitForTimeout(300);
  await expect(page.locator("#announcer")).toHaveText("");
});

// The version choice is the first thing on the form; its text must show the
// version at 320 px, in every language (SPEC 22.7).
test("the version choice is not cut off at 320 px", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await setUp(page, foreman, fakeGame!);
  await page.goto("/generate");
  const select = page.locator("#generate-version-select");
  await expect(select).toContainText("2.1.24, same as the active world");
  // The text up to the version must fit inside the select's own box.
  const fits = await select.evaluate((el) => {
    const s = el as HTMLSelectElement;
    const cs = getComputedStyle(s);
    const c = document.createElement("canvas").getContext("2d")!;
    c.font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    const room = s.getBoundingClientRect().width - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight) - 24;
    return { room, version: c.measureText("2.1.24").width, whole: c.measureText(s.selectedOptions[0].text).width, ellipsis: cs.textOverflow };
  });
  expect(fits.version, "the version is the first thing shown").toBeLessThan(fits.room);
  expect(fits.ellipsis).toBe("ellipsis");
});

// DESIGN 8.7: the settings are four tabs, drawn as tabs from radios,
// so the group is one tab stop and the arrow keys move between them.
test.describe("the map settings tabs", () => {
  test.beforeEach(async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await openNewMap(page, { name: "Bad" });
  });

  test("show one panel at a time, and the arrow keys move between them", { tag: "@looks" }, async ({ page }) => {
    const panels = ["resources", "terrain", "enemy", "advanced"];
    const shown = async () => {
      const out: string[] = [];
      for (const p of panels) if (await page.locator(`#panel-${p}`).isVisible()) out.push(p);
      return out;
    };
    expect(await shown()).toEqual(["resources"]);
    await tab(page, "Enemy").click();
    expect(await shown()).toEqual(["enemy"]);
    await expect(page.getByRole("checkbox", { name: "Peaceful mode" })).toBeVisible();
    await page.keyboard.press("ArrowRight");
    await expect(page.locator("#tab-advanced")).toBeFocused();
    expect(await shown()).toEqual(["advanced"]);
    await expect(page.getByLabel("Price multiplier")).toBeVisible();
    // The tab radios are one stop: Tab leaves them for the panel's first field.
    await page.keyboard.press("Tab");
    await expect(page.locator("#panel-advanced :focus")).toHaveCount(1);
    await checkPage(page);
  });

  test("an error in a hidden tab is reached from the summary", { tag: "@looks" }, async ({ page }) => {
    await tab(page, "Enemy").click();
    await page.getByLabel("Time factor").fill("fast");
    await tab(page, "Resources").click();
    await page.getByRole("button", { name: "Finish" }).click();
    await expect(page.locator("#error-summary")).toContainText("Enter a whole number from 0 to 1000 for Time factor.");
    // The page comes back on the tab that holds the error.
    await expect(page.locator("#panel-enemy")).toBeVisible();
    await tab(page, "Resources").click();
    await page.locator("#error-summary a").click();
    await expect(page.getByLabel("Time factor")).toBeFocused();
    await expect(page.getByLabel("Time factor")).toHaveValue("fast");
  });
});

// DESIGN 8.7: sliders over the game's steps on a wide panel, selects of the
// same steps on a narrow one; each shows its value in words.
test("steps are sliders on a wide panel and selects on a phone", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  await openPlanetRow(page);
  const select = page.locator("#mg-nauvis-iron-ore-size");
  const slider = page.locator("#mg-nauvis-iron-ore-size-range");
  const value = page.locator("#mg-nauvis-iron-ore-size-value");
  if ((page.viewportSize()?.width ?? 1280) > 600) {
    await expect(slider).toBeVisible();
    await expect(select).toBeHidden();
    await expect(slider).toHaveAccessibleName("Size");
    await expect(value).toHaveText("100% (default)");
    await slider.focus();
    await page.keyboard.press("ArrowRight");
    await expect(select).toHaveValue("141");
    await expect(value).toHaveText("141%");
    await expect(slider).toHaveAttribute("aria-valuetext", "141%");
    // The value's box keeps its place: the slider does not move as the words change.
    const before = (await slider.boundingBox())!;
    await page.keyboard.press("End");
    await expect(select).toHaveValue("600");
    expect((await slider.boundingBox())!.width).toBe(before.width);
  } else {
    await expect(select).toBeVisible();
    await expect(slider).toBeHidden();
    await select.selectOption("141");
  }
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  await checkPage(page);
});

// SPEC 5.6: the Terrain tab's map type and scales, and a resource's on/off
// box, as the game's map generator has them. Off writes size 0, the game's
// own off value; map type and scales go into property_expression_names.
test("a resource switched off, a map type, a scale and a bias reach the file", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Dry island" });
  await openPlanetRow(page);
  const iron = page.getByRole("checkbox", { name: "Iron ore", exact: true });
  await expect(iron).toBeChecked();
  await iron.uncheck();
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  await tab(page, "Terrain").click();
  const mapType = page.getByLabel("Map type");
  await expect(mapType).toBeVisible();
  await expect(page.locator("#mg-map-type-range")).toHaveCount(0);
  await mapType.selectOption({ label: "Island elevation" });
  await setStep(page, "mg-moisture-scale", "200");
  await expect(page.locator("#mg-moisture-group legend")).toHaveText("Moisture");
  // Bias is a slider on a wide panel and a select on a phone, as every step is.
  const bias = page.locator("#mg-aux-bias");
  const biasSlider = page.locator("#mg-aux-bias-range");
  if ((page.viewportSize()?.width ?? 1280) > 600) {
    await expect(biasSlider).toBeVisible();
    await expect(biasSlider).toHaveAccessibleName("Bias");
    await expect(page.locator("#mg-aux-bias-value")).toHaveText("0.00 (default)");
    await biasSlider.focus();
    await page.keyboard.press("Home");
    await expect(bias).toHaveValue("-50");
  } else {
    await expect(bias).toBeVisible();
    await expect(biasSlider).toBeHidden();
    await bias.selectOption("-50");
  }
  await checkPage(page);
  await save(page);
  const mg = JSON.parse(readFileSync(configFile(foreman.dataDir, id, "map-gen-settings.json"), "utf8"));
  expect(mg.autoplace_controls["iron-ore"].size).toBe(0);
  expect(mg.autoplace_controls["copper-ore"].size).toBe(1);
  expect(mg.property_expression_names.elevation).toBe("elevation_island");
  expect(mg.property_expression_names["control:moisture:frequency"]).toBe("0.5");
  expect(mg.property_expression_names["control:aux:frequency"]).toBe("1");
  expect(mg.property_expression_names["control:aux:bias"]).toBe("-0.5");
  // A bias of 0 is left out, as the game's own generator writes it.
  expect(mg.property_expression_names["control:moisture:bias"]).toBeUndefined();
  expect(worldJSON(foreman.dataDir, id).new_map.preset ?? "").toBe("");
});

test("the island preset fills the map type, and default leaves it out of the file", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Plain" });
  await page.locator("#generate-preset").selectOption({ label: "Island" });
  await tab(page, "Terrain").click();
  await expect(page.getByLabel("Map type")).toHaveValue("elevation_island");
  await page.locator("#generate-preset").selectOption({ label: "Default" });
  await expect(page.getByLabel("Map type")).toHaveValue("elevation");
  await setStep(page, "mg-aux-scale", "50");
  await save(page);
  const mg = JSON.parse(readFileSync(configFile(foreman.dataDir, id, "map-gen-settings.json"), "utf8"));
  expect(mg.property_expression_names.elevation).toBeUndefined();
  expect(mg.property_expression_names["control:aux:frequency"]).toBe("2");
});

// DESIGN 8.6: "[modified]" shows once anything changes, with a reset.
test("[modified] shows once a setting changes, and Reset puts the preset back", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  const mark = page.locator("#preset-modified");
  const reset = page.getByRole("button", { name: "Reset to defaults" });
  // The defaults leave the reset nothing to do.
  await expect(reset).toBeHidden();
  await tab(page, "Enemy").click();
  const defaultDistance = await page.getByLabel("Maximum expansion distance").inputValue();
  await tab(page, "Resources").click();
  await page.locator("#generate-preset").selectOption({ label: "Death world" });
  await expect(page.locator("#mg-nauvis-enemy-base-size")).toHaveValue("200");
  await expect(mark).toHaveText("");
  // Another preset is not the defaults, so the reset is offered (SPEC 5.6).
  await expect(reset).toBeVisible();
  await page.locator("#generate-seed").fill("5");
  await expect(mark).toHaveText("");
  await tab(page, "Enemy").click();
  await page.getByLabel("Maximum expansion distance").fill("3");
  await expect(mark).toHaveText("[modified]");
  await page.getByLabel("Maximum expansion distance").fill("5");
  await expect(mark).toHaveText("");
  await page.getByLabel("Maximum expansion distance").fill("2");
  await reset.click();
  // The whole world goes back: the default preset and its values; the seed stays.
  await expect(page.locator("#generate-preset")).toHaveValue("default");
  await expect(page.getByLabel("Maximum expansion distance")).toHaveValue(defaultDistance);
  await expect(page.locator("#mg-nauvis-enemy-base-size")).toHaveValue("100");
  await expect(mark).toHaveText("");
  await expect(reset).toBeHidden();
  await expect(page.locator("#generate-seed")).toHaveValue("5");
  await checkPage(page);
});

// SPEC 5.6: Random seed fills a new seed from 0 to 4294967295.
test("Random seed fills a seed the game takes", async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page, { name: "Lucky" });
  const seed = page.locator("#generate-seed");
  const seen = new Set<string>();
  for (let i = 0; i < 3; i++) {
    await page.getByRole("button", { name: "Random seed" }).click();
    const v = await seed.inputValue();
    expect(v).toMatch(/^\d+$/);
    expect(Number(v)).toBeLessThanOrEqual(4294967295);
    seen.add(v);
  }
  expect(seen.size).toBeGreaterThan(1);
  await save(page);
  expect(String(worldJSON(foreman.dataDir, id).new_map.seed)).toBe(await Promise.resolve([...seen].at(-1)));
});

// SPEC 5.6: a warning beside a setting as soon as it turns
// achievements off, and one summary by the save button.
test("settings that turn achievements off are warned of at once", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  const summary = page.locator("#ach-summary");
  await expect(summary).toBeHidden();
  await tab(page, "Enemy").click();
  await page.getByRole("checkbox", { name: "Peaceful mode" }).check();
  await expect(page.locator("#mg-peaceful-ach")).toHaveText("Turns off some achievements.");
  await expect(page.getByRole("checkbox", { name: "Peaceful mode" })).toHaveAccessibleDescription(/Turns off some achievements\./);
  await expect(summary).toBeVisible();
  await expect(summary.getByRole("listitem")).toHaveText(["Cannot be unlocked in peaceful mode."]);
  await expect(page.locator("#announcer")).toHaveText("Peaceful mode turns off some achievements.");
  await page.getByLabel("Time factor").fill("20");
  await expect(page.locator("#ms-enemy-evolution-time-factor-ach")).toHaveText("Turns off some achievements.");
  await expect(summary.getByRole("listitem")).toHaveText(["Cannot be unlocked in peaceful mode.", "Cannot be unlocked with easier enemy evolution settings."]);
  await checkPage(page);
  // The server says the same of the page it sends back; a bad seed makes it send the form back.
  await page.locator("#generate-seed").fill("not a number");
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.locator("#error-summary")).toBeVisible();
  await expect(page.locator("#mg-peaceful-ach")).toHaveText("Turns off some achievements.");
  await expect(summary.getByRole("listitem")).toHaveText(["Cannot be unlocked in peaceful mode.", "Cannot be unlocked with easier enemy evolution settings."]);
  await page.getByRole("checkbox", { name: "Peaceful mode" }).uncheck();
  await page.getByLabel("Time factor").fill("40");
  await expect(summary).toBeHidden();
});

// At 320 px and 200% text, the settings still fit and keep their selects.
test("at 320 px and 200% text the settings fit", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  await page.evaluate(() => {
    document.documentElement.style.fontSize = "200%";
  });
  for (const name of ["Resources", "Terrain", "Enemy", "Advanced"]) {
    await tab(page, name).click();
    const size = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }));
    expect(size.scroll, `${name} at 200%`).toBeLessThanOrEqual(size.client);
  }
  await checkPage(page);
});

// Without script the tabs stack and the server does every redraw; a new
// preset is filled before anything is saved (filled_from).
test.describe("without script", () => {
  test.use({ javaScriptEnabled: false });

  test("the tabs stack, and a new preset is filled before the settings are saved", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    const id = await openNewMap(page, { name: "Hard", noScript: true });
    for (const p of ["resources", "terrain", "enemy", "advanced"]) await expect(page.locator(`#panel-${p}`)).toBeVisible();
    await expect(page.locator(".tabset")).toBeHidden();
    await expect(page.getByRole("button", { name: "Random seed" })).toBeHidden();
    await expect(page.locator("#mg-nauvis-iron-ore-size")).toBeVisible();

    await page.locator("#generate-preset").selectOption({ label: "Death world" });
    await page.getByRole("button", { name: "Finish" }).click();
    await expect(page.locator("#toasts .toast--error")).toContainText("The settings below were filled from the preset “Death world”.");
    await expect(page.locator("#mg-nauvis-enemy-base-size")).toHaveValue("200");
    await save(page);
    expect(worldJSON(foreman.dataDir, id).new_map.preset).toBe("death-world");

    // Reset works by a round trip.
    await page.goto(newMapPath(id));
    await page.locator("#newmap-wait").click();
    await page.getByLabel("Width").fill("64");
    await page.locator("#generate-seed").fill("not a number");
    await page.getByRole("button", { name: "Finish" }).click(); // a bad seed: shown again, changed
    await expect(page.locator("#preset-modified")).toHaveText("[modified]");
    await page.getByRole("button", { name: "Reset to defaults" }).click();
    await expect(page.getByLabel("Width")).toHaveValue("0");
  });
});

// DESIGN 7.1, WCAG 1.3.2 and 2.4.3: the action bar shows Back, Preview map
// and Save map settings in code order at every width, so the eye and Tab agree.
for (const [name, size, axis] of [
  ["a wide screen", { width: 1280, height: 800 }, "x"],
  ["a phone", { width: 360, height: 740 }, "y"],
] as const) {
  test(`the action bar's buttons follow their Tab order on ${name}`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await page.setViewportSize(size);
    await setUp(page, foreman, fakeGame!);
    await openNewMap(page);
    const bar = page.locator(".generate > .form-foot");
    await expect(page.locator("#preview-button")).toBeVisible();
    await bar.locator("#flow-back").focus();
    const seen: { id: string; pos: number }[] = [];
    for (let i = 0; i < 3; i++) {
      if (i > 0) await page.keyboard.press("Tab");
      seen.push(await bar.evaluate((el, axis) => {
        const f = document.activeElement as HTMLElement;
        const r = f.getBoundingClientRect();
        return { id: el.contains(f) ? (f.id || f.tagName) : "outside", pos: axis === "x" ? r.left : r.top };
      }, axis));
    }
    expect(seen.map((s) => s.id)).toEqual(["flow-back", "preview-button", "newmap-save"]);
    expect(seen[1].pos).toBeGreaterThan(seen[0].pos);
    expect(seen[2].pos).toBeGreaterThan(seen[1].pos);
  });
}

// SPEC 17.1: in forced colours the Generate world button keeps enough contrast,
// in the dark scheme too (STATUS recorded 1.11:1 by axe).
test.describe("the Generate world button in forced colours", () => {
  test.use({ colorScheme: "dark" });
  test("keeps its contrast", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await page.goto("/generate");
    await page.emulateMedia({ forcedColors: "active", colorScheme: "dark" });
    const results = await new AxeBuilder({ page }).include("#generate-button").withTags(wcagTags).analyze();
    expect(results.violations, "axe on the Generate world button with forced colours, dark").toEqual([]);
  });
});

// SPEC 5.12: when the favorites cannot be read, step 1 says so where the
// chooser stands, as an error, never that there are none, and the rest of the form works.
test("step 1 says the favorites could not be read", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const dir = join(foreman.dataDir, "favorites");
  chmodSync(dir, 0);
  try {
    await page.goto("/generate");
    await expect(page.locator("#favorite-chooser-unreadable")).toContainText("Foreman could not read the favorites.");
    // A failure, so an Error box led by its word (DESIGN 7.3).
    await expect(page.locator("#favorite-chooser-unreadable")).toHaveClass(/\bmessage--error\b/);
    await expect(page.locator("#favorite-chooser-unreadable strong").first()).toHaveText("Error:");
    await expect(page.locator("#favorite-chooser-empty")).toHaveCount(0);
    await expect(page.locator("#generate-button")).toBeVisible();
    await checkPage(page);
  } finally {
    chmodSync(dir, 0o750);
  }
});
