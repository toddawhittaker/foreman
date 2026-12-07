import { test, expect, planRow, checkPage, setUpModsWorld, version20 } from "./foreman.js";

// SPEC 14.7, 14.10: a plan asks the mod portal about every mod it names and
// keeps a draft, so the review page opened by another site's link works no
// plan out. It shows a button instead, which posts from Foreman's own page.
// The Go handler tests count the portal calls and drafts.
test.use({ fakeGameOn: true, fakePortalOn: true, portalAccountOn: true });

const world = { version: version20, fixture: "2.0.77-no-space-age.zip" };

test("the review page opened from another site waits for its button", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  await fakePortal!.add("fp-lamp", "1.0.0", ["base >= 2.0"]);
  await setUpModsWorld(page, foreman, fakeGame!, world);
  const plan = new URL("/worlds/base/mods/plan?kind=install&name=fp-lamp", page.url()).href;
  // Another site's page, served by the test, with a plain link to the plan:
  // the browser marks the navigation cross-site and sends the Lax session.
  await page.route("http://elsewhere.test/", (route) =>
    route.fulfill({ contentType: "text/html", body: `<!doctype html><title>Elsewhere</title><a href="${plan}">Open the plan</a>` }),
  );
  await page.goto("http://elsewhere.test/");
  await page.getByRole("link", { name: "Open the plan" }).click();
  await expect(page).toHaveURL(plan);
  await expect(page.locator("#plan-error")).toContainText("Foreman could not tell that this plan was opened from its own pages");
  await expect(page.locator("#plan-error")).toHaveClass(/message--note/);
  await expect(planRow(page, "fp-lamp")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Install 1 mod" })).toHaveCount(0);
  await checkPage(page);

  // The button posts from this site's page, so the plan is worked out.
  await page.getByRole("button", { name: "Show the plan" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Install fp-lamp in Base?" })).toBeVisible();
  await expect(planRow(page, "fp-lamp")).toBeVisible();
  await expect(page.locator("#plan-error")).toHaveCount(0);
  // The bar holds the plan's own address, not the post's, so a reload asks
  // for the plan again, never posting and never a 405.
  await expect(page).toHaveURL(/\/worlds\/base\/mods\/plan\?draft=[^&]+$/);
  const reload = await page.reload();
  expect(reload?.status()).toBe(200);
  await expect(page.getByRole("heading", { level: 1, name: "Install fp-lamp in Base?" })).toBeVisible();
});
