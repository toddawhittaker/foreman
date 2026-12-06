import { test, expect, checkPage, createAdmin, adminPassword, signOut } from "./foreman.js";
import { request } from "node:http";

// SPEC 12.11: at most 4 password checks run at once, and a sign-in beyond
// that gets a 503 page saying Foreman is busy, with Retry-After: 1. The burst
// is sent from the test, each attempt with its own unknown username and its
// own loopback address, so neither sign-in limit is reached; an unknown
// username still runs a password check.

const busy = "Foreman is busy. Wait a moment and try again.";

interface Answer {
  status: number;
  retryAfter: string | undefined;
  text: string;
}

// Every attempt gets a fresh username and loopback address, so no count ever reaches a limit.
let sent = 0;

function signIn(base: string): Promise<Answer> {
  const n = ++sent;
  const body = new URLSearchParams({ username: `nobody-${n}`, password: "not a real password" }).toString();
  return new Promise((resolve, reject) => {
    const req = request(
      base + "/signin",
      {
        method: "POST",
        localAddress: `127.1.${(n >> 8) & 255}.${n & 255}`,
        headers: { "Content-Type": "application/x-www-form-urlencoded", "Content-Length": Buffer.byteLength(body), Origin: base },
      },
      (res) => {
        let text = "";
        res.setEncoding("utf8");
        res.on("data", (d) => (text += d));
        res.on("end", () => resolve({ status: res.statusCode ?? 0, retryAfter: res.headers["retry-after"], text }));
      },
    );
    req.on("error", reject);
    req.end(body);
  });
}

const burst = (base: string, n: number) => Promise.all(Array.from({ length: n }, () => signIn(base)));

test("a sign-in beyond four password checks at once gets the busy page", async ({ page, foreman }) => {
  await createAdmin(page);
  await signOut(page);
  await page.goto("/signin");

  const results = await burst(foreman.url, 24);
  const refused = results.filter((r) => r.status === 503);
  expect(refused.length, `statuses: ${results.map((r) => r.status).join(" ")}`).toBeGreaterThan(0);
  for (const r of refused) {
    expect(r.retryAfter).toBe("1");
    expect(r.text).toContain(busy);
  }
  // Every other attempt had its password checked and refused as wrong; none was refused by a limit.
  for (const r of results.filter((r) => r.status !== 503)) expect(r.status).toBe(401);

  // The same refusal in the browser, as a page a person reads: bursts keep every check busy while the
  // browser signs in. A sign-in that got through is undone and tried again.
  let flooding = true;
  const flood = (async () => {
    while (flooding) await burst(foreman.url, 8);
  })();
  try {
    await expect(async () => {
      await page.context().clearCookies();
      await page.goto("/signin");
      await page.getByLabel("Username").fill("admin");
      await page.getByLabel("Password").fill(adminPassword);
      await page.getByRole("button", { name: "Sign in" }).click();
      await expect(page.getByText(busy).first()).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 20_000 });
  } finally {
    flooding = false;
    await flood;
  }
  await expect(page).toHaveURL(/\/signin/);
  await checkPage(page);

  // Once the burst is over, the same password signs in.
  await page.goto("/signin");
  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Password").fill(adminPassword);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL("/");
});
