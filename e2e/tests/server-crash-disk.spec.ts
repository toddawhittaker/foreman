import { test, expect, checkPage, createAdmin, seedWorld, image21, live, stateBadge, type FakeGame, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";

// Two Server page notices whose cause only a game or a disk can produce: the
// crash box names the mod whose script stopped the game (SPEC 8.7), and
// the low-disk warning shows while the game runs (SPEC 8.13).

const container = "foreman-base";

async function setUp(page: Page, f: Foreman, g: FakeGame, opts: Parameters<typeof seedWorld>[1] = {}) {
  await createAdmin(page);
  seedWorld(f, opts);
  await g.call("/image", { ref: image21, on: true });
}

async function start(page: Page) {
  expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
  await expect.poll(async () => (await page.request.get("/")).text(), live).toContain("state--running");
  await page.goto("/");
}

test.describe("a mod's script fails in the running game", () => {
  test.use({ fakeGameOn: true });

  test("the crash box names the mod", async ({ page, foreman, fakeGame }) => {
    // A page names only a mod the world has (SPEC 8.7), so the world has it, with a title its author wrote.
    await setUp(page, foreman, fakeGame!, { mods: { "fake-planet": { factorio: "2.1", title: "Fake <b>Planet</b>" } } });
    await start(page);
    // The game stays down after the crash, so the box is the crash's.
    await fakeGame!.call("/hold-restarts", { name: container, on: true });
    await fakeGame!.call("/mod-crash", { name: container, mod: "fake-planet", title: "Fake <b>Planet</b>" });
    await expect(stateBadge(page)).toHaveText("Crashed", live);
    // The page shows the installed mod's title, its author's text, so it is escaped.
    const cause = page.locator(".crash-cause");
    await expect(cause).toHaveText("The mod Fake <b>Planet</b> stopped the game.", live);
    await expect(cause.locator(".ident")).toHaveText("Fake <b>Planet</b>");
    await expect(cause.locator("b")).toHaveCount(0);
    // What Factorio said comes after the cause, as on a failed start and a one-off run (SPEC 8.17).
    const said = page.locator(".crash-cause + .crash-said");
    await expect(said).toContainText("Factorio said: The mod Fake <b>Planet</b> (1.0.0) caused a non-recoverable error.");
    await expect(said.locator("b")).toHaveCount(0);
    await checkPage(page);
  });
});

test.describe("the disk holding the worlds is low", () => {
  // 3 GB: under the 4 GB warning mark and over the 2 GB reserve, so starts and snapshots still go ahead.
  test.use({ fakeGameOn: true, foremanEnv: { FOREMAN_TEST_FREE_BYTES: "3000000000" } });

  test("the Server page warns while the game runs, with a way to free space", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await page.goto("/");
    await expect(stateBadge(page)).toHaveText("Stopped", live);
    const warning = page.locator("#disk-notice .message--warning");

    await start(page);
    await expect(warning).toContainText(
      "Only 3.0 GB of disk space is free. Autosaves can fail below 2.0 GB, and snapshots stop below it.",
      live,
    );
    await expect(warning.getByRole("link", { name: "Snapshots" })).toHaveAttribute("href", /snapshots/);
    await checkPage(page);
  });
});
