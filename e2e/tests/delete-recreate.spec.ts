import { test, expect, checkPage, createAdmin, seedWorld, seedSecond, live, recordSaid, said } from "./foreman.js";
import { rmSync } from "node:fs";
import { join } from "node:path";

// SPEC 5.2, 5.10: a world's id comes from its name, so a world made after a
// delete can get the deleted world's id. Its pages show none of the old
// world's results, toasts or announcements.
test.use({ fakeGameOn: true });

test("a world made with a deleted world's name shows none of its results", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  // The old world's last action: a snapshot, with its Done toast.
  await page.goto("/worlds/second/snapshots");
  await page.getByLabel("Label (optional)").fill("Old world's snapshot");
  await page.getByRole("button", { name: "Take snapshot" }).click();
  await expect(page.locator("#toasts .toast--success")).toBeVisible(live);
  await expect(page.locator("main")).toContainText("Old world's snapshot");

  // Deleted, then deleted for good, and its empty snapshot folder cleared,
  // so the id is free again.
  await page.goto("/worlds/second/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Second");
  await page.getByRole("button", { name: "Delete world" }).click();
  await expect(page).toHaveURL(/\/worlds(\?deleted=second)?$/);
  await page.goto("/deleted/second/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Second");
  await page.getByRole("button", { name: "Delete for good" }).click();
  await expect(page).toHaveURL(/\/deleted(\?gone=second)?$/);
  rmSync(join(foreman.dataDir, "snapshots", "second"), { recursive: true, force: true });

  // A new world with the same name gets the same id.
  await page.goto("/generate");
  await page.getByLabel("World name").fill("Second");
  await page.getByRole("button", { name: "Next: Mods" }).click();
  await expect(page).toHaveURL(/\/worlds\/second\/mods(\?generated=1)?$/);

  // Its pages, even as the page after its own action, show and say nothing
  // of the old world.
  for (const path of ["/worlds/second?result=1", "/worlds/second/mods?result=1", "/worlds/second/snapshots"]) {
    await page.goto(path);
    await recordSaid(page);
    await expect(page.locator("#toasts [data-toast]")).toHaveCount(0);
    await expect(page.locator("main .message--error, main .message--success")).toHaveCount(0);
    await expect(page.locator("main")).not.toContainText("Old world");
    await page.waitForTimeout(300);
    expect(await said(page), path).toEqual([]);
  }
  await checkPage(page);
});
