import { test, expect, checkPage, createAdmin, live } from "./foreman.js";
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";

// SPEC 16.3, 17.9: a world page open while the world's game image downloads
// follows the download by itself, and says so, so the admin never has to
// reload to learn that it ended, and loses nothing typed when it does.
test.use({ fakeGameOn: true });

const fixtures = join(import.meta.dirname, "..", "..", "internal", "savefile", "testdata");

test("a world page shows its image download end without a reload", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const g = fakeGame!;
  await createAdmin(page);
  mkdirSync(join(foreman.dataDir, "import", "plain"), { recursive: true });
  copyFileSync(join(fixtures, "2.0.77-no-space-age.zip"), join(foreman.dataDir, "import", "plain", "a.zip"));
  await g.call("/pull-hold", { on: true });
  try {
    await page.goto("/import");
    const form = page.locator("form", { has: page.getByRole("heading", { name: "Import a folder" }) });
    await form.getByLabel("World name").fill("Plain");
    await expect(form.getByLabel("Download the game image", { exact: false })).toBeChecked();
    await form.getByRole("button", { name: "Import folder" }).click();
    await expect(page).toHaveURL("/worlds/plain");

    const note = page.locator("#image-download");
    await expect(note).toHaveText("Note: Downloading the game image for Factorio 2.0.77 from Docker Hub. This page updates when it ends.");
    await checkPage(page);

    // Text typed meanwhile, and its focus, outlast the download's end: the
    // page swaps the note out in place rather than reloading.
    await page.evaluate(() => ((window as unknown as { kept?: boolean }).kept = true));
    const name = page.locator("#name");
    await name.fill("Plain typed");
    await name.focus();

    await g.call("/pull-hold", { on: false });
    await expect(note).toHaveCount(0, live);
    await expect(page.locator("#world-activity")).not.toHaveAttribute("hx-trigger", /.*/);
    await expect(page.locator("#announcer")).toHaveText("The game image for Factorio 2.0.77 is downloaded.");
    expect(await page.evaluate(() => (window as unknown as { kept?: boolean }).kept)).toBe(true);
    await expect(name).toHaveValue("Plain typed");
    await expect(name).toBeFocused();
    await expect(page.locator("#world-missing-image")).toHaveCount(0);
    await checkPage(page);
  } finally {
    await g.call("/pull-hold", { on: false });
  }
});
