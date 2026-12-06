import { test, expect, checkPage, createAdmin, seedWorld, image21, stateBadge, live, creates, type Foreman, type FakeGame } from "./foreman.js";
import type { Page } from "@playwright/test";

// SPEC 4.4: Foreman refuses to create a game, and says what to change, when
// the game network cannot keep the game away from what it must not reach. The
// fake Docker host seeds a container for Foreman on "foreman-games" at
// 10.250.0.2/24 (internal/fakegame), so Foreman checks the network as it does
// in a real install. A refusal never stops Foreman serving pages (7.1).

async function setUp(page: Page, f: Foreman, g: FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
}

// Starts, then checks the refusal says what is wrong and that no game was made.
async function expectRefused(page: Page, g: FakeGame, said: string) {
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator(".message").filter({ hasText: said })).toBeVisible(live);
  await expect(stateBadge(page)).toHaveText("Stopped");
  expect(await creates(g)).toBe(0);
  // The page still serves after the refusal.
  await page.reload();
  await expect(stateBadge(page)).toHaveText("Stopped");
}

test.describe("a game network Foreman is not on", () => {
  test.use({ fakeGameOn: true, foremanEnv: { FOREMAN_GAME_NETWORK: "elsewhere" } });

  test("refuses the start and says to connect Foreman or name another network", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await expectRefused(
      page,
      fakeGame!,
      'FOREMAN_GAME_NETWORK names the "elsewhere" network, but the Foreman container is not on it, so Foreman could not reach the game. Connect Foreman to that network, or name one it is on.',
    );
    await checkPage(page);
  });
});

for (const name of ["host", "none"]) {
  test.describe(`a game network named ${name}`, () => {
    test.use({ fakeGameOn: true, foremanEnv: { FOREMAN_GAME_NETWORK: name } });

    // SPEC 4.4 refuses these names when a game is created; the refusal never stops Foreman starting (7.1).
    test("serves pages and refuses the start", async ({ page, foreman, fakeGame }) => {
      await setUp(page, foreman, fakeGame!);
      await expectRefused(
        page,
        fakeGame!,
        `FOREMAN_GAME_NETWORK names the "${name}" network, which a game cannot use: the game needs its own place on a Docker network it shares with Foreman. Name a network Foreman is on that the Docker socket proxy is not on.`,
      );
    });
  });
}

test.describe("a game network inside FOREMAN_TRUSTED_PROXIES", () => {
  // The fake's game network is 10.250.0.0/24; this range holds it.
  test.use({ fakeGameOn: true, foremanEnv: { FOREMAN_TRUSTED_PROXIES: "10.250.0.0/16" } });

  test("refuses the start, because a game could pose as the sign-in proxy", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await expectRefused(
      page,
      fakeGame!,
      'The game network "foreman-games" (10.250.0.0/24) overlaps FOREMAN_TRUSTED_PROXIES (10.250.0.0/16), so a game could pose as the proxy that signs users in.',
    );
  });
});
