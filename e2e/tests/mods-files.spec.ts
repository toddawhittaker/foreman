import { test, expect, checkPage, setUpModsWorld, seedSecond, doneBox, stateBadge, creates, live, makeZip, version20, openModTools, inPlace } from "./foreman.js";
import type { Page } from "@playwright/test";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 9.5 (upload a mod zip) and 9.6 (mod-settings.dat). Neither needs a
// factorio.com account, so none is set; the fake portal is on only so the Mods
// tab's status block has a portal to ask.
test.use({ fakeGameOn: true, fakePortalOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };
const modsFile = (dataDir: string, file: string) => join(dataDir, "worlds", "base", "mods", file);
const modsTable = (page: Page) => page.getByRole("table", { name: /Mods of Base/ });

const upZip = makeZip({ "up-mod_2.3.4/info.json": JSON.stringify({ name: "up-mod", version: "2.3.4", factorio_version: "2.0", dependencies: ["base >= 2.0"] }) });

test.describe("upload a mod zip", () => {
  test("the zip, then its plan, then installed, on a running game", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    const g = fakeGame!;
    await setUpModsWorld(page, foreman, g, { ...world, start: true });
    const before = await creates(g);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    // Uploading is rare, so its form is folded away.
    await page.locator("#mod-upload > summary").click();
    await page.locator("#mod-file").setInputFiles({ name: "up-mod_2.3.4.zip", mimeType: "application/zip", buffer: upZip });
    await page.getByRole("button", { name: "Upload mod", exact: true }).click();

    await expect(page.getByRole("heading", { level: 1, name: "Install the uploaded up-mod 2.3.4 in Base?" })).toBeVisible();
    await expect(page.locator("#mod-plan")).toContainText("up-mod 2.3.4, from the uploaded zip");
    // Nothing is downloaded, so there is no download line, and nothing is in the world yet.
    await expect(page.locator("#mod-plan")).not.toContainText("from the mod portal");
    await expect(page.locator("#countdown")).toBeVisible();
    await checkPage(page);
    await expect(async () => expect(readFileSync(modsFile(foreman.dataDir, "mod-list.json"), "utf8")).not.toContain("up-mod")).toPass();

    await page.getByRole("button", { name: "Install 1 mod" }).click();
    await expect(doneBox(page)).toContainText(/ Base\. Foreman took the snapshot "Before mod change" first\./, live);
    await expect(stateBadge(page)).toHaveText("Running", live);
    expect(await creates(g)).toBe(before + 1);
    expect(readFileSync(modsFile(foreman.dataDir, "up-mod_2.3.4.zip")).equals(upZip)).toBe(true);

    await page.goto("/worlds/base/mods");
    const row = modsTable(page).getByRole("row", { name: /up-mod/ });
    await expect(row).toContainText("2.3.4");
    await expect(row).not.toContainText("Disabled");
  });

  // SPEC 7.4, 9.5: the game refuses a mod made for another game line, so the
  // plan warns before the install, naming the mod and both versions.
  test("a zip made for another Factorio version is warned about before the install", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    const oldZip = makeZip({ "old-mod_1.0.0/info.json": JSON.stringify({ name: "old-mod", version: "1.0.0", factorio_version: "1.1" }) });
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await page.locator("#mod-upload > summary").click();
    await page.locator("#mod-file").setInputFiles({ name: "old-mod_1.0.0.zip", mimeType: "application/zip", buffer: oldZip });
    await page.getByRole("button", { name: "Upload mod", exact: true }).click();
    const warning = page.locator("#plan-upload-version");
    await expect(warning).toContainText(`old-mod 1.0.0 was made for Factorio 1.1, and this world runs Factorio ${version20}.`);
    expect((await warning.boundingBox())!.y).toBeLessThan((await page.locator("#act-apply").boundingBox())!.y);
    await checkPage(page);
  });

  test("a file that is not a mod zip is refused on the Mods tab, with the error summary", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await page.locator("#mod-upload > summary").click();
    await page.locator("#mod-file").setInputFiles({ name: "junk.zip", mimeType: "application/zip", buffer: Buffer.from("not a zip") });
    await page.getByRole("button", { name: "Upload mod", exact: true }).click();
    await expect(page.locator("#error-summary")).toBeFocused();
    await expect(page.locator("#mod-file-error")).toContainText("This file is not a mod zip");
    await expect(page.locator("#mod-file")).toHaveAttribute("aria-invalid", "true");
    // The refused form stays open, so the summary's link reaches the field.
    await expect(page.locator("#mod-upload")).toHaveAttribute("open", "");
    await checkPage(page);
  });
});

test.describe("mod-settings.dat", () => {
  const old = Buffer.from("OLD-SETTINGS-\x00\x01\x02");
  const fresh = Buffer.from("NEW-SETTINGS-\x00\x03\x04\x05");

  test("a world with only built-in mods has no Mod settings section", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await expect(page.getByRole("heading", { level: 2, name: "Upload a mod" })).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "Mod settings" })).toHaveCount(0);
  });

  test("a world with none says so and offers no download", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, { ...world, mods: { "some-mod": "2.0" } });
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await expect(page.getByRole("link", { name: "Download mod-settings.dat" })).toHaveCount(0);
    await expect(page.locator("#settings-heading ~ p", { hasText: "has no mod-settings.dat yet" })).toBeVisible();
    await checkPage(page);
  });

  test("download gives the world's file", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    writeFileSync(modsFile(foreman.dataDir, "mod-settings.dat"), old);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await checkPage(page);
    const download = page.waitForEvent("download");
    await page.getByRole("link", { name: "Download mod-settings.dat" }).click();
    const d = await download;
    expect(d.suggestedFilename()).toBe("mod-settings.dat");
    expect(readFileSync((await d.path())!).equals(old)).toBe(true);
  });

  test("upload while the game runs: the countdown is offered, the file is replaced, the game restarts", async ({ page, foreman, fakeGame }) => {
    const g = fakeGame!;
    await setUpModsWorld(page, foreman, g, { ...world, start: true });
    writeFileSync(modsFile(foreman.dataDir, "mod-settings.dat"), old);
    const before = await creates(g);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    const form = page.locator("form", { has: page.locator("#settings-file") });
    // Replacing is rare, so its form is folded away; the download stays in view.
    await expect(form).toBeHidden();
    await expect(page.getByRole("link", { name: "Download mod-settings.dat" })).toBeVisible();
    await page.locator("#mod-settings-replace > summary").click();
    await expect(form.locator("#countdown")).toBeVisible();
    await expect(form).toContainText("Warn the players, then save and stop the server.");
    await checkPage(page);

    await page.locator("#settings-file").setInputFiles({ name: "mod-settings.dat", mimeType: "application/octet-stream", buffer: fresh });
    await page.getByRole("button", { name: "Upload mod settings" }).click();
    await expect(doneBox(page)).toContainText("The mods of Base were changed.", live);
    await expect(stateBadge(page)).toHaveText("Running", live);
    expect(await creates(g)).toBe(before + 1);
    expect(readFileSync(modsFile(foreman.dataDir, "mod-settings.dat")).equals(fresh)).toBe(true);
    // The undo offered is the snapshot from before the change.
    await expect(page.getByRole("link", { name: "Undo this mod change" })).toBeVisible();
  });

  // The replace of a world that is not active answers with its Mods tab, so
  // it swaps in place: no reload and no history entry (DESIGN 6, "Toasts";
  // DESIGN 7.10). The active world's answer is the Server page, which loads
  // as a page (the running-game test above).
  test("the upload on another world's tab swaps the tab in place with its result", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    seedSecond(foreman, { fixture: world.fixture, version: version20 });
    const mods = join(foreman.dataDir, "worlds", "second", "mods");
    mkdirSync(mods, { recursive: true });
    writeFileSync(join(mods, "alpha_1.0.0.zip"), makeZip({ "alpha_1.0.0/info.json": JSON.stringify({ name: "alpha", version: "1.0.0", factorio_version: "2.0" }) }));
    writeFileSync(join(mods, "mod-list.json"), JSON.stringify({ mods: [{ name: "base", enabled: true }, { name: "alpha", enabled: true }] }));
    writeFileSync(join(mods, "mod-settings.dat"), old);
    await page.goto("/worlds/second/mods");
    await openModTools(page);
    await page.locator("#mod-settings-replace > summary").click();
    await page.locator("#settings-file").setInputFiles({ name: "mod-settings.dat", mimeType: "application/octet-stream", buffer: fresh });
    await inPlace(page, () => page.getByRole("button", { name: "Upload mod settings" }).click(), "Upload mod settings");
    await expect(page).toHaveURL(/\/worlds\/second\/mods(\?.*)?$/);
    await expect(doneBox(page)).toContainText("The mods of Second were changed.", live);
    expect(readFileSync(join(mods, "mod-settings.dat")).equals(fresh)).toBe(true);
  });

  test("a file over the limit is refused by the server in place", async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    writeFileSync(modsFile(foreman.dataDir, "mod-settings.dat"), old);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await page.locator("#mod-settings-replace > summary").click();
    // Past the zone, which would refuse it before sending.
    await page.locator("#settings-file").evaluate((input: HTMLInputElement) => {
      const dt = new DataTransfer();
      dt.items.add(new File([new Uint8Array(4 * 2 ** 20 + 1)], "mod-settings.dat"));
      input.files = dt.files;
    });
    await inPlace(page, () => page.getByRole("button", { name: "Upload mod settings" }).click(), "the refused upload");
    await expect(page.locator("#settings-file-error")).toContainText("larger than the limit of 4 MB");
    await expect(page.locator("#error-summary")).toBeFocused();
    // The refused form stays open, so the summary's link reaches the field.
    await expect(page.locator("#mod-settings-replace")).toHaveAttribute("open", "");
    expect(readFileSync(modsFile(foreman.dataDir, "mod-settings.dat")).equals(old)).toBe(true);
  });

  test("an empty file is refused with a field error and changes nothing", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUpModsWorld(page, foreman, fakeGame!, world);
    writeFileSync(modsFile(foreman.dataDir, "mod-settings.dat"), old);
    await page.goto("/worlds/base/mods");
    await openModTools(page);
    await page.locator("#mod-settings-replace > summary").click();
    await page.locator("#settings-file").setInputFiles({ name: "mod-settings.dat", mimeType: "application/octet-stream", buffer: Buffer.alloc(0) });
    await page.getByRole("button", { name: "Upload mod settings" }).click();
    await expect(page.locator("#error-summary")).toBeFocused();
    await expect(page.locator("#settings-file-error")).toContainText("This file is empty.");
    await checkPage(page);
    expect(readFileSync(modsFile(foreman.dataDir, "mod-settings.dat")).equals(old)).toBe(true);
  });
});
