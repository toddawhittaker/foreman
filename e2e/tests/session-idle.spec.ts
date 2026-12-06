import { test, expect, createAdmin, adminPassword } from "./foreman.js";

// SPEC 12.8: sessions are server-side and expire after a configurable idle
// time (FOREMAN_SESSION_IDLE). A short idle time here lets the real clock run
// past it; the session is refused by the server, not only hidden in the page.

const idleSeconds = 5;
test.use({ foremanEnv: { FOREMAN_SESSION_IDLE: `${idleSeconds}s` } });

test("a session idle past FOREMAN_SESSION_IDLE is signed out, and signing in again works", async ({ page }) => {
  await createAdmin(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Server");
  expect((await page.context().cookies()).length).toBeGreaterThan(0);

  // Last-seen is kept in whole seconds and touched once a minute, so this cannot tell idle expiry from a fixed lifetime.
  await page.waitForTimeout((idleSeconds + 1.5) * 1000);

  // The same cookie no longer reaches an admin page: the server sends it to sign in.
  const resp = await page.request.get("/settings/users", { maxRedirects: 0 });
  expect(resp.status()).toBe(303);
  expect(resp.headers()["location"]).toMatch(/^\/signin/);
  await page.goto("/worlds");
  await expect(page).toHaveURL("/signin?next=%2Fworlds");

  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Password").fill(adminPassword);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL("/worlds");
});
