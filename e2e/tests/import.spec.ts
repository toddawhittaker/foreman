import { test, expect, checkPage, createAdmin, type Foreman } from "./foreman.js";
import { typedVersion } from "./typedversion.js";
import type { Page } from "@playwright/test";
import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, statSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// The import offers the game image download, which needs Docker; the fake
// game stands in for it (SPEC 3.7). Docker Hub is never reachable here, so
// every typed version is imported unchecked (SPEC 10.7).
test.use({ fakeGameOn: true });

// The smallest valid zip: an end-of-central-directory record and no entries.
const emptyZip = Buffer.concat([Buffer.from("PK\x05\x06"), Buffer.alloc(18)]);

const fixtures = join(import.meta.dirname, "..", "..", "internal", "savefile", "testdata");

function inboxFixture(f: Foreman, folder: string, fixture: string) {
  mkdirSync(join(f.dataDir, "import", folder), { recursive: true });
  copyFileSync(join(fixtures, fixture), join(f.dataDir, "import", folder, "a.zip"));
}

function inboxJunk(f: Foreman, folder: string) {
  mkdirSync(join(f.dataDir, "import", folder), { recursive: true });
  writeFileSync(join(f.dataDir, "import", folder, "a.zip"), "not a zip");
}

// Every path under dir with its size and modification time, to prove an
// import left its source exactly as it was (SPEC 5.5).
function listing(dir: string): string[] {
  return readdirSync(dir, { recursive: true, encoding: "utf8" })
    .sort()
    .map((p) => {
      const s = statSync(join(dir, p));
      return `${p} ${s.size} ${s.mtimeMs}`;
    });
}

function worldJSON(f: Foreman, id: string) {
  return JSON.parse(readFileSync(join(f.dataDir, "worlds", id, "world.json"), "utf8"));
}

const folderForm = (page: Page) => page.locator("form", { has: page.getByRole("heading", { name: "Import a folder" }) });

test("imports a folder from the inbox, leaves it unchanged, and says Done", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  const src = join(foreman.dataDir, "import", "saves-2025");
  mkdirSync(join(src, "mods"), { recursive: true });
  const old = new Date("2025-06-01T12:00:00Z");
  for (const f of ["base.zip", "later.zip", "notes.txt", join("mods", "mod-list.json")]) {
    writeFileSync(join(src, f), f.endsWith(".zip") ? emptyZip : "{}");
    utimesSync(join(src, f), old, old);
  }
  const before = listing(src);

  await page.goto("/worlds");
  await page.getByRole("link", { name: "Import a world" }).click();
  await expect(page).toHaveURL("/import");
  // SPEC 3.5: the folder is named where the admin reaches it on the host.
  await expect(folderForm(page)).toContainText(`Put a folder of saves in ${join(foreman.dataDir, "import")}.`);
  await checkPage(page);

  // A wrong version is refused with the error summary (DESIGN 7.2).
  const form = folderForm(page);
  await expect(form.getByLabel(/saves-2025: 2 saves and mods/)).toBeChecked();
  await form.getByLabel("World name").fill("Old game");
  await (await typedVersion(form)).fill("2.0");
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page.locator("#error-summary")).toContainText("Enter the game version as three numbers");
  await expect(page).toHaveTitle(/^Error: /);
  await checkPage(page);

  await (await typedVersion(form)).fill("2.0.72");
  await form.getByLabel("Download the game image", { exact: false }).uncheck();
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL("/worlds/old-game");
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: Imported Old game.");
  await expect(page.locator(".message--warning:not(#export-warning)")).toContainText("could not reach Docker Hub to check that Factorio 2.0.72 exists");
  await expect(page.locator("dl.facts")).toContainText("Imported fromThe folder saves-2025, save base.zip");
  await expect(page.locator("dl.facts")).toContainText("2.0.72");
  await checkPage(page);

  expect(listing(src)).toEqual(before);
  const world = join(foreman.dataDir, "worlds", "old-game");
  expect(readdirSync(join(world, "saves")).sort()).toEqual(["base.zip", "later.zip"]);
  expect(readdirSync(join(world, "mods"))).toEqual(["mod-list.json"]);
  expect(worldJSON(foreman, "old-game").imported_from).toMatchObject({ folder: "saves-2025", save_size: 22 });
});

// SPEC 5.5: the empty version choice names the save's version, and
// the world name comes from the server settings when they name one.
test("a single folder is chosen, named from its server settings, and uses the save's version", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "only", "2.1.24-space-age.zip");
  mkdirSync(join(foreman.dataDir, "import", "only", "config"));
  writeFileSync(join(foreman.dataDir, "import", "only", "config", "server-settings.json"), '{"name":"Friday factory","game_password":"hush"}');
  await page.goto("/import");
  const form = folderForm(page);
  await expect(form.getByLabel(/only: 1 save.*made with Factorio 2.1.24, Space Age/)).toBeChecked();
  await expect(form.getByLabel("World name")).toHaveValue("Friday factory");
  await expect(form.locator("#folder-version-select option").first()).toHaveText("Same as the save (2.1.24)");
  await expect(form.getByLabel("Or type a version")).toHaveValue("");
  await expect(form.getByLabel("Space Age is on")).toBeChecked();
  await expect(page.locator("body")).not.toContainText("hush");
  await checkPage(page);
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL("/worlds/friday-factory");
  await expect(page.locator("dl.facts")).toContainText("2.1.24");
  expect(worldJSON(foreman, "friday-factory")).toMatchObject({ game_version: "2.1.24", space_age: true });
});

test("choosing a folder suggests its name and Space Age, but not over typed text", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "one", "2.1.24-space-age.zip");
  inboxFixture(foreman, "two", "2.0.77-no-space-age.zip");
  await page.goto("/import");
  const form = folderForm(page);
  const same = form.locator("#folder-version-select option").first();
  await expect(form.getByLabel("World name")).toHaveValue("");
  await expect(same).toHaveText("Same as the save");
  await form.getByLabel(/one: /).check();
  await expect(form.getByLabel("World name")).toHaveValue("one");
  await expect(same).toHaveText("Same as the save (2.1.24)");
  await expect(form.getByLabel("Space Age is on")).toBeChecked();
  await expect(page.locator("#announcer")).toHaveText("World name suggested: one.");
  await checkPage(page);
  await form.getByLabel(/one: /).uncheck();
  await form.getByLabel(/two: /).check();
  await expect(form.getByLabel("World name")).toHaveValue("two");
  await expect(same).toHaveText("Same as the save (2.0.77)");
  await expect(form.getByLabel("Space Age is on")).not.toBeChecked();
  await form.getByLabel("World name").fill("Mine");
  await form.getByLabel(/two: /).uncheck();
  await form.getByLabel(/one: /).check();
  await expect(form.getByLabel("World name")).toHaveValue("Mine");

  // Ticking a second folder empties the fields; going back to one puts the
  // typed name back.
  await form.getByLabel(/two: /).check();
  await expect(form.getByLabel("World name")).toHaveValue("");
  await form.getByLabel(/two: /).uncheck();
  await expect(form.getByLabel("World name")).toHaveValue("Mine");
  await expect(form.getByLabel("World name")).toBeEnabled();
});

// A save that cannot be read leaves the version to the admin.
test("an unreadable folder asks for the version", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "good", "2.1.24-space-age.zip");
  inboxJunk(foreman, "junk");
  await page.goto("/import");
  const form = folderForm(page);
  await form.getByLabel(/junk: .*game version unknown/).check();
  await expect(form.locator("#folder-version-select option").first()).toHaveText("Same as the save (could not be read, so choose or type one)");
  await form.getByLabel("World name").fill("Junk");
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page.locator("#error-summary")).toContainText("Enter the game version as three numbers");
  await checkPage(page);
});

// SPEC 5.5: Space Age that contradicts the save is warned of beside the box,
// and Space Age on a 1.1 world is refused.
test("Space Age that differs from the save is warned of, and refused for 1.1", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "plain", "2.1.24-no-space-age.zip");
  inboxFixture(foreman, "old", "1.1.110-vanilla.zip");
  await page.goto("/import");
  const form = folderForm(page);
  const warning = form.locator("#folder-space-age-warning");
  await form.getByLabel(/plain: /).check();
  await expect(warning).toBeHidden();
  await form.getByLabel("Space Age is on").check();
  await expect(warning).toHaveText("Warning: The save was made without Space Age. Factorio converts it to Space Age when it first starts, and that cannot be undone.");
  await expect(form.getByLabel("Space Age is on")).toHaveAccessibleDescription(/converts it to Space Age/);
  await checkPage(page);

  await form.getByLabel(/plain: /).uncheck();
  await form.getByLabel(/old: /).check();
  await expect(warning).toContainText("Space Age needs Factorio 2.0 or later");
  await form.getByLabel("World name").fill("Old");
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page.locator("#error-summary")).toContainText("Space Age needs Factorio 2.0 or later");
  await checkPage(page);
  expect(readdirSync(join(foreman.dataDir, "worlds")).filter((n) => !n.startsWith("."))).toEqual([]);
});

// SPEC 5.5: several folders import at once, each named after its folder
// with its save's version; a folder that cannot be read is skipped with its
// reason, and one download runs per missing version.
test("several folders import at once, each reported", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await createAdmin(page);
  inboxFixture(foreman, "sa", "2.1.24-space-age.zip");
  inboxFixture(foreman, "plain", "2.0.77-no-space-age.zip");
  inboxJunk(foreman, "junk");
  await page.goto("/import");
  const form = folderForm(page);
  await form.getByLabel(/sa: /).check();
  // A typed version and a chosen one are put away with several ticked, and
  // come back when one folder is ticked again.
  await (await typedVersion(form)).fill("2.0.72");
  await form.locator("#folder-version-select").evaluate((el: HTMLSelectElement) => {
    el.add(new Option("9.9.9", "9.9.9"));
    el.value = "9.9.9";
  });
  await form.getByLabel(/plain: /).check();
  await expect(form.getByLabel("Or type a version")).toHaveValue("");
  await expect(form.locator("#folder-version-select")).toHaveValue("");
  await form.getByLabel(/plain: /).uncheck();
  await expect(form.getByLabel("Or type a version")).toHaveValue("2.0.72");
  await expect(form.locator("#folder-version-select")).toHaveValue("9.9.9");
  await form.getByLabel(/plain: /).check();
  await expect(form.getByLabel("World name")).toBeDisabled();
  await expect(page.locator("#announcer")).toContainText("Several folders chosen");
  await form.getByLabel(/junk: /).check();
  // The per-world fields are empty, unticked, off, and say why.
  await expect(form.getByLabel("World name")).toHaveValue("");
  await expect(form.getByLabel("Space Age is on")).not.toBeChecked();
  for (const field of [form.getByLabel("World name"), form.getByLabel("Or type a version"), form.getByLabel("Space Age is on")]) {
    await expect(field).toBeDisabled();
    await expect(field).toHaveAccessibleDescription(/Tick one folder to choose its name and version/);
  }
  await expect(form.locator("#folder-version-select")).toBeDisabled();
  await checkPage(page);
  await form.getByRole("button", { name: "Import folder" }).click();

  await expect(page.locator("#toasts .toast--success")).toContainText("Done: Imported 2 folders.");
  // The way to each new world stays in the page (DESIGN 6, "Toasts").
  const done = page.locator("#import-result");
  await expect(done.getByRole("link", { name: "Open sa" })).toHaveAttribute("href", "/worlds/sa");
  await expect(done).toContainText("Downloading the game image for Factorio 2.0.77, 2.1.24.");
  await expect(page.locator(".message--warning:not(#export-warning)")).toContainText("junk: Foreman could not read its save");
  await checkPage(page);

  expect(worldJSON(foreman, "sa")).toMatchObject({ name: "sa", game_version: "2.1.24", space_age: true });
  expect(worldJSON(foreman, "plain")).toMatchObject({ name: "plain", game_version: "2.0.77", space_age: false });
  await expect.poll(async () => (await fakeGame!.state()).calls.filter((c) => c.includes("images/create")).length).toBe(2);

  // SPEC 17.9: the skipped folder has a link that leads to importing it alone.
  await page.getByRole("link", { name: "Import junk on its own" }).click();
  await expect(page).toHaveURL("/import?folder=junk");
  const alone = folderForm(page);
  await expect(alone.getByLabel(/junk: /)).toBeChecked();
  await expect(alone.getByLabel("World name")).toHaveValue("junk");
  await expect(alone.getByLabel("World name")).toBeEnabled();
  // Its version is unknown, so the typed-version field says so and has focus.
  await expect(alone.getByLabel("Or type a version")).toBeFocused();
  await expect(alone.getByLabel("Or type a version")).toHaveAccessibleDescription(/Type the version this save was made with\./);
  await expect(alone.getByText("Type the version this save was made with.")).toBeVisible();
  await checkPage(page);
  await (await typedVersion(alone)).fill("2.0.72");
  await alone.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL("/worlds/junk");

  // A folder whose version is known gets no hint and no focus change.
  await page.goto("/import?folder=sa");
  await expect(folderForm(page).getByLabel(/sa: /)).toBeChecked();
  await expect(folderForm(page).getByLabel("Or type a version")).not.toBeFocused();
  await expect(page.getByText("Type the version this save was made with.")).toHaveCount(0);
});

// WCAG 4.1.2: the three ways in are one group named for the choice, and each
// card is named by its title, with its line of text as the description.
// A link that ticks one folder opens on the folder form, even after another
// way was chosen earlier in the session.
test("the ways in are named by their titles, there is no tab row, and a folder link opens the folder form", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "sa", "2.1.24-space-age.zip");
  await page.goto("/import");
  // Import is an action from the Worlds page, like Generate, so it shows no
  // tab row in which no tab could be the current one; its breadcrumb leads back.
  await expect(page.getByRole("navigation", { name: "Worlds pages" })).toHaveCount(0);
  const ways = page.getByRole("group", { name: "How to import" });
  await expect(ways.getByRole("radio")).toHaveCount(3);
  await expect(ways.getByRole("radio", { name: "Upload a save", exact: true })).toHaveAccessibleDescription("Make a new world from one save file. If the save uses mods, the next page offers to download them from the mod portal, as a save holds only their names.");
  const folder = ways.getByRole("radio", { name: "Import a folder", exact: true });
  await expect(folder).toBeVisible();
  await expect(folder).toHaveAccessibleDescription(/import/);
  await expect(ways.getByRole("radio", { name: "Import a world file", exact: true })).toBeVisible();

  await page.locator("label:has(#import-pick-upload)").click();
  await expect(page.locator("#import-pick-upload")).toBeChecked();
  await page.goto("/import?folder=sa");
  await expect(page.locator("#import-pick-folder")).toBeChecked();
  await expect(folderForm(page).getByLabel(/sa: /)).toBeChecked();
  await expect(folderForm(page).getByLabel(/sa: /)).toBeVisible();
});

// SPEC 5.5: a folder already imported is listed apart, names its
// world, and can be imported again; one with a newer save waits again.
test("folders already imported are listed apart", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "done", "2.1.24-no-space-age.zip");
  inboxFixture(foreman, "waiting", "2.1.24-no-space-age.zip");
  await page.goto("/import");
  const form = folderForm(page);
  await form.getByLabel(/done: /).check();
  await form.getByLabel("World name").fill("First");
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL("/worlds/first");

  await page.goto("/import");
  await expect(form.getByText("Already imported.")).toBeVisible();
  const done = form.getByLabel(/done: .*Imported as First on/);
  await expect(done).toBeEnabled();
  await expect(form.getByRole("link", { name: "Open First" })).toHaveAttribute("href", "/worlds/first");
  await expect(form.getByLabel(/waiting: /)).toBeChecked(); // the one folder still waiting
  await checkPage(page);

  const later = new Date(Date.now() + 60_000);
  copyFileSync(join(fixtures, "2.1.24-no-space-age.zip"), join(foreman.dataDir, "import", "done", "b.zip"));
  utimesSync(join(foreman.dataDir, "import", "done", "b.zip"), later, later);
  await page.goto("/import");
  await expect(form.getByText("Already imported.")).toHaveCount(0);
});

// SPEC 5.5: folders that cannot be imported are listed apart, in words.
test("folders that cannot be imported are listed apart", async ({ page, foreman }) => {
  await createAdmin(page);
  mkdirSync(join(foreman.dataDir, "import", "current", "mods"), { recursive: true });
  await page.goto("/import");
  const form = folderForm(page);
  await expect(form.locator("#unimportable")).toHaveText("current: no save at its top level or in a saves folder, so it cannot be imported");
  await expect(form.getByRole("checkbox", { name: /current/ })).toHaveCount(0);
  await expect(form).toContainText("There is nothing to import");
  await checkPage(page);

  inboxFixture(foreman, "good", "2.1.24-space-age.zip");
  await page.goto("/import");
  await expect(form).not.toContainText("There is nothing to import");
  await expect(form.getByLabel(/good: 1 save/)).toBeChecked();
  await expect(form.getByLabel("World name")).toHaveValue("good");
  await checkPage(page);
});

// DESIGN 7.2: each folder checkbox points at the error when none is ticked.
test("an import with no folder chosen describes the error on every checkbox", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxJunk(foreman, "one");
  inboxJunk(foreman, "two");
  await page.goto("/import");
  const form = folderForm(page);
  await form.getByLabel("World name").fill("Imported");
  await (await typedVersion(form)).fill("2.0.72");
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page.locator("#folder-source-error")).toBeVisible();
  const boxes = form.getByRole("checkbox", { name: /: 1 save/ });
  await expect(boxes).toHaveCount(2);
  for (const box of await boxes.all()) {
    await expect(box).toHaveAttribute("aria-invalid", "true");
    await expect(box).toHaveAccessibleDescription(/^Error: /);
  }
  await checkPage(page);
});

test("import folder lists have no default fieldset border", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  inboxJunk(foreman, "my-folder");
  await page.goto("/import");
  const fieldset = page.locator("main fieldset").first();
  await expect(fieldset).toBeVisible();
  expect(await fieldset.evaluate((el) => getComputedStyle(el).borderTopWidth)).toBe("0px");
  await checkPage(page);
});

test("imports a world by uploading a save, and suggests its name", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  await page.goto("/import");
  // With no folders waiting, the page opens on uploading a save.
  await expect(page.locator("#import-pick-upload")).toBeChecked();
  await page.locator("#import-pick-folder").check();
  await expect(page.getByText("The import folder is empty")).toBeVisible();
  await page.locator("#import-pick-upload").check();
  const form = page.locator("form", { has: page.getByRole("heading", { name: "Upload a save" }) });
  await form.getByLabel("Save file").setInputFiles({ name: "my save.zip", mimeType: "application/zip", buffer: emptyZip });
  await expect(form.getByLabel("World name")).toHaveValue("my save");
  await expect(page.locator("#announcer")).toHaveText("World name suggested: my save.");
  await form.getByLabel("World name").fill("Uploaded");
  // An empty zip is no save Foreman can read, so both are chosen (SPEC 5.5).
  await (await typedVersion(form)).fill("1.1.110");
  await form.getByLabel("Turn Space Age off").check();
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page).toHaveURL("/worlds/uploaded");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Uploaded Active");
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: Imported Uploaded.");
  expect(readdirSync(join(foreman.dataDir, "worlds", "uploaded", "saves"))).toEqual(["my save.zip"]);

  // A file that is not a zip is refused and no world is made.
  await page.goto("/import");
  await form.getByLabel("World name").fill("Second");
  await (await typedVersion(form)).fill("1.1.110");
  await form.getByLabel("Save file").setInputFiles({ name: "fake.zip", mimeType: "application/zip", buffer: Buffer.from("nope") });
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page.locator("#error-summary")).toContainText("This file is not a zip file.");
  await checkPage(page);
  expect(readdirSync(join(foreman.dataDir, "worlds"))).toEqual(["uploaded"]);
});

// SPEC 5.5: the upload form cannot see the save before it is sent, so the
// version and Space Age default to the save's own, read on upload. A choice
// that converts the save is kept and warned of on the new world's page; a
// save that cannot be read asks for both and a second upload.
test("an upload is as the save was made unless chosen otherwise", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  await page.goto("/import");
  const form = page.locator("form", { has: page.getByRole("heading", { name: "Upload a save" }) });
  await expect(form.locator("#upload-version-select option").first()).toHaveText("As the save was made (read on upload)");
  const spaceAge = form.getByRole("group", { name: "Space Age" });
  await expect(spaceAge.getByRole("radio", { name: "As the save was made" })).toBeChecked();
  await expect(spaceAge.getByRole("radio", { name: "Turn Space Age on" })).toHaveAccessibleDescription(/converted to it when the world first starts/);
  for (const width of [320, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await checkPage(page);
  }

  await form.getByLabel("Save file").setInputFiles(join(fixtures, "2.1.24-no-space-age.zip"));
  await form.getByLabel("World name").fill("Plain");
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page).toHaveURL("/worlds/plain");
  expect(worldJSON(foreman, "plain")).toMatchObject({ game_version: "2.1.24", space_age: false });

  await page.goto("/import");
  await form.getByLabel("Save file").setInputFiles(join(fixtures, "2.1.24-space-age.zip"));
  await form.getByLabel("World name").fill("Space");
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page).toHaveURL("/worlds/space");
  expect(worldJSON(foreman, "space")).toMatchObject({ game_version: "2.1.24", space_age: true });

  await page.goto("/import");
  await form.getByLabel("Save file").setInputFiles(join(fixtures, "2.1.24-no-space-age.zip"));
  await form.getByLabel("World name").fill("Converted");
  await form.getByLabel("Turn Space Age on").check();
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page).toHaveURL("/worlds/converted");
  await expect(page.locator("#import-space-age-warning")).toHaveText(
    "Warning: The save was made without Space Age. Factorio converts it to Space Age when it first starts, and that cannot be undone.");
  expect(worldJSON(foreman, "converted")).toMatchObject({ space_age: true });
  await checkPage(page);

  await page.goto("/import");
  await form.getByLabel("Save file").setInputFiles({ name: "empty.zip", mimeType: "application/zip", buffer: emptyZip });
  await form.getByLabel("World name").fill("Unread");
  await form.getByRole("button", { name: "Upload and import" }).click();
  await expect(page.locator("#error-summary")).toContainText("could not read the game version or Space Age from this save");
  await expect(form.getByLabel("Save file")).toHaveAttribute("aria-invalid", "true");
  await checkPage(page);
  expect(existsSync(join(foreman.dataDir, "worlds", "unread"))).toBe(false);
});

// SPEC 5.5, 9.8: a save holds only the names of its mods, so uploading one
// that used mods lands on the plan that matches them, with the import's Done
// toast; one click there installs them. Nothing downloads before that click.
test.describe("uploading a modded save", () => {
  test.use({ fakePortalOn: true, portalAccountOn: true });

  test("lands on the match of its mods", async ({ page, foreman }) => {
    await createAdmin(page);
    await page.goto("/import");
    const form = page.locator("form", { has: page.getByRole("heading", { name: "Upload a save" }) });
    await form.getByLabel("Save file").setInputFiles(join(fixtures, "2.1.24-space-age-testmod.zip"));
    await form.getByLabel("World name").fill("Modded");
    await form.getByRole("button", { name: "Upload and import" }).click();
    // The match opens from a draft, so it shows at once even over plain HTTP (SPEC 14.10).
    await expect(page).toHaveURL(/^[^?]*\/worlds\/modded\/mods\/plan\?draft=[\w-]+$/);
    await expect(page.locator("#toasts .toast--success")).toHaveText("Done: Imported Modded.");
    await expect(page.getByRole("heading", { level: 1, name: /^Match the mods of Modded to the save/ })).toBeVisible();
    await expect(page.locator("#mod-plan")).toContainText("foreman-test");
    const modsDir = join(foreman.dataDir, "worlds", "modded", "mods");
    expect(existsSync(modsDir) ? readdirSync(modsDir).filter((n) => n.endsWith(".zip")) : []).toEqual([]);
    await checkPage(page);
  });
});

// SPEC 10.7: with no version list, a typed version still imports.
test("accepts a typed game version while Docker Hub is unreachable", async ({ page, foreman }) => {
  await createAdmin(page);
  inboxFixture(foreman, "old", "2.0.77-no-space-age.zip");
  await page.goto("/import");
  const form = folderForm(page);
  await page.waitForLoadState("networkidle");
  await expect(form.locator("#folder-version-select option")).toHaveText(["Same as the save (2.0.77)", "Docker Hub cannot be reached; type a version below"]);
  // The list says to type a version, so the field to type it in is open.
  await expect(form.getByLabel("Or type a version")).toBeVisible();
  await form.getByLabel("World name").fill("Typed");
  await (await typedVersion(form)).fill("2.0.78");
  await checkPage(page);
  await form.getByRole("button", { name: "Import folder" }).click();
  await expect(page).toHaveURL("/worlds/typed");
  await expect(page.locator("dl.facts")).toContainText("2.0.78");
  expect(worldJSON(foreman, "typed").game_version).toBe("2.0.78");
});

// Choosing a Space Age radio changes only the choice: the page does not
// scroll and nothing on it moves. The group sits near the window's foot, in
// the room the sticky foot bar keeps clear for focus (shell.css), where the
// browser used to scroll the page to clear it when a click focused a radio.
test("choosing a Space Age radio on the upload form does not scroll the page or move anything", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/import");
  const form = page.locator("form", { has: page.getByRole("heading", { name: "Upload a save" }) });
  const group = form.getByRole("group", { name: "Space Age" });
  const radios = ["As the save was made", "Turn Space Age on", "Turn Space Age off"].map((name) => group.getByRole("radio", { name }));
  await page.setViewportSize({ width: 1280, height: 900 });

  // Everything on the page that has a box, to catch anything else moving.
  const boxes = () => page.evaluate(() =>
    [...document.querySelectorAll("main *")].filter((e) => e.getBoundingClientRect().height > 0)
      .map((e) => { const r = e.getBoundingClientRect(); return [e.tagName + (e.id ? "#" + e.id : ""), r.x, r.y, r.width, r.height].join(" "); }));

  // Scrolls the page so the radio's centre is `above` px above the window's foot.
  const place = async (radio: (typeof radios)[number], above: number) => {
    await radio.evaluate((el, above) => {
      window.scrollTo(0, 0);
      const r = el.getBoundingClientRect();
      window.scrollTo(0, r.top + r.height / 2 - (innerHeight - above));
    }, above);
    const y = await page.evaluate(() => window.scrollY);
    // There is page left to scroll to, so a jump to the bottom would show.
    const room = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight - scrollY);
    expect(room, `page left below, scrollY ${y}, ${above} px above the foot`).toBeGreaterThan(40);
    // The radio is in view and not under the foot bar, so the click is its own.
    const box = (await radio.boundingBox())!;
    expect(await radio.evaluate((el, [x, y]) => document.elementFromPoint(x, y) === el, [box.x + box.width / 2, box.y + box.height / 2])).toBe(true);
    return { y, box };
  };

  for (const radio of radios) {
    for (const above of [100, 200]) {
      await page.goto("/import");
      const { y, box } = await place(radio, above);
      const before = await boxes();
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
      await expect(radio).toBeChecked();
      await expect(radio).toBeFocused();
      expect(await page.evaluate(() => window.scrollY), `scrollY after clicking ${above}px above the foot`).toBe(y);
      expect(await boxes(), `layout after clicking ${above}px above the foot`).toEqual(before);
    }
  }

  // Its label is the same target.
  for (const radio of radios) {
    await page.goto("/import");
    const label = radio.locator("xpath=..");
    await place(radio, 150);
    const y = await page.evaluate(() => window.scrollY);
    const box = (await label.boundingBox())!;
    await page.mouse.click(box.x + box.width - 4, box.y + box.height / 2);
    await expect(radio).toBeChecked();
    expect(await page.evaluate(() => window.scrollY), "scrollY after clicking the label").toBe(y);
  }

  // Arrow keys choose the next radio of the group, with room clear of the bar.
  await page.goto("/import");
  const [asMade, on, off] = radios;
  const { y } = await place(off, 220);
  const before = await boxes();
  await asMade.evaluate((el) => (el as HTMLElement).focus({ preventScroll: true }));
  for (const [key, next] of [["ArrowDown", on], ["ArrowDown", off], ["ArrowUp", on], ["ArrowUp", asMade]] as const) {
    await page.keyboard.press(key);
    await expect(next).toBeChecked();
    expect(await page.evaluate(() => window.scrollY), `scrollY after ${key}`).toBe(y);
    expect(await boxes(), `layout after ${key}`).toEqual(before);
  }
});
