import { test, expect, checkPage, createAdmin, seedWorld, image21 } from "./foreman.js";
import { openNewMap, newMapPath } from "./newmap.js";
import type { Page } from "@playwright/test";
import { copyFileSync, existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 5.6, 14.6, 17.14, 22: step 3 of a world with the fake planet mod.
// Names Foreman knows keep its labels; the mod's own names are marked
// translate="no"; a shared control says what else it changes; a planet's own
// default is shown and kept; the preview says what it cannot show.
test.use({ fakeGameOn: true });

// Adds the fake planet mod to a world and enables it, as a Mods install would.
function addFakePlanet(dataDir: string, id: string) {
  const mods = join(dataDir, "worlds", id, "mods");
  copyFileSync(join(import.meta.dirname, "..", "testdata", "fake-planet_1.0.0.zip"), join(mods, "fake-planet_1.0.0.zip"));
  const listFile = join(mods, "mod-list.json");
  const list = (existsSync(listFile) ? JSON.parse(readFileSync(listFile, "utf8")) : { mods: [{ name: "base", enabled: true }] }) as { mods: { name: string; enabled: boolean }[] };
  list.mods = list.mods.filter((m) => m.name !== "fake-planet").concat([{ name: "fake-planet", enabled: true }]);
  writeFileSync(listFile, JSON.stringify(list));
}

async function openModded(page: Page, foreman: Parameters<typeof seedWorld>[0], fakeGame: { call: (p: string, b: Record<string, unknown>) => Promise<void> }): Promise<string> {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame.call("/image", { ref: image21, on: true });
  const id = await openNewMap(page, { name: "Modded" });
  addFakePlanet(foreman.dataDir, id);
  await page.goto(newMapPath(id));
  await expect(page.locator('#generate-form details[data-planet="fake-planet"]').first()).toBeAttached({ timeout: 60_000 });
  return id;
}

test("a modded planet's names, shared control and own default", async ({ page, foreman, fakeGame }) => {
  const id = await openModded(page, foreman, fakeGame!);

  // The planet's row and the mod's control are the mod's words, not translated.
  const planet = page.locator('#mg-resources-fake-planet');
  await expect(planet.locator('summary [translate="no"]')).toHaveText("Fake planet");
  await expect(page.locator('#mg-fake-planet-fake-ore legend [translate="no"]')).toContainText("Fake ore");
  // Stone is Foreman's own word on both planets, and says it is one value.
  await expect(page.locator("#mg-fake-planet-stone legend")).toContainText("Stone");
  await expect(page.locator('#mg-fake-planet-stone legend [translate="no"]')).toHaveCount(0);
  await expect(page.locator("#mg-fake-planet-stone-also")).toHaveText("Also changes Nauvis");
  await expect(page.locator("#mg-nauvis-stone-also")).toHaveText("Also changes Fake planet");
  await expect(page.locator('#mg-nauvis-stone-also [translate="no"]')).toHaveText("Fake planet");
  await expect(page.locator("#mg-fake-planet-stone")).toHaveAttribute("aria-describedby", "mg-fake-planet-stone-also");

  // The planet's own richness of 150 is shown as its value.
  const richness = page.locator("#mg-fake-planet-fake-ore-richness");
  await expect(richness).toHaveValue("x150");
  await expect(richness.locator("option:checked")).toHaveText("15000% (this planet's default)");
  await checkPage(page);

  // With another planet's setting moved the settings are saved as a file: the
  // untouched richness is written back as 150, and stone once.
  await page.locator("#mg-nauvis-iron-ore-size").evaluate((el: HTMLSelectElement) => {
    el.value = "200";
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.locator("#world-ready")).toBeVisible();
  const file = readFileSync(join(foreman.dataDir, "worlds", id, "config", "map-gen-settings.json"), "utf8");
  expect(JSON.parse(file).autoplace_controls["fake-ore"].richness).toBe(150);
  expect(file.match(/"stone"/g)).toHaveLength(1);
});

test("the preview says what it cannot show, and a one-color picture says why", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await openModded(page, foreman, fakeGame!);
  await page.locator("#preview-button").click();
  const line = page.locator("#preview-limit-line");
  await expect(line).toContainText("This fast preview cannot show terrain a mod makes by script.", { timeout: 60_000 });
  await line.getByRole("button", { name: /what the fast preview cannot show/ }).click();
  await expect(page.locator("#preview-limit-tip")).toBeVisible();
  // The fake game's pictures are one color.
  await expect(page.locator(".preview-one-color").first()).toContainText("everything near the start is outside the map");
  await checkPage(page);
});

test("a step 3 preview with a problem stays on step 3", async ({ page, foreman, fakeGame }) => {
  const id = await openModded(page, foreman, fakeGame!);
  await page.locator("#generate-seed").fill("not a seed");
  await page.locator("#preview-button").click();
  await expect(page.locator('#preview[data-preview="invalid"]')).toBeVisible({ timeout: 60_000 });
  await expect(page).toHaveURL(newMapPath(id));
  await expect(page.getByRole("navigation", { name: "Steps to make the world" })).toBeVisible();
  await expect(page.locator("#generate-name")).toHaveCount(0);
  await checkPage(page);
});

test("the preview says when the world's planet list could not be read", async ({ page, foreman, fakeGame }) => {
  const id = await openModded(page, foreman, fakeGame!);
  // The game's runs fail, the planet run among them; a new mod makes it run again.
  await fakeGame!.call("/preview-mode", { mode: "fail" });
  copyFileSync(join(import.meta.dirname, "..", "testdata", "fake-planet_1.0.0.zip"), join(foreman.dataDir, "worlds", id, "mods", "other-mod_1.0.0.zip"));
  await page.goto(newMapPath(id));
  await expect(page.locator("#newmap-builtin")).toBeVisible({ timeout: 60_000 });
  await page.locator("#preview-button").click();
  await expect(page.locator("#preview-fallback")).toContainText("could not read this world's planet list", { timeout: 60_000 });
  await checkPage(page);
});

test("a world mod named like Foreman's helper mod is said in the preview", async ({ page, foreman, fakeGame }) => {
  const id = await openModded(page, foreman, fakeGame!);
  // A mod with the name of the mod Foreman adds to read the planets.
  copyFileSync(join(import.meta.dirname, "..", "testdata", "fake-planet_1.0.0.zip"), join(foreman.dataDir, "worlds", id, "mods", "foreman-modsettings_1.0.0.zip"));
  await page.goto(newMapPath(id));
  await expect(page.locator("#newmap-builtin")).toBeVisible({ timeout: 60_000 });
  await page.locator("#preview-button").click();
  await expect(page.locator("#preview-fallback")).toContainText("same name as a mod Foreman adds", { timeout: 60_000 });
  await checkPage(page);
});

// SPEC 5.6, 8.7: a mod that crashes the planets read is named by
// its title with its removal, and the failure is kept: reloading does not
// run the game again until the world's mods change.
test("a mod that crashes the planet read is named, and the read is not run again", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await fakeGame!.call("/preview-mode", { mode: "mod-crash" });
  const id = await openNewMap(page, { name: "Crashing" });
  addFakePlanet(foreman.dataDir, id);
  const runs = async () => (await fakeGame!.state()).calls.filter((c) => c.includes("/containers/create")).length;
  await page.goto(newMapPath(id));
  const warning = page.locator("#newmap-builtin");
  await expect(warning).toContainText("Fake planet failed while the game read the planets", { timeout: 60_000 });
  await expect(warning).not.toContainText("try again later");
  await expect(warning.locator('[translate="no"]').first()).toHaveText("Fake planet");
  const remove = page.locator("#newmap-builtin-remove");
  await expect(remove).toHaveText("Remove Fake planet");
  await expect(remove).toHaveAttribute("href", `/worlds/${id}/mods/plan?kind=remove&name=fake-planet`);
  await expect(page.locator("#newmap-builtin-mods")).toHaveAttribute("href", `/worlds/${id}/mods`);
  await checkPage(page);
  const before = await runs();
  await page.reload();
  await expect(warning).toContainText("Fake planet failed", { timeout: 60_000 });
  await page.reload();
  await expect(warning).toContainText("Fake planet failed", { timeout: 60_000 });
  expect(await runs()).toBe(before);
});

// SPEC 5.6: a kept failure that names no mod says a change of mods tries again.
test("a kept planet-read failure with no mod named says to change the mods", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  await fakeGame!.call("/preview-mode", { mode: "fail" });
  const id = await openNewMap(page, { name: "Failing" });
  addFakePlanet(foreman.dataDir, id);
  await page.goto(newMapPath(id));
  const warning = page.locator("#newmap-builtin");
  await expect(warning).toContainText("Change the world's mods to try again.", { timeout: 60_000 });
  await expect(warning).not.toContainText("try again later");
  await expect(page.locator("#newmap-builtin-remove")).toHaveCount(0);
  await checkPage(page);
});

// SPEC 14.10, 17.24, DESIGN 7.1: step 3's Remove opens the plan with htmx,
// so over plain HTTP, where a browser marks no request with Sec-Fetch-Site,
// it lands on the plan, not its "Show the plan" button. While the plan
// loads it waits as a button does, but a plain link has no padding to give
// the ring, so at 320 px it draws none, and neither it nor the link beside
// it moves.
test.describe("step 3's Remove over plain HTTP", () => {
  test.use({ fakePortalOn: true });

  test("opens the plan, and waits without moving anything", async ({ page, foreman, fakeGame }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await createAdmin(page);
    seedWorld(foreman);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await fakeGame!.call("/preview-mode", { mode: "mod-crash" });
    const id = await openNewMap(page, { name: "Crashing" });
    addFakePlanet(foreman.dataDir, id);
    await page.goto(newMapPath(id));
    const remove = page.locator("#newmap-builtin-remove");
    await expect(remove).toBeVisible({ timeout: 60_000 });
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    let htmx = "";
    // The browser will not let a route drop a Sec-Fetch header, so the
    // request is sent from the test without them, as a plain HTTP host's.
    await page.route((url) => url.pathname.endsWith("/mods/plan"), async (route) => {
      const headers = { ...(await route.request().allHeaders()) };
      htmx = headers["hx-request"] ?? "";
      for (const k of Object.keys(headers)) if (k.startsWith("sec-fetch-")) delete headers[k];
      await held;
      await route.fulfill({ response: await route.fetch({ headers, maxRedirects: 0 }) });
    });
    // Each box where it lies on the page, as the click may scroll it.
    const boxes = () =>
      page.evaluate(() =>
        ["#newmap-builtin-remove", "#newmap-builtin-mods", "#newmap-builtin"].map((s) => {
          const r = document.querySelector(s)!.getBoundingClientRect();
          return [r.left + window.scrollX, r.top + window.scrollY, r.width, r.height];
        }),
      );
    const before = await boxes();
    await remove.click();
    await expect(remove).toHaveAttribute("aria-busy", "true");
    expect(await boxes(), "nothing moves").toEqual(before);
    await expect(remove).toHaveAttribute("data-busy-bare", "");
    expect(await remove.evaluate((a) => getComputedStyle(a, "::before").content), "no ring").toBe("none");
    expect(await remove.evaluate((a) => getComputedStyle(a).cursor)).toBe("progress");
    release();
    await expect(page).toHaveURL(/\/mods\/plan\?kind=remove&name=fake-planet$/);
    await expect(page.locator("#mod-plan")).toBeVisible();
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    expect(htmx, "htmx asked for the plan").toBe("true");
  });

  // Step 3 with the crashed mod's Remove, and every request for the plan
  // sent without Sec-Fetch headers, as a plain HTTP host's are; it returns
  // the HX-Request header the last request for the plan carried.
  async function openCrashed(page: Page, foreman: Parameters<typeof seedWorld>[0], fakeGame: { call: (p: string, b: Record<string, unknown>) => Promise<void> }) {
    await createAdmin(page);
    seedWorld(foreman);
    await fakeGame.call("/image", { ref: image21, on: true });
    await fakeGame.call("/preview-mode", { mode: "mod-crash" });
    const id = await openNewMap(page, { name: "Crashing" });
    addFakePlanet(foreman.dataDir, id);
    await page.goto(newMapPath(id));
    await expect(page.locator("#newmap-builtin-remove")).toBeVisible({ timeout: 60_000 });
    const asked = { htmx: "" };
    await page.route((url) => url.pathname.endsWith("/mods/plan"), async (route) => {
      const headers = { ...(await route.request().allHeaders()) };
      asked.htmx = headers["hx-request"] ?? "";
      for (const k of Object.keys(headers)) if (k.startsWith("sec-fetch-")) delete headers[k];
      await route.fulfill({ response: await route.fetch({ headers, maxRedirects: 0 }) });
    });
    return { id, asked };
  }

  // SPEC 5.6, 14.10: with settings not saved, Remove asks first, and
  // leaving then opens the plan with htmx, not as a plain load that would
  // land on the plan's "Show the plan" button.
  test("with unsaved settings, Remove asks, then opens the plan", async ({ page, foreman, fakeGame }) => {
    const { asked } = await openCrashed(page, foreman, fakeGame!);
    await page.locator("#generate-seed").fill("77");
    await page.locator("#newmap-builtin-remove").click();
    const dialog = page.locator("#leave-dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "Leave without saving" }).click();
    await expect(page).toHaveURL(/\/mods\/plan\?kind=remove&name=fake-planet$/);
    await expect(page.locator("#mod-plan")).toBeVisible();
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    expect(asked.htmx, "htmx asked for the plan").toBe("true");
  });

  // Step 3's script ends with its page: on the plan drawn in its place a
  // press runs none of it, so nothing throws. Back brings step 3 back from
  // htmx's history, where its script cannot set it up again, so it loads
  // anew, with its script running.
  test("the plan drawn in step 3's place runs none of step 3's script, and Back loads step 3 again", async ({ page, foreman, fakeGame }) => {
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(e.message));
    const { id } = await openCrashed(page, foreman, fakeGame!);
    await page.locator("#newmap-builtin-remove").click();
    const heading = page.getByRole("heading", { level: 1 });
    await expect(page).toHaveURL(/\/mods\/plan\?kind=remove&name=fake-planet$/);
    await expect(heading).toBeFocused();
    await heading.click();
    await page.locator("#mod-plan").click();
    await page.keyboard.press("Tab");
    // A press on a link to another page, which step 3's leave question
    // would have caught; the link itself goes nowhere, so the plan stays.
    await page.evaluate(() => {
      const link = document.querySelector<HTMLAnchorElement>('a[href^="/"]:not([data-plan-link])')!;
      link.addEventListener("click", (e) => e.preventDefault(), { once: true });
      link.click();
    });
    await checkPage(page);
    expect(errors, "no page errors on the plan").toEqual([]);
    // A mark the page keeps until it loads anew.
    await page.evaluate(() => ((window as unknown as { beforeBack: boolean }).beforeBack = true));
    await page.goBack();
    await expect(page).toHaveURL(newMapPath(id));
    await expect.poll(() => page.evaluate(() => (window as unknown as { beforeBack?: boolean }).beforeBack ?? false), { timeout: 10_000 }).toBe(false);
    await expect(page.locator("#generate-form.js-on")).toBeVisible({ timeout: 60_000 });
    // Its script runs: a change not saved makes Remove ask first.
    await page.locator("#generate-seed").fill("78");
    await page.locator("#newmap-builtin-remove").click();
    await expect(page.locator("#leave-dialog")).toBeVisible();
    await page.getByRole("button", { name: "Stay on this page" }).click();
    await expect(page.locator("#newmap-builtin-remove")).toBeFocused();
    expect(errors, "no page errors after Back").toEqual([]);
  });
});

// SPEC 5.6, 8.7: when the game stops on a clash between the world's mods,
// the planet list offers to remove the mod Factorio names, and the map
// preview names it after its own sentence, with the world's Mods tab linked.
test("a clash between mods is named on the planet list and the map preview", async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
  const id = await openNewMap(page, { name: "Clashing" });
  await fakeGame!.call("/preview-mode", { mode: "mod-conflict" });
  addFakePlanet(foreman.dataDir, id);
  await page.goto(newMapPath(id));
  const warning = page.locator("#newmap-builtin");
  await expect(warning).toContainText("Factorio reports that Fake planet removed something another mod needs", { timeout: 60_000 });
  await expect(page.locator("#newmap-builtin-remove")).toHaveText("Remove Fake planet");
  await page.locator("#preview-button").click();
  const box = page.locator("#preview .message--error");
  await expect(box).toContainText("The game could not make the map preview.", { timeout: 60_000 });
  await expect(box).toContainText("Factorio reports that the mod Fake planet removed something another mod needs.");
  await expect(box.getByRole("link", { name: "Mods tab", exact: true })).toHaveAttribute("href", `/worlds/${id}/mods`);
  await checkPage(page);
});

// SPEC 5.6, 17.4: at a phone's width, Factorio's own line, which names no
// mod and may hold a long path with no break in it, wraps inside the map
// preview's error, so the page never scrolls sideways.
test.describe("at 320 px", () => {
  test.use({ viewport: { width: 320, height: 640 } });

  test("a long line Factorio said wraps on the map preview", async ({ page, foreman, fakeGame }) => {
    await createAdmin(page);
    seedWorld(foreman);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await openNewMap(page, { name: "Narrow" });
    await fakeGame!.call("/preview-mode", { mode: "long-line" });
    await page.locator("#preview-button").click();
    const box = page.locator("#preview .message--error");
    await expect(box).toContainText("The game could not make the map preview.", { timeout: 60_000 });
    await expect(box).toContainText("Factorio said: the fake game could not read");
    await expect(box).toContainText("a-folder-name-with-no-break/a-folder-name-with-no-break/");
    await expect(box.getByRole("link", { name: "Mods tab" })).toHaveCount(0);
    await checkPage(page);
  });
});
