import { test, expect, checkPage, createAdmin, seedWorld, image21, stateBadge, live, type FakePortal } from "./foreman.js";

// SPEC 10.2 and 10.7 with the release sources answering: the world page's
// notice of a newer release, "No image yet" for a release Docker Hub has no
// image of, and the update page's version picker filled from Docker Hub.
// Foreman's releases client is unchanged: it reaches the fake portal's
// factorio.com and hub.docker.com through HTTPS_PROXY (SPEC 14.10).

test.use({ fakeGameOn: true, fakePortalOn: true });

// The release hosts the fake portal answered, in order.
const releaseHostsAsked = async (portal: FakePortal) =>
  (await portal.state()).requests.map((r) => r.host).filter((h) => h === "factorio.com" || h === "hub.docker.com");

const notice = (page: import("@playwright/test").Page) => page.locator("#release-notice");

async function setUp(
  page: import("@playwright/test").Page,
  f: import("./foreman.js").Foreman,
  g: import("./foreman.js").FakeGame,
  portal: FakePortal,
  latest: { stable: string; experimental: string },
  tags: string[],
) {
  await portal.setLatestReleases(latest);
  await portal.setDockerTags(tags);
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
}

test("a newer release with an image is offered, and the update page's picker is filled and chosen", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  const latest = { stable: "2.1.25", experimental: "2.1.26" };
  const tags = ["2.1.26", "2.1.25", "2.1.24", "2.1.23", "2.0.77", "1.1.110"];
  await setUp(page, foreman, fakeGame!, fakePortal!, latest, tags);
  // Nothing is asked at startup or by other pages, only by a page that shows the notice.
  expect(await releaseHostsAsked(fakePortal!)).toEqual([]);

  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("A newer Factorio release is out: stable 2.1.25, experimental 2.1.26. This world uses 2.1.24.", live);
  await expect(notice(page).getByRole("link", { name: /Read what changed on the Factorio wiki/ })).toHaveAttribute(
    "href",
    "https://wiki.factorio.com/Version_history/2.1.0",
  );
  await expect(page.locator("#release-no-image")).toHaveCount(0);
  const asked = await releaseHostsAsked(fakePortal!);
  expect(asked).toContain("factorio.com");
  expect(asked).toContain("hub.docker.com");
  await checkPage(page);

  await notice(page).getByRole("link", { name: "Update" }).click();
  await expect(page).toHaveURL("/worlds/base/update?game_version=2.1.25");
  const select = page.locator("#update-version-select");
  // Only releases newer than the world's are offered (10.3), each named as Docker Hub lists it.
  await expect(select.locator("option:not([disabled])")).toHaveCount(3);
  const values = await select.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
  expect(values).toEqual(["", "2.1.26", "2.1.25"]);
  await expect(select.locator("[data-unreachable]")).toHaveCount(0);
  // The target is chosen in the list as well as in the typed box.
  await expect(select).toHaveValue("2.1.25");
  await expect(page.getByLabel("Or type a version")).toHaveValue("2.1.25");
  await checkPage(page);
});

test("a newer release with no image yet says so and offers no Update", { tag: "@looks" }, async ({ page, foreman, fakeGame, fakePortal }) => {
  const latest = { stable: "2.1.26", experimental: "" };
  const tags = ["2.1.25", "2.1.24", "2.0.77"];
  await setUp(page, foreman, fakeGame!, fakePortal!, latest, tags);

  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("A newer Factorio release is out: stable 2.1.26. This world uses 2.1.24.", live);
  await expect(page.locator("#release-no-image")).toHaveText(
    "No image yet. Docker Hub has no image for this release, so it cannot be used until one is published.",
  );
  await expect(notice(page).getByRole("link", { name: "Update" })).toHaveCount(0);
  await expect(notice(page).getByRole("link", { name: /Read what changed/ })).toHaveAttribute("href", "https://wiki.factorio.com/Version_history/2.1.0");
  await checkPage(page);

  // The release with no image cannot be chosen: the picker offers only what Docker Hub has.
  await page.goto("/worlds/base/update");
  const select = page.locator("#update-version-select");
  await expect(select.locator("option:not([disabled])")).toHaveCount(2);
  await expect(select.locator('option[value="2.1.26"]')).toHaveCount(0);
  await expect(select.locator('option[value="2.1.25"]')).toHaveCount(1);
});

test("a world on the newest release says so", async ({ page, foreman, fakeGame, fakePortal }) => {
  const latest = { stable: "2.1.24", experimental: "2.1.24" };
  const tags = ["2.1.24", "2.0.77"];
  await setUp(page, foreman, fakeGame!, fakePortal!, latest, tags);
  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("This world is on the newest Factorio release Foreman knows of.", live);
  await expect(notice(page).getByRole("link")).toHaveCount(0);
});
