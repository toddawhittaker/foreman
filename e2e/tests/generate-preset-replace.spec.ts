import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test, expect, checkPage, createAdmin, seedWorld, image21 } from "./foreman.js";
import type { Page } from "@playwright/test";
import { openNewMap, newMapPath } from "./newmap.js";

// Step 4's preset and Custom (SPEC 5.6): a preset chosen over changed
// settings replaces them, says so, and offers Undo, with no question asked;
// a preset chosen while a redraw is on its way is kept. And a preview
// refused for a missing game image offers the image's download (SPEC 5.6, 17.9).

const tab = (page: Page, name: string) => page.locator("label.tab", { hasText: new RegExp(`^\\s*${name}\\s*$`) });

async function recordAnnouncer(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { said: string[] };
    w.said = [];
    const a = document.getElementById("announcer")!;
    new MutationObserver(() => { if (a.textContent) w.said.push(a.textContent); }).observe(a, { childList: true, characterData: true, subtree: true });
  });
  return () => page.evaluate(() => (window as unknown as { said: string[] }).said);
}

test.use({ fakeGameOn: true });
test.beforeEach(async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame!.call("/image", { ref: image21, on: true });
});

test("a preset chosen over changes replaces them, says so, and Undo brings them back", { tag: "@looks" }, async ({ page }) => {
  await openNewMap(page);
  await tab(page, "Enemy").click();
  const distance = page.getByLabel("Maximum expansion distance");
  await distance.fill("3");
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  const said = await recordAnnouncer(page);
  let asked = false;
  page.on("dialog", (d) => { asked = true; void d.dismiss(); });

  // As a click or Tab does, the field is left before the preset is chosen.
  await page.locator("#generate-preset").focus();
  await page.locator("#generate-preset").selectOption("death-world");
  const note = page.locator("#preset-replaced");
  const undo = page.getByRole("button", { name: "Undo", exact: true });
  await expect(note).toBeVisible();
  await expect(note).toHaveText("The preset replaced your changes.");
  await expect(undo).toBeVisible();
  // The button's short name is read with the note, which says what it undoes.
  await expect(undo).toHaveAccessibleDescription("The preset replaced your changes.");
  await expect(distance).not.toHaveValue("3");
  await expect(page.locator("#preset-modified")).toHaveText("");
  await expect.poll(said).toContain("The preset replaced your changes.");
  // Choosing the preset keeps the focus where it was; nothing asked first.
  await expect(page.locator("#generate-preset")).toBeFocused();
  expect(asked).toBe(false);
  await checkPage(page);

  await undo.click();
  await expect(page.locator("#generate-preset")).toHaveValue("default");
  await expect(distance).toHaveValue("3");
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  await expect(note).toBeHidden();
  await expect(undo).toBeHidden();
  await expect.poll(said).toContain("Your map settings are back.");
});

// DESIGN 8.6: the note and Undo take the line under the preset as it was, so
// nothing below moves, at phone width and in the longer languages too.
for (const lang of ["en", "cs", "de", "es", "fr", "pl", "ru", "zh-Hans"]) {
  test(`the note keeps the line under the preset its height at 320 px (${lang})`, async ({ page, foreman }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.context().addCookies([{ name: "foreman_lang", value: lang, url: foreman.url }]);
    await openNewMap(page);
    await page.locator("label.tab:has(#tab-enemy)").click();
    await page.locator("#ms-enemy-expansion-max-expansion-distance").fill("3");
    await expect(page.locator("#preset-modified")).not.toHaveText("");
    const row = page.locator("#preset-box .preset-row");
    const seed = page.locator("#generate-seed");
    // Places on the page, not in the window, which may scroll.
    const top = (l: typeof seed) => l.evaluate((e) => e.getBoundingClientRect().top + window.scrollY);
    const before = (await row.boundingBox())!.height;
    const seedAt = (await top(seed)) - (await top(row));
    await page.locator("#generate-preset").focus();
    await page.locator("#generate-preset").selectOption("death-world");
    await expect(page.locator("#preset-replaced")).toBeVisible();
    await expect(page.locator("#preset-undo")).toBeVisible();
    expect((await row.boundingBox())!.height).toBe(before);
    expect((await top(seed)) - (await top(row))).toBe(seedAt);
    await page.locator("#preset-undo").click();
    await expect(page.locator("#preset-replaced")).toBeHidden();
    expect((await row.boundingBox())!.height).toBe(before);
    expect((await top(seed)) - (await top(row))).toBe(seedAt);
    // Reset and its Undo keep the line's height too.
    await page.locator("#preset-reset").click();
    await expect(page.locator("#preset-undo")).toBeVisible();
    expect((await row.boundingBox())!.height).toBe(before);
    expect((await top(seed)) - (await top(row))).toBe(seedAt);
  });
}

// An edit made while the preset's redraw is on its way is replaced by the
// reply anyway, so it does not end the Undo the reply offers (as for Reset).
test("an edit during the preset's redraw keeps the Undo", async ({ page }) => {
  const id = await openNewMap(page);
  await tab(page, "Enemy").click();
  const distance = page.getByLabel("Maximum expansion distance");
  await distance.fill("3");
  let release = () => {};
  const held = new Promise<void>((done) => { release = done; });
  await page.route(`**${newMapPath(id)}/refresh`, async (route) => { await held; await route.continue(); });
  await page.locator("#generate-preset").focus();
  await page.locator("#generate-preset").selectOption("death-world");
  await page.getByLabel("Maximum expansion distance").fill("4");
  release();
  await expect(page.getByRole("button", { name: "Undo", exact: true })).toBeVisible();
  await expect(page.locator("#preset-replaced")).toBeVisible();
});

test("a preset chosen over a preset's own values replaces nothing, so no note shows", async ({ page }) => {
  await openNewMap(page);
  await page.locator("#generate-preset").selectOption("rich-resources");
  await expect(page.getByRole("button", { name: "Reset to defaults" })).toBeVisible();
  await page.locator("#generate-preset").selectOption("death-world");
  await expect(page.locator("#map-settings")).toBeVisible();
  await expect(page.locator("#preset-replaced")).toBeHidden();
  await expect(page.locator("#preset-undo")).toBeHidden();
});

test("a preset chosen while Reset's redraw is on its way is kept", async ({ page }) => {
  const id = await openNewMap(page);
  await tab(page, "Enemy").click();
  await page.getByLabel("Maximum expansion distance").fill("3");
  // Hold Reset's reply back until the preset's has landed.
  let release = () => {};
  const held = new Promise<void>((done) => { release = done; });
  await page.route(`**${newMapPath(id)}/refresh`, async (route) => {
    if (!new URLSearchParams(route.request().postData() ?? "").get("reset")) return route.continue();
    await held;
    await route.continue().catch(() => {});
  });
  await page.getByRole("button", { name: "Reset to defaults" }).click();
  await page.locator("#generate-preset").focus();
  await page.locator("#generate-preset").selectOption("rich-resources");
  await expect(page.locator("#mg-nauvis-iron-ore-richness")).not.toHaveValue("100");
  release();
  // Whatever became of Reset's request, the choice made after it stands.
  await page.waitForTimeout(500);
  await expect(page.locator("#generate-preset")).toHaveValue("rich-resources");
  await expect(page.locator("#mg-nauvis-iron-ore-richness")).not.toHaveValue("100");
});

test("a preview refused for a missing game image offers its download", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const id = await openNewMap(page, { name: "Imageless" });
  // Without the world's game image no preview can be made.
  const version = (JSON.parse(readFileSync(join(foreman.dataDir, "worlds", id, "world.json"), "utf8")) as { game_version: string }).game_version;
  await fakeGame!.call("/image", { ref: `factoriotools/factorio:${version}`, on: false });
  const said = await recordAnnouncer(page);
  // A seed not drawn yet, so the preview is not one already held.
  await page.locator("#generate-seed").fill("424242");
  await page.locator("#preview-button").click();
  const refusal = page.locator("#preview-no-image");
  await expect(refusal).toContainText("is not downloaded here");
  const download = refusal.getByRole("button", { name: "Download game image" });
  await expect(download).toBeVisible();
  // The refusal is read out once, without the button's words.
  await expect.poll(said).toContain("Error: Foreman cannot make a preview because the game image for Factorio " + version + " is not downloaded here. Download it, then make the preview again.");
  expect((await said()).join(" ")).not.toContain("Download game image");
  await checkPage(page);
  await download.click();
  // The seed typed above is not saved, so leaving asks first, as any way off the page does.
  await page.getByRole("button", { name: "Leave without saving" }).click();
  // The world is not the active one, so its download shows on its own page.
  await expect(page).toHaveURL(new RegExp(`/worlds/${id}$`));
});
