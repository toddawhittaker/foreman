import { test, expect, planRow, checkPage, setUpModsWorld, live, version20 } from "./foreman.js";
import { expectBusy } from "./busy.js";
import type { Page } from "@playwright/test";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 14.7, 14.10: over plain HTTP to a host that is not localhost a
// browser sends no Sec-Fetch-Site, so the review page works a plan out at
// once only for an htmx request. Foreman's own links into the plan go with
// htmx, so a person using Foreman never meets the "Show the plan" button.
// The test serves over localhost, where the browser does send the header,
// so every request drops it here, as a plain HTTP host's would.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };
const panel = (page: Page) => page.locator("#plan-panel");
const hit = (page: Page, name: string) => page.locator(`#mod-${name}-hit`);

// The browser will not let a route drop a Sec-Fetch header, so each request
// for the plan page, the one page that reads it, is sent from the test
// instead, with every header but those, and its answer is handed back.
async function asPlainHTTP(page: Page) {
  await page.route((url) => url.pathname.endsWith("/mods/plan"), async (route) => {
    const headers = { ...(await route.request().allHeaders()) };
    for (const k of Object.keys(headers)) if (k.startsWith("sec-fetch-")) delete headers[k];
    const response = await route.fetch({ headers, maxRedirects: 0 });
    await route.fulfill({ response });
  });
}

test.describe("links into the plan over plain HTTP", () => {
  test.beforeEach(async ({ page, foreman, fakeGame, fakePortal }) => {
    for (const [name, versions] of Object.entries({ "fp-up1": ["1.0.0", "1.1.0"], "fp-up2": ["1.0.0", "1.2.0"] })) {
      for (const v of versions) await fakePortal!.add(name, v, ["base >= 2.0"]);
    }
    await fakePortal!.add("fp-lamp", "1.0.0", ["base >= 2.0"]);
    await setUpModsWorld(page, foreman, fakeGame!, { ...world, mods: { "fp-up1": "2.0", "fp-up2": "2.0" } });
    await asPlainHTTP(page);
  });

  test("a page load of the plan's address waits for its button", async ({ page }) => {
    // Proves the header is gone: a load, which sends no HX-Request, asks first.
    await page.goto("/worlds/base/mods/plan?kind=update");
    await expect(page.getByRole("button", { name: "Show the plan" })).toBeVisible();
  });

  test("Update all shows the plan, at its own address, with focus on its heading", { tag: "@looks" }, async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await expect(page.locator("#mod-status")).toContainText("2 mods have an update for this game version.", live);
    await page.getByRole("link", { name: "Update all" }).click();
    const heading = page.getByRole("heading", { level: 1, name: "Update the mods of Base?" });
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused();
    await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?kind=update$/);
    await expect(page).toHaveTitle(/Update the mods of Base\?/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-up1")).toContainText("1.0.0 to 1.1.0");
    await checkPage(page);
    // Back is the Mods tab again.
    await page.goBack();
    await expect(page).toHaveURL(/\/worlds\/base\/mods$/);
    await expect(page.getByRole("link", { name: "Update all" })).toBeVisible();
  });

  test("Review and install shows the plan", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-lamp");
    await hit(page, "fp-lamp").getByRole("button", { name: "Add fp-lamp to the plan", exact: true }).click();
    await expect(hit(page, "fp-lamp")).toContainText("In plan");
    await panel(page).getByRole("link", { name: "Review and install 1 mod" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Install fp-lamp in Base?" })).toBeVisible();
    await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?kind=install$/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-lamp")).toBeVisible();
  });

  // A plan drawn into the page by a link answers its controls at once: the
  // version is chosen the moment the select shows, before htmx's settle
  // delay would have passed (SPEC 9.14).
  test("a version chosen right after Change version redraws the plan", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByRole("row", { name: /fp-up1/ }).locator("details.row-menu > summary").click();
    await page.getByRole("link", { name: "Change version fp-up1", exact: true }).click();
    await page.getByLabel("Version of fp-up1").selectOption("1.1.0");
    await expect(planRow(page, "fp-up1")).toContainText("1.0.0 to 1.1.0");
  });

  // DESIGN 7.1: the Plan panel's buttons wait in the one busy shape, never
  // disabled, so focus stays on them.
  test("a Plan panel button is busy, not disabled, while its change runs", async ({ page }) => {
    await page.goto("/worlds/base/mods");
    await page.getByLabel("Mod name").fill("fp-lamp");
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route("**/worlds/base/mods/plan/mods", async (route) => {
      await held;
      await route.continue();
    });
    const add = hit(page, "fp-lamp").getByRole("button", { name: "Add fp-lamp to the plan", exact: true });
    await add.click();
    await expectBusy(add);
    release();
    await expect(hit(page, "fp-lamp")).toContainText("In plan");
    const remove = panel(page).getByRole("button", { name: "Remove fp-lamp from the plan" });
    await expect(remove).toBeVisible();
    await expect(remove).not.toHaveAttribute("aria-busy", /.*/);
  });
});

// SPEC 14.10: step 1's post passed the cross-origin check, so it sends the
// person to the plan of a favorite's mods by its draft's address, which
// shows the plan at once over plain HTTP, with no script involved.
test.describe("step 1 from a favorite over plain HTTP", () => {
  const favID = "0123456789abcdef";

  test("Next: Mods lands on the plan, not its button", async ({ page, foreman, fakeGame, fakePortal }) => {
    await fakePortal!.add("fp-signs", "1.0.0", ["base >= 2.0"]);
    await setUpModsWorld(page, foreman, fakeGame!, world);
    const dir = join(foreman.dataDir, "favorites", favID);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "favorite.json"), JSON.stringify({
      name: "Shared pack", created_at: "2026-11-15T00:00:00Z", source_world: "Base", game_version: version20,
      space_age: false, has_map_settings: false, format_version: 1, left_out: [],
      mods: [{ name: "fp-signs", version: "1.0.0", title: "Signs of the Factory" }],
    }));
    await asPlainHTTP(page);

    await page.goto("/favorites");
    await page.getByRole("link", { name: "Generate a world from Shared pack" }).click();
    await page.getByLabel("World name").fill("From pack");
    await page.getByRole("button", { name: "Next: Mods" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Install fp-signs in From pack?" })).toBeVisible();
    await expect(page).toHaveURL(/\/worlds\/from-pack\/mods\/plan\?draft=[\w-]+$/);
    await expect(page.getByRole("button", { name: "Show the plan" })).toHaveCount(0);
    await expect(planRow(page, "fp-signs")).toContainText("1.0.0");
    await expect(page.locator("#toasts [data-toast]")).toContainText("Generated From pack from the favorite.");
  });
});
