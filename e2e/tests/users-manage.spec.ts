import { test, expect, checkPage, createAdmin, adminPassword } from "./foreman.js";
import type { Page } from "@playwright/test";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import type { Foreman } from "./foreman.js";

// SPEC 12.12: an admin renames a user, resets another user's password and
// sees it once, and blocks and unblocks another user.

function sql(f: Foreman, query: string, ...args: (string | number)[]) {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    return db.prepare(query).all(...args) as Record<string, unknown>[];
  } finally {
    db.close();
  }
}

// Adds a user with the admin's password hash, so it signs in with adminPassword.
function addPasswordUser(f: Foreman, name: string) {
  sql(f, "INSERT INTO users (username, password_hash, role, created_at) SELECT ?, password_hash, 'admin', created_at FROM users WHERE username = 'admin'", name);
}

async function signIn(page: Page, name: string, password: string) {
  await page.goto("/signin");
  await page.getByLabel("Username").fill(name);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

test("an admin renames a user; a taken name is refused", async ({ page, foreman }) => {
  await createAdmin(page);
  addPasswordUser(foreman, "bob");
  addPasswordUser(foreman, "carol");
  await page.goto("/settings/users");

  await page.getByRole("link", { name: "Rename user bob" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Rename user bob");
  await expect(page.getByLabel("New username")).toHaveValue("bob");
  await checkPage(page);

  await page.getByLabel("New username").fill("CAROL");
  await page.getByRole("button", { name: "Rename user" }).click();
  await expect(page.locator("#rename-name-error")).toContainText("Another user has that name.");
  await expect(page.getByLabel("New username")).toHaveAttribute("aria-invalid", "true");
  await checkPage(page);

  await page.getByLabel("New username").fill("robert");
  await page.getByRole("button", { name: "Rename user" }).click();
  await expect(page).toHaveURL(/\/settings\/users$/);
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: The user was renamed.");
  await expect(page.locator("#user-list").getByRole("heading", { level: 3 })).toHaveText([/admin\s+You/, "robert", "carol"]);
  expect(sql(foreman, "SELECT username, detail FROM audit_log WHERE action = 'user-rename'")).toEqual([{ username: "admin", detail: "from bob to robert" }]);
});

test("a password reset is shown once and signs the user out", async ({ page, foreman, browser }) => {
  await createAdmin(page);
  addPasswordUser(foreman, "bob");
  const bob = await browser.newContext({ baseURL: foreman.url });
  const bobPage = await bob.newPage();
  await signIn(bobPage, "bob", adminPassword);
  await expect(bobPage).toHaveURL("/");

  await page.goto("/settings/users");
  await page.getByRole("link", { name: "Reset password for user bob" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Reset the password of user bob?");
  await checkPage(page);
  const resetPath = new URL(page.url()).pathname;
  await page.getByRole("button", { name: "Reset password" }).click();

  await expect(page.getByRole("heading", { level: 1 })).toHaveText("New password for bob");
  await expect(page.locator("#reset-password-once")).toContainText("Foreman will not show it again.");
  const password = (await page.locator("#reset-password").inputValue()).trim();
  expect(password).toHaveLength(26);
  await checkPage(page);

  // Bob was signed out, and only the new password signs him in.
  await bobPage.goto("/");
  await expect(bobPage).toHaveURL(/\/signin/);
  await signIn(bobPage, "bob", adminPassword);
  await expect(bobPage).toHaveURL(/\/signin/);
  await signIn(bobPage, "bob", password);
  await expect(bobPage).toHaveURL("/");
  await bob.close();

  // Nothing shows it again: not the confirm page, the list or the audit log.
  await page.goto(resetPath);
  await expect(page.locator("body")).not.toContainText(password);
  await page.goto("/settings/users");
  await expect(page.locator("body")).not.toContainText(password);
  await page.goto("/settings/audit-log");
  await expect(page.locator("body")).not.toContainText(password);
  expect(sql(foreman, "SELECT username, detail FROM audit_log WHERE action = 'password-reset'")).toEqual([{ username: "admin", detail: "bob" }]);
  const stored = sql(foreman, "SELECT password_hash FROM users WHERE username = 'bob'")[0].password_hash as string;
  expect(stored).toMatch(/^\$argon2id\$/);
  expect(stored).not.toContain(password);
});

test("a reload or going back after a reset does not show the password again", async ({ page, foreman }) => {
  await createAdmin(page);
  addPasswordUser(foreman, "bob");
  await page.goto("/settings/users");
  await page.getByRole("link", { name: "Reset password for user bob" }).click();
  await page.getByRole("button", { name: "Reset password" }).click();
  const password = (await page.locator("#reset-password").inputValue()).trim();
  // The answer was sent with no-store, so neither a reload nor going back
  // can show it from the browser's cache.
  await page.reload().catch(() => {});
  await expect(page.locator("body")).not.toContainText(password);
  await page.goto("/settings/users");
  await page.goBack().catch(() => {});
  await expect(page.locator("body")).not.toContainText(password);
});

test("the whole reset password shows at 320 px, even without field-sizing", async ({ page, foreman }) => {
  await createAdmin(page);
  addPasswordUser(foreman, "bob");
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto("/settings/users");
  await page.getByRole("link", { name: "Reset password for user bob" }).click();
  await page.getByRole("button", { name: "Reset password" }).click();
  // Firefox has no field-sizing, so the box keeps the size the stylesheet
  // gives it: switch it off to see the page as Firefox does.
  await page.addStyleTag({ content: "textarea { field-sizing: fixed !important; }" });
  const box = page.locator("#reset-password");
  await expect(box).toBeVisible();
  const fit = await box.evaluate((el: HTMLTextAreaElement) => ({
    overflowY: el.scrollHeight - el.clientHeight,
    overflowX: el.scrollWidth - el.clientWidth,
  }));
  expect(fit.overflowY).toBeLessThanOrEqual(0);
  expect(fit.overflowX).toBeLessThanOrEqual(0);
  // The copy button, when shown, sits below the box, never beside it.
  const copy = page.locator("#reset-password-copy");
  if (await copy.isVisible()) {
    const [b, c] = [await box.boundingBox(), await copy.boundingBox()];
    expect(c!.y).toBeGreaterThanOrEqual(b!.y + b!.height);
  }
  await checkPage(page);
});

test("a blocked user is signed out and refused; unblocking lets them back", async ({ page, foreman, browser }) => {
  await createAdmin(page);
  addPasswordUser(foreman, "bob");
  const bob = await browser.newContext({ baseURL: foreman.url });
  const bobPage = await bob.newPage();
  await signIn(bobPage, "bob", adminPassword);
  await expect(bobPage).toHaveURL("/");

  await page.goto("/settings/users");
  // You cannot block yourself.
  await expect(page.getByRole("link", { name: "Block user admin" })).toHaveCount(0);
  await page.getByRole("link", { name: "Block user bob" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Block user bob?");
  await checkPage(page);
  await page.getByRole("button", { name: "Block user" }).click();
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: The user is blocked and signed out everywhere.");
  await expect(page.locator("#user-list li").nth(1)).toContainText("Blocked");
  await checkPage(page);

  await bobPage.goto("/");
  await expect(bobPage).toHaveURL(/\/signin/);
  await signIn(bobPage, "bob", adminPassword);
  await expect(bobPage.locator("#password-error")).toContainText("This account is blocked.");
  await expect(bobPage).toHaveURL(/\/signin/);

  await page.getByRole("button", { name: "Unblock user bob" }).click();
  await expect(page.locator("#toasts .toast--success", { hasText: "unblocked" })).toHaveText("Done: The user is unblocked and can sign in again.");
  await expect(page.locator("#user-list li").nth(1)).not.toContainText("Blocked");
  await checkPage(page);

  await signIn(bobPage, "bob", adminPassword);
  await expect(bobPage).toHaveURL("/");
  await bob.close();
  expect(sql(foreman, "SELECT action, detail FROM audit_log WHERE action IN ('user-block', 'user-unblock') ORDER BY rowid")).toEqual([
    { action: "user-block", detail: "bob" },
    { action: "user-unblock", detail: "bob" },
  ]);
});
