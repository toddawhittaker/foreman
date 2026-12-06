import { test, expect, checkPage } from "./foreman.js";

// SPEC 12.6, 4.4: trusted sign-in headers from a peer inside a game network's
// address range never sign anyone in, even from a trusted proxy's address: a
// game with NET_RAW can take any free address on its network. The browser
// always connects from 127.0.0.1, so the fake puts Foreman's own address on the
// game network at 127.0.0.2/8; the browser is then inside that range, and also
// inside FOREMAN_TRUSTED_PROXIES. headers.spec.ts is the same set-up with the
// browser outside the range, where the same headers sign alice in.
test.use({
  fakeGameOn: true,
  fakeGameSelfAddress: "127.0.0.2/8",
  foremanEnv: {
    FOREMAN_AUTH_METHODS: "headers",
    FOREMAN_AUTH_USER_HEADER: "X-Test-User",
    FOREMAN_AUTH_GROUPS_HEADER: "X-Test-Groups",
    FOREMAN_AUTH_REQUIRED_GROUP: "factorio",
    FOREMAN_TRUSTED_PROXIES: "127.0.0.1/32",
  },
});

const refusedLine = "refused trusted-header sign-in from a game network's address range";

test("headers from a peer in the game network's range are refused", async ({ page, foreman }) => {
  await page.setExtraHTTPHeaders({ "X-Test-User": "alice", "X-Test-Groups": "staff, factorio" });
  // Until Foreman has read the game network's range it refuses every header for
  // another reason, so ask until the refusal is the range's own.
  await expect
    .poll(async () => {
      expect((await page.request.get("/")).status()).toBe(403);
      return foreman.logs();
    }, { timeout: 20_000 })
    .toContain(refusedLine);
  expect(foreman.logs()).toMatch(/"range":"127\.0\.0\.0\/8"/);

  const home = await page.goto("/");
  expect(home?.status()).toBe(403);
  await expect(page.getByText("Signed in as")).toHaveCount(0);
  // Header values are never logged (SPEC 14).
  expect(foreman.logs()).not.toContain("alice");
  await checkPage(page);
});
