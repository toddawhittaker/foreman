import { test, expect, checkPage, createAdmin, seedWorld, image21, tabTo } from "./foreman.js";
import { openNewMap, newMapPath, planetPictures } from "./newmap.js";
import { typeBadSeed } from "./newmaperror.js";
import type { Page, Request } from "@playwright/test";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// SPEC 5.6, DESIGN 8.8: the map preview, on step 3 of the guided Generate, draws by itself, for the planet
// being viewed, from the current unsaved settings; the newest request wins;
// the large view opens in the page.
test.use({ fakeGameOn: true });

type Hooks = { call: (p: string, b: Record<string, unknown>) => Promise<void>; state: () => Promise<{ calls: string[] }> };

async function setUp(page: Page, foreman: Parameters<typeof seedWorld>[0], fakeGame: Hooks) {
  await createAdmin(page);
  seedWorld(foreman);
  await fakeGame.call("/image", { ref: image21, on: true });
}

const section = (page: Page) => page.getByRole("region", { name: "Map preview" });

// The automatic requests the page sends, as they go out.
function autoRequests(page: Page) {
  const sent: Request[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/generate/preview") && field(r, "auto") === "1") sent.push(r);
  });
  return sent;
}
const field = (r: Request, name: string) => new URLSearchParams(r.postData() ?? "").get(name) ?? undefined;

// Preview containers made so far: each run creates one.
async function runs(fakeGame: Hooks) {
  return (await fakeGame.state()).calls.filter((c) => c.includes("/containers/create")).length;
}

// Measures the elements on every animation frame from now until the returned function is awaited. That
// waits for the requests the action sent and the animations it started to end, then runs 1.5 s of the
// page's faked clock, so a move a timer would cause still shows without the test waiting for it. The
// returned function gives the most any element moved, in px. The page's clock must be installed.
async function watch(page: Page, ids: string[]) {
  const pending = new Set<Request>();
  let idle: (() => void) | undefined;
  const add = (r: Request) => void pending.add(r);
  const drop = (r: Request) => {
    pending.delete(r);
    if (pending.size === 0) idle?.();
  };
  page.on("request", add);
  page.on("requestfinished", drop);
  page.on("requestfailed", drop);
  await page.evaluate((ids) => {
    const w = window as unknown as { most: number; frame: number; every: number; measure: () => void };
    const at = () => ids.map((id) => { const r = document.querySelector(id)!.getBoundingClientRect(); return [r.left, r.top, r.right, r.bottom]; });
    const base = at();
    w.most = 0;
    w.every = 0;
    w.measure = () => at().forEach((b, i) => b.forEach((v, j) => { w.most = Math.max(w.most, Math.abs(v - base[i][j])); }));
    let last = -Infinity;
    const tick = () => {
      // While the faked clock runs ahead, a frame comes every 16 ms of its time; measuring each costs real time.
      if (performance.now() - last >= w.every) {
        last = performance.now();
        w.measure();
      }
      w.frame = requestAnimationFrame(tick);
    };
    w.frame = requestAnimationFrame(tick);
  }, ids);
  // Waits for the requests in flight and for the finite animations to end.
  const settle = async () => {
    // Two frames first, so a request the action started has been seen here.
    await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
    if (pending.size > 0) {
      // Its own limit, so a request that never ends says so, not as the test's overall timeout.
      let timer: ReturnType<typeof setTimeout> | undefined;
      const stuck = new Promise<never>((_, fail) => {
        timer = setTimeout(() => fail(new Error(`${pending.size} request(s) still in flight after 15 s: ${[...pending].map((r) => r.url()).join(", ")}`)), 15_000);
      });
      try {
        await Promise.race([new Promise<void>((done) => { idle = done; }), stuck]);
      } finally {
        clearTimeout(timer);
        idle = undefined;
      }
    }
    await page.evaluate(() => Promise.all(document.getAnimations()
      .filter((a) => a.effect?.getComputedTiming().endTime !== Infinity)
      .map((a) => a.finished.catch(() => undefined))));
  };
  return async () => {
    await settle();
    await page.evaluate(() => { (window as unknown as { every: number }).every = 100; });
    await page.clock.runFor(1_500);
    // The jump may have started requests and animations (a timer's work), which must end before measuring.
    await settle();
    page.off("request", add);
    page.off("requestfinished", drop);
    page.off("requestfailed", drop);
    return page.evaluate(() => {
      const w = window as unknown as { most: number; frame: number; measure: () => void };
      w.measure();
      cancelAnimationFrame(w.frame);
      return w.most;
    });
  };
}

// The real-game button, its info icon and the one-planet and zip download links are four separate boxes, none
// across another; the zip link is below the rest, the icon level with the button, and the rows end inside the
// pictures' box (DESIGN 8.8).
async function expectApart(page: Page) {
  await checkPage(page);
  const at = async (sel: string) => (await page.locator(sel).first().boundingBox())!;
  const [one, draw, info, zip] = await Promise.all([at("#preview li a.download"), at("#preview-chart-button"), at("#preview-chart-offer button.tip"), at("#preview a.download[data-planets]")]);
  const boxes = [one, draw, info, zip];
  boxes.forEach((a, i) => boxes.slice(i + 1).forEach((b, j) => {
    const overlaps = a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
    expect(overlaps, `boxes ${i} ${JSON.stringify(a)} and ${i + j + 1} ${JSON.stringify(b)} overlap`).toBe(false);
  }));
  expect(zip.y).toBeGreaterThanOrEqual(Math.max(one.y + one.height, draw.y + draw.height, info.y + info.height));
  expect(Math.abs(info.y + info.height / 2 - (draw.y + draw.height / 2))).toBeLessThan(draw.height / 2 + 1);
  const pic = (await page.locator("#preview .pictures").boundingBox())!;
  expect(draw.y + draw.height, "the rows end inside the pictures' box").toBeLessThanOrEqual(pic.y + pic.height + 1);
}

test.describe("with script", () => {
  test.beforeEach(async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
  });

  test("draws Nauvis on load, keeps the seed it used, and names that seed beside the heading", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await expect(planetPictures(page)).toHaveAccessibleName(/^Map preview of Nauvis, seed \d+\. The pin is where players start\.$/);
    const seed = await page.locator("#generate-seed").inputValue();
    expect(seed).toMatch(/^\d+$/);
    // The seed shares the heading's line, so the picture sits close to the controls.
    const seedLine = section(page).getByText(`Seed ${seed}`, { exact: true });
    await expect(seedLine).toBeVisible();
    const heading = (await section(page).getByRole("heading", { name: "Map preview" }).boundingBox())!;
    const said = (await seedLine.boundingBox())!;
    expect(Math.abs(said.y + said.height / 2 - (heading.y + heading.height / 2))).toBeLessThan(4);
    await expect(section(page)).not.toContainText("Drawn from the current settings");
    await expect(section(page)).not.toContainText("The pin marks");
    // The pin is drawn over the picture and hidden from screen readers.
    await expect(section(page).locator("svg.pin")).toHaveAttribute("aria-hidden", "true");
    // No planet picker repeats the settings' planet rows; the choice is one planet or all (SPEC 5.6).
    await expect(page.getByLabel("Planet", { exact: true })).toHaveCount(0);
    await expect(section(page).getByRole("radio", { name: "One planet" })).toBeChecked();
    await expect(section(page).getByRole("radio", { name: "All planets" })).not.toBeChecked();
    await expect(section(page).getByRole("group", { name: "Preview shows" })).toBeVisible();
    const link = section(page).getByRole("link", { name: /Map preview of Nauvis, seed \d+\. The pin is where players start\. \(opens the large view\)/ });
    await expect(link).toBeVisible();
    // The preview's draw on load says nothing and moves no focus; step 3 itself may say its form is ready (SPEC 17.19).
    await expect(page.locator("#announcer")).toHaveText(/^(Map settings ready\.)?$/);
    await checkPage(page);
  });

  test("typing a seed sends one request after the pause, and older replies are dropped", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const sent = autoRequests(page);
    const seed = page.locator("#generate-seed");
    await seed.fill("");
    await seed.pressSequentially("424242", { delay: 60 });
    await expect(planetPictures(page)).toHaveAccessibleName("Map preview of Nauvis, seed 424242. The pin is where players start.");
    await expect(page.locator("#announcer")).toHaveText("Map preview ready.");
    // The first request goes out after the pause, and only once.
    await page.waitForTimeout(1200);
    expect(sent.map((r) => field(r, "seed"))).toEqual(["424242"]);
    // The planet open in the settings, the first by default, is the one drawn.
    expect(field(sent[0], "planet")).toBe("nauvis");
    await expect(seed).toBeFocused();
  });

  // Holds the next automatic preview sent with a blank seed until release is called.
  async function holdBlankSeedPreview(page: Page) {
    let release = () => {};
    const gate = new Promise<void>((r) => { release = r; });
    let held = () => {};
    const arrived = new Promise<void>((r) => { held = r; });
    let first = true;
    await page.route("**/generate/preview", async (route) => {
      if (!first || field(route.request(), "seed") !== "") return route.continue();
      first = false;
      held();
      await gate;
      await route.continue();
    });
    return { arrived, release };
  }

  // Step 3 shows the seed the world was made with, so a blank box is made by the test, as a person clears it.
  async function clearSeedHoldingPreview(page: Page) {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const hold = await holdBlankSeedPreview(page);
    const seed = page.locator("#generate-seed");
    await seed.fill("");
    await hold.arrived;
    await seed.focus();
    hold.release();
    await expect(page.locator("#announcer")).toHaveText("Map preview ready.");
    return seed;
  }

  test("a seed box with focus is not written when the preview returns, so typing is not appended to", { tag: "@looks" }, async ({ page }) => {
    const seed = await clearSeedHoldingPreview(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await page.keyboard.type("777");
    await expect(seed).toHaveValue("777");
    // Leaving a box the person filled never writes the previewed seed over it.
    await page.locator("#generate-preset").focus();
    await expect(seed).toHaveValue("777");
  });

  test("an empty seed box that had focus gets the previewed seed when it loses focus", { tag: "@looks" }, async ({ page }) => {
    const seed = await clearSeedHoldingPreview(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await expect(seed).toHaveValue("");
    await page.locator("#generate-preset").focus();
    await expect(seed).toHaveValue(/^\d+$/);
    await expect(planetPictures(page)).toHaveAccessibleName(new RegExp(`seed ${await seed.inputValue()}\\.`));
  });

  test("a change mid-run drops the running request; the newest one wins", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await fakeGame!.call("/preview-mode", { mode: "slow" });
    const failed: string[] = [];
    page.on("requestfailed", (r) => { if (r.url().endsWith("/generate/preview")) failed.push(field(r, "seed") ?? ""); });
    const seed = page.locator("#generate-seed");
    const first = page.waitForRequest((r) => r.url().endsWith("/generate/preview") && field(r, "seed") === "111");
    await seed.fill("111");
    await first;
    // The first run is under way (the slow game takes half a second); change again.
    await expect(page.locator("#preview-status .working")).toBeVisible();
    await seed.fill("222");
    await expect(planetPictures(page)).toHaveAccessibleName("Map preview of Nauvis, seed 222. The pin is where players start.");
    expect(failed).toEqual(["111"]);
    // The dropped run never shows, even if it ends later.
    await page.waitForTimeout(800);
    await expect(planetPictures(page)).toHaveAccessibleName("Map preview of Nauvis, seed 222. The pin is where players start.");
    await expect(page.locator("#preview-status .working")).toBeHidden();
  });

  // DESIGN 8.8: a redraw shows the app's working bar and its words on the drawing line, and only while it
  // runs; the line keeps its height, idle or not, so nothing under it moves (DESIGN 7.6).
  test("a redraw shows the moving bar beside its words until the picture lands", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const line = page.locator("#preview-status");
    const bar = line.locator(".working__bar");
    await expect(bar).toBeHidden();
    const held = (await line.boundingBox())!.height;
    await fakeGame!.call("/preview-mode", { mode: "slow" });
    await page.locator("#generate-seed").fill("333");
    await expect(line.locator(".working")).toBeVisible();
    await expect(bar).toBeVisible();
    await expect(bar).toHaveAttribute("aria-hidden", "true");
    expect((await line.boundingBox())!.height).toBeCloseTo(held, 0);
    await line.scrollIntoViewIfNeeded();
    await page.screenshot({ path: `../screenshots/preview-drawing-bar-${test.info().project.name}.png` });
    await expect(planetPictures(page)).toHaveAccessibleName(/seed 333\./);
    await expect(line.locator(".working")).toBeHidden();
    expect((await line.boundingBox())!.height).toBeCloseTo(held, 0);
    // All planets draws by the same path, with the same bar.
    await section(page).locator("label.tab", { hasText: "All planets" }).click();
    await expect(bar).toBeVisible();
    await expect(planetPictures(page).nth(1)).toBeVisible();
    await expect(bar).toBeHidden();
  });

  // The working bar stands still under reduced motion, as everywhere (DESIGN 7.6).
  test("with reduced motion a redraw shows its words and a still bar", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await fakeGame!.call("/preview-mode", { mode: "slow" });
    await page.locator("#generate-seed").fill("444");
    await expect(page.locator("#preview-status .working")).toBeVisible();
    expect(await page.locator("#preview-status .working__bar").evaluate((b) => getComputedStyle(b, "::before").animationName)).toBe("none");
    await expect(planetPictures(page)).toHaveAccessibleName(/seed 444\./);
  });

  test("a setting change in any part of step 3's form redraws", async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const sent = autoRequests(page);
    await page.locator("#mg-nauvis-iron-ore-size").evaluate((s) => {
      (s as HTMLSelectElement).value = "200";
      s.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await expect.poll(() => sent.length).toBe(1);
  });

  test("opening a planet's settings draws only that planet, and going back reuses the stored picture", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const sent = autoRequests(page);
    const before = await runs(fakeGame!);
    const summary = page.locator("#mg-resources-vulcanus summary");
    await summary.click();
    await expect(planetPictures(page)).toHaveAccessibleName(/^Map preview of Vulcanus, seed \d+\. The pin is where players start\.$/);
    await expect(planetPictures(page)).toHaveCount(1);
    expect(sent.map((r) => field(r, "planet"))).toEqual(["vulcanus"]);
    // An automatic request never moves focus.
    await expect(summary).toBeFocused();
    await expect(page.locator("#announcer")).toHaveText("Map preview ready.");
    expect(await runs(fakeGame!)).toBe(before + 1);

    await page.locator("#mg-resources-nauvis summary").click();
    await expect(planetPictures(page)).toHaveAccessibleName(/^Map preview of Nauvis, seed \d+\. The pin is where players start\.$/);
    expect(await runs(fakeGame!)).toBe(before + 1);
  });

  // SPEC 5.6, DESIGN 8.8: one large map of the planet being edited, or every
  // planet as thumbnails, one click each way; the choice holds as settings change.
  test("All planets draws every planet small, and One planet goes back to the open planet", { tag: "@looks" }, async ({ page, fakeGame }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const sent = autoRequests(page);
    const one = section(page).getByRole("radio", { name: "One planet" });
    const all = section(page).getByRole("radio", { name: "All planets" });
    const tab = (name: string) => section(page).locator("label.tab", { hasText: name });
    // One click: every planet, only the four not drawn yet are run.
    await tab("All planets").click();
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(all).toBeChecked();
    await expect(all).toBeFocused();
    expect(sent.map((r) => [field(r, "preview_view"), field(r, "planet")])).toEqual([["all", undefined]]);
    const thumb = (await planetPictures(page).first().boundingBox())!;
    // Opening another planet's settings draws nothing more while all are shown.
    const runsAll = await runs(fakeGame!);
    await page.locator("#mg-resources-gleba summary").click();
    await page.waitForTimeout(1000);
    expect(sent).toHaveLength(1);
    // One click back: that planet, large, from the stored pictures.
    await tab("One planet").click();
    await expect(planetPictures(page)).toHaveCount(1);
    await expect(planetPictures(page)).toHaveAccessibleName(/^Map preview of Gleba/);
    await expect(one).toBeChecked();
    expect(await runs(fakeGame!)).toBe(runsAll);
    const large = (await planetPictures(page).boundingBox())!;
    if ((page.viewportSize()?.width ?? 1280) > 600) expect(large.width).toBeGreaterThan(thumb.width * 1.5);
    await checkPage(page);

    // A change of settings with all shown redraws all of them.
    await tab("All planets").click();
    await expect(planetPictures(page)).toHaveCount(5);
    await page.locator("#generate-seed").fill("31337");
    await expect(planetPictures(page).first()).toHaveAccessibleName(/seed 31337/);
    await expect(planetPictures(page)).toHaveCount(5);
    expect(field(sent[sent.length - 1], "preview_view")).toBe("all");
  });

  // SPEC 5.6: after Preview map draws every planet there is a way back to one.
  test("after Preview map, One planet goes back to the planet being edited", async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(section(page).getByRole("radio", { name: "All planets" })).toBeChecked();
    await section(page).locator("label.tab", { hasText: "One planet" }).click();
    await expect(planetPictures(page)).toHaveCount(1);
    await expect(planetPictures(page)).toHaveAccessibleName(/^Map preview of Nauvis/);
  });

  // SPEC 5.6, DESIGN 8.8: the newest request wins. A Preview map still on its
  // way when a newer draw is asked for changes nothing once it arrives: not the
  // pictures, nor the seed the amount labels and territories are counted for.
  test("a Preview map reply that arrives after a newer draw's is dropped", async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const seed = await page.locator("#generate-seed").inputValue();
    let release = () => {};
    const gate = new Promise<void>((r) => { release = r; });
    let held = () => {};
    const arrived = new Promise<void>((r) => { held = r; });
    let answered: Promise<void> = Promise.resolve();
    await page.route("**/generate/preview", async (route) => {
      if (field(route.request(), "auto") === "1") return route.continue();
      held();
      // The older reply is marked, and names another seed, so any part of it that lands shows.
      answered = gate.then(async () => {
        const res = await route.fetch();
        const body = (await res.text())
          .replace('<div id="preview" class="preview"', '<div id="preview" class="preview" data-older="yes"')
          .replace(/(<input id="generate-seed"[^>]*value=")[^"]*/, "$14242");
        await route.fulfill({ response: res, body });
      }).catch(() => {});
      await answered;
    });
    await page.getByRole("button", { name: "Preview map" }).click();
    await arrived;
    // A newer, automatic draw: every planet, as the view now asks.
    await section(page).locator("label.tab", { hasText: "All planets" }).click();
    await expect(planetPictures(page)).toHaveCount(5);
    release();
    await answered;
    await expect(page.getByRole("button", { name: "Preview map" })).not.toHaveAttribute("aria-disabled", "true");
    await expect(page.locator("#preview")).not.toHaveAttribute("data-older", "yes");
    await expect(page.locator("#generate-seed")).toHaveValue(seed);
    await expect(section(page)).toContainText(`Seed ${seed}`);
    await expect(planetPictures(page)).toHaveCount(5);
  });

  // DESIGN 8.8: a Preview map that lands while the large view is open shows
  // its own picture and download there, not the older section's.
  test("a Preview map reply that lands under the open large view shows there", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    let release = () => {};
    const gate = new Promise<void>((r) => { release = r; });
    let held = () => {};
    const arrived = new Promise<void>((r) => { held = r; });
    await page.route("**/generate/preview", async (route) => {
      if (field(route.request(), "auto") === "1") return route.continue();
      held();
      await gate;
      await route.continue().catch(() => {});
    });
    // A new seed, so the reply's pictures are another map's; pressed within the pause.
    await page.locator("#generate-seed").fill("1234");
    await page.getByRole("button", { name: "Preview map" }).click();
    await arrived;
    await section(page).getByRole("link", { name: /opens the large view/ }).first().click();
    const dialog = page.locator("#large-view");
    await expect(dialog).toBeVisible();
    release();
    await expect(planetPictures(page)).toHaveCount(5);
    await expect(page.getByRole("button", { name: "Preview map" })).not.toHaveAttribute("aria-disabled", "true");
    const fresh = await page.evaluate(() => {
      const link = document.querySelector<HTMLAnchorElement>('#preview a.picture[data-planet="nauvis"]')!;
      const download = link.closest("li")!.querySelector<HTMLAnchorElement>("a.download")!;
      return { img: link.querySelector("img")!.src, download: new URL(download.href).pathname };
    });
    await expect.poll(() => page.locator("#large-img").evaluate((i: HTMLImageElement) => i.src)).toBe(fresh.img);
    await expect.poll(() => page.locator("#large-download").evaluate((a: HTMLAnchorElement) => new URL(a.href).pathname)).toBe(fresh.download);
    await expect(dialog).toBeVisible();
  });

  test("a world with one planet offers no choice", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page, { step1: (p) => p.getByLabel("Space Age is on").uncheck() });
    await expect(page.locator("#mg-resources-vulcanus")).toHaveCount(0);
    await expect(planetPictures(page)).toHaveCount(1);
    await expect(section(page).getByRole("radio")).toHaveCount(0);
  });

  // SPEC 5.6, DESIGN 8.7, 8.8: the preview's size is a slider on a wide panel
  // and a select on a phone; steps of one change send one request after the
  // pause; the picture is drawn at the size; and the size survives a form
  // that comes back with an error.
  test("the preview size redraws once after the pause and is kept over an error", { tag: "@looks" }, async ({ page }) => {
    // From 68.75rem the preview is a narrow column beside the settings, and
    // a narrow column has the select (DESIGN 8.6, 8.7); below it the preview
    // spans the panel, which is the wide panel this test means.
    if ((page.viewportSize()?.width ?? 1280) > 600) await page.setViewportSize({ width: 1024, height: 768 });
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const select = page.locator("#generate-preview-size");
    const img = planetPictures(page);
    await expect(select).toHaveValue("1280");
    await expect(select.locator("option")).toHaveCount(17);
    await expect(select.locator("option").first()).toHaveText("1024 × 1024 tiles");
    await expect(select.locator("option:checked")).toHaveText("1280 × 1280 tiles (default)");
    await expect(select.locator("option").last()).toHaveText("3072 × 3072 tiles");
    await expect(page.locator("#generate-preview-size-hint")).toHaveText("How much of the map, around its center, the preview shows. The pin is where players start.");
    await expect(img).toHaveAttribute("width", "1280");
    await img.scrollIntoViewIfNeeded(); // a picture below the fold is not loaded yet
    await expect.poll(() => img.evaluate((i) => (i as HTMLImageElement).naturalWidth)).toBe(1280);

    const sent = autoRequests(page);
    if ((page.viewportSize()?.width ?? 1280) > 600) {
      const slider = page.locator("#generate-preview-size-range");
      await expect(slider).toBeVisible();
      await expect(select).toBeHidden();
      await expect(slider).toHaveAccessibleName("Preview size");
      await expect(page.locator("#generate-preview-size-value")).toHaveText("1280 × 1280 tiles (default)");
      await slider.focus();
      // Three steps in a row are one request, not three.
      await page.keyboard.press("ArrowRight");
      await page.keyboard.press("ArrowRight");
      await page.keyboard.press("ArrowRight");
      await expect(select).toHaveValue("1664");
      await expect(page.locator("#generate-preview-size-value")).toHaveText("1664 × 1664 tiles");
    } else {
      await expect(select).toBeVisible();
      await expect(page.locator("#generate-preview-size-range")).toBeHidden();
      await select.selectOption("1664");
    }
    await expect(img).toHaveAttribute("width", "1664");
    await img.scrollIntoViewIfNeeded(); // a picture below the fold is not loaded yet
    await expect.poll(() => img.evaluate((i) => (i as HTMLImageElement).naturalWidth)).toBe(1664);
    await expect(page.locator("#announcer")).toHaveText("Map preview ready.");
    await page.waitForTimeout(1200);
    expect(sent.map((r) => field(r, "preview_size"))).toEqual(["1664"]);

    // The largest size, the territory cap, draws too (SPEC 5.6).
    await select.selectOption("3072", { force: true });
    await expect(img).toHaveAttribute("width", "3072");
    await img.scrollIntoViewIfNeeded(); // a picture below the fold is not loaded yet
    await expect.poll(() => img.evaluate((i) => (i as HTMLImageElement).naturalWidth)).toBe(3072);

    // With a seed that is no number the form comes back with its error, the size kept.
    await typeBadSeed(page);
    await page.locator("#generate-seed").press("Enter");
    await expect(page.locator("#error-summary")).toBeFocused();
    await expect(page.locator("#generate-preview-size")).toHaveValue("3072");
  });

  // DESIGN 8.8: in All planets, cards side by side share their heights, so
  // pictures, captions and download links line up, with territories off or on.
  test("All planets cards in a row line up, with territories off and on", { tag: "@looks" }, async ({ page }, info) => {
    test.skip(info.project.name.startsWith("phone"), "one card to a row on a phone");
    await page.setViewportSize({ width: 1920, height: 950 });
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    await page.locator("label.tab", { hasText: "All planets" }).click();
    await expect(planetPictures(page)).toHaveCount(5);
    const rows = () => page.evaluate(() => {
      const byRow = new Map<number, number[][]>();
      // The star map's card holds an SVG, not a planet's picture; it has its own spec.
      for (const li of document.querySelectorAll("#preview .pictures > li:not(.starmap-card)")) {
        const f = li.querySelector("figure")!.getBoundingClientRect();
        const i = li.querySelector("img")!.getBoundingClientRect();
        const c = li.querySelector("figcaption")!.getBoundingClientRect();
        const d = li.querySelector("a.download")!.getBoundingClientRect();
        const key = Math.round(f.top);
        byRow.set(key, [...(byRow.get(key) ?? []), [f.height, i.width, i.height, c.top, d.top, d.top - f.bottom]]);
      }
      return [...byRow.values()];
    });
    const check = async (when: string) => {
      for (const row of await rows()) {
        for (const card of row) card.forEach((v, j) => expect(Math.abs(v - row[0][j]), `${when}: measure ${j}`).toBeLessThanOrEqual(1));
      }
      // The gap from a card to its link is the same in every row: no band held under one row.
      const gaps = (await rows()).map((row) => row[0][5]);
      for (const g of gaps) expect(Math.abs(g - gaps[0]), `${when}: card-to-link gap`).toBeLessThanOrEqual(2);
    };
    await check("territories off");
    await section(page).getByLabel("Show demolisher territories").check();
    await expect(section(page).locator("#territory-result .territory-counts")).toHaveCount(1);
    await check("territories on");
    await section(page).locator(".pictures").screenshot({ path: `../screenshots/all-planets-territories-${info.project.name}.png` });
  });

  // DESIGN 8.8: the large view's header keeps one height on every planet of the map,
  // so paging with the arrow keys never moves the planet controls.
  for (const width of [1920, 390]) {
    test(`paging planets in the large view keeps the controls still at ${width} px`, { tag: "@looks" }, async ({ page }, info) => {
      await page.clock.install();
      await page.setViewportSize({ width, height: width > 600 ? 950 : 800 });
      await openNewMap(page);
      await expect(planetPictures(page)).toHaveCount(1);
      await section(page).getByRole("link", { name: /opens the large view/ }).click();
      const dialog = page.locator("#large-view");
      await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
      if (width > 600) {
        // DESIGN 8.7: a heading's rule is the only line above its first row.
        for (const id of ["#large-resources", "#large-terrain"]) {
          await expect(dialog.locator(`${id} > .mapgen-body > .autoplace`).first()).toHaveCSS("border-top-width", "0px");
        }
      }
      // With the amounts on, each planet is counted after its picture; the count is slowed so its line shows.
      await page.route(/\/generate\/preview\/resources/, async (r) => { await new Promise((ok) => setTimeout(ok, 400)); await r.continue(); });
      await dialog.locator("#large-amounts").check();
      if (width === 1920) {
        await expect(dialog.locator("#large-amounts-work .working")).toBeVisible();
        await page.screenshot({ path: `../screenshots/large-view-counting-1920-${info.project.name}.png`, clip: { x: 0, y: 0, width, height: 200 } });
      }
      await expect(dialog.locator("#large-status")).toHaveText("Resource amounts ready.");
      if (width === 1920) await page.screenshot({ path: `../screenshots/large-view-ready-1920-${info.project.name}.png`, clip: { x: 0, y: 0, width, height: 200 } });
      await dialog.locator("#large-frame").focus();
      const watched = ["#large-prev", "#large-next", "#large-amounts", "#large-frame"];
      const boxes = () => page.evaluate((ids) => ids.map((id) => { const r = document.querySelector(id)!.getBoundingClientRect(); return [r.left, r.top, r.right, r.bottom]; }), watched);
      const first = await boxes();
      for (const planet of ["Vulcanus", "Gleba", "Fulgora", "Aquilo", "Nauvis"]) {
        // The star map comes between Aquilo and Nauvis. Its view hides the planet's controls, so
        // the controls come back when Nauvis follows; there only where they settle is checked, below.
        const fromStar = planet === "Nauvis";
        if (fromStar) {
          await page.keyboard.press("ArrowRight");
          await expect(page.getByRole("dialog", { name: "Star map" })).toBeVisible();
        }
        const stillness = await watch(page, watched);
        await page.keyboard.press("ArrowRight");
        const moved = await stillness();
        if (!fromStar) expect(moved, planet).toBeLessThanOrEqual(0.5);
        if (planet === "Vulcanus" || planet === "Nauvis") {
          // Ticking and unticking either box moves nothing either, as counting or finding starts and ends.
          const boxesHere = planet === "Vulcanus" ? ["#large-amounts", "#large-territories"] : ["#large-amounts"];
          for (const id of boxesHere) {
            for (let i = 0; i < 4; i++) {
              const stillness = await watch(page, watched);
              await dialog.locator(id).click();
              expect(await stillness(), `${planet} ${id} toggle ${i}`).toBeLessThanOrEqual(0.5);
            }
          }
        }
        await expect(page.getByRole("dialog", { name: planet })).toBeVisible();
        await expect(dialog.getByRole("img", { name: new RegExp(`^Map preview of ${planet}`) })).toBeVisible();
        const now = await boxes();
        now.forEach((b, i) => b.forEach((v, j) => expect(Math.abs(v - first[i][j]), `${planet} ${watched[i]}`).toBeLessThanOrEqual(0.5)));
        if (width === 1920 && (planet === "Vulcanus" || planet === "Nauvis")) {
          await page.screenshot({ path: `../screenshots/large-view-${planet.toLowerCase()}-1920-${info.project.name}.png` });
        }
      }
    });
  }

  // DESIGN 8.8: nothing in the map's column scrolls while the map fits, and the
  // amounts list sits last in the settings column, out of the header.
  for (const [width, height] of [[2000, 1005], [1920, 950], [1440, 780]] as const) {
    test(`the large view's map column has no scroll bar at ${width}x${height}`, { tag: "@looks" }, async ({ page }, info) => {
      test.skip(info.project.name.startsWith("phone"), "a desktop layout");
      await page.setViewportSize({ width, height });
      await openNewMap(page);
      await expect(planetPictures(page)).toHaveCount(1);
      await section(page).getByRole("link", { name: /opens the large view/ }).click();
      const dialog = page.locator("#large-view");
      await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
      const gutter = () => dialog.locator("#large-frame").evaluate((f) => [(f as HTMLElement).offsetWidth - f.clientWidth, (f as HTMLElement).offsetHeight - f.clientHeight]);
      const bare = await gutter();
      await dialog.locator("#large-amounts").check();
      await expect(dialog.locator("#large-amounts-text summary")).toHaveText(/^Resource amounts as text/);
      // The labels never give the map box a scroll bar, so it keeps its width.
      expect(await gutter()).toEqual(bare);
      const scrolling = await dialog.locator(".large-view__stage").evaluate((stage) =>
        [stage, ...stage.querySelectorAll("*")].filter((e) => /auto|scroll/.test(getComputedStyle(e).overflowY) && e.scrollHeight > e.clientHeight + 1).map((e) => e.id || e.className));
      expect(scrolling).toEqual([]);
      // Neither the view nor the page behind it scrolls, so no scroll bar shows at the window's edge.
      const outer = await page.evaluate(() => [document.querySelector("#large-view")!, document.documentElement].map((e) => getComputedStyle(e).overflowY !== "hidden" && e.scrollHeight > e.clientHeight + 1));
      expect(outer).toEqual([false, false]);
      if (width === 1920) {
        await page.screenshot({ path: `../screenshots/large-view-header-1920-${info.project.name}.png`, clip: { x: 0, y: 0, width, height: 200 } });
        await dialog.locator("#large-settings").evaluate((p) => { p.scrollTop = p.scrollHeight; });
        await dialog.locator("#large-settings").screenshot({ path: `../screenshots/large-view-panel-bottom-1920-${info.project.name}.png` });
      }
    });
  }

  test("the large view works by keyboard alone at 320 px", { tag: "@looks" }, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    const link = section(page).getByRole("link", { name: /opens the large view/ });
    await tabTo(page, link);
    await page.keyboard.press("Enter");
    const dialog = page.locator("#large-view");
    await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
    await expect(dialog.getByRole("img", { name: /^Map preview of Nauvis/ })).toBeVisible();
    // Opened from the keyboard, focus is on the picture and the controls over it show.
    await expect(dialog.locator("#large-frame")).toBeFocused();
    await expect.poll(() => dialog.locator("#large-close").evaluate((b) => getComputedStyle(b).opacity)).toBe("1");
    await checkPage(page);

    // Next draws Vulcanus, which was not drawn yet, and shows it in place.
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("dialog", { name: "Vulcanus" })).toBeVisible();
    await expect(dialog.getByRole("img", { name: /^Map preview of Vulcanus/ })).toBeVisible();
    await page.keyboard.press("ArrowLeft");
    await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
    // Previous from Nauvis is the star map, the first step, and before it the last planet.
    await dialog.getByRole("button", { name: "Previous planet: Star map" }).press("Enter");
    await expect(page.getByRole("dialog", { name: "Star map" })).toBeVisible();
    await dialog.getByRole("button", { name: "Previous planet: Aquilo" }).press("Enter");
    await expect(page.getByRole("dialog", { name: "Aquilo" })).toBeVisible();
    await dialog.getByRole("button", { name: "Next planet: Star map" }).press("Enter");
    await expect(page.getByRole("dialog", { name: "Star map" })).toBeVisible();
    await dialog.getByRole("button", { name: "Next planet: Nauvis" }).press("Enter");
    await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
    // Its news is said before the zoom is, so the two do not cross.
    await expect(dialog.locator("#large-status")).toHaveText("Nauvis");

    // Zoom scales the picture with sharp pixels.
    const width = () => dialog.locator("#large-img").evaluate((i) => i.getBoundingClientRect().width);
    const fitted = await width();
    await page.keyboard.press("+");
    await expect(dialog.locator("#large-status")).toHaveText("Zoom 115%");
    expect(await width()).toBeCloseTo(fitted * 1.15, 0);
    await dialog.getByRole("button", { name: "Zoom in" }).press("Enter");
    await expect(dialog.locator("#large-status")).toHaveText("Zoom 132%");
    await page.keyboard.press("-");
    await expect(dialog.locator("#large-status")).toHaveText("Zoom 115%");
    expect(await dialog.locator("#large-img").evaluate((i) => getComputedStyle(i).imageRendering)).toBe("pixelated");
    // Nothing scrolls sideways on the page itself.
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);

    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(section(page).getByRole("link", { name: /Map preview of Nauvis/ })).toBeFocused();

    // Close by its button too, from Vulcanus: focus lands on the picture shown.
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog", { name: "Nauvis" })).toBeVisible();
    // Nauvis reopens at the zoom it was left at (DESIGN 8.8), where the arrows pan; 0 fits it so they step.
    await expect(dialog.locator("#large-frame")).toHaveAttribute("data-zoomed", "");
    await page.keyboard.press("0");
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("dialog", { name: "Vulcanus" })).toBeVisible();
    await expect(dialog.getByRole("img", { name: /^Map preview of Vulcanus/ })).toBeVisible();
    await page.getByRole("button", { name: "Close" }).press("Enter");
    await expect(section(page).getByRole("link", { name: /Map preview of Vulcanus/ })).toBeFocused();
  });

  test("downloads one planet as a PNG and every drawn planet as a zip", { tag: "@looks" }, async ({ page }) => {
    await openNewMap(page, { name: "Mega base" });
    await expect(planetPictures(page)).toHaveCount(1);
    const seed = await page.locator("#generate-seed").inputValue();
    await page.locator("#mg-resources-gleba summary").click();
    await expect(planetPictures(page)).toHaveAccessibleName(/Gleba/);

    const png = section(page).getByRole("link", { name: "Download Gleba (PNG)" });
    await expect(png).toHaveAttribute("download", "");
    const [one] = await Promise.all([page.waitForEvent("download"), png.click()]);
    expect(one.suggestedFilename()).toBe(`Mega_base-${seed}-gleba.png`);

    const [all] = await Promise.all([page.waitForEvent("download"), section(page).getByRole("link", { name: "Download all drawn planets (zip)" }).click()]);
    expect(all.suggestedFilename()).toBe(`Mega_base-${seed}.zip`);
    const zip = await page.request.get(await section(page).getByRole("link", { name: "Download all drawn planets (zip)" }).getAttribute("href") ?? "");
    const body = (await zip.body()).toString("latin1");
    // Both planets drawn so far are in it, each named as its own download.
    expect(body).toContain(`Mega_base-${seed}-nauvis.png`);
    expect(body).toContain(`Mega_base-${seed}-gleba.png`);
  });

  // DESIGN 8.8: under One planet's picture the download link, the real-game button and its info icon share a
  // line or wrap onto a second, and the zip link has its own below; none of them overlap, and the rows stay
  // inside the picture's box so the zip link is never laid over them, with the resource amounts on or off.
  for (const [name, size] of [["a wide window", { width: 1920, height: 1000 }], ["a short wide window", { width: 1800, height: 720 }], ["a narrow desktop", { width: 1100, height: 800 }], ["the project's window", null]] as const) {
    test(`the real-game button, its info and the download links never overlap in ${name}`, { tag: "@looks" }, async ({ page }) => {
      if (size) await page.setViewportSize(size);
      await openNewMap(page, { name: "Mega base" });
      await expect(planetPictures(page)).toHaveCount(1);
      await expect(page.locator("#preview-chart-button")).toBeVisible();
      await expectApart(page);
      await page.locator("#preview-amounts").check();
      await expect(page.locator("#preview li a.download")).toHaveAttribute("href", /amounts=1$/);
      await expectApart(page);
    });
  }

  // DESIGN 7.3: when the real-game picture cannot be drawn, its error box starts with its bold word, which
  // the server sent with the page, so the kind never depends on the colour. It came without a page load, so
  // it is an alert, and a screen reader hears its word with it.
  test("a failed real-game picture says Error: before what went wrong", async ({ page }) => {
    await openNewMap(page, { name: "Mega base" });
    await expect(page.locator("#preview-chart-button")).toBeVisible();
    const path = await page.locator("#preview-chart-box").getAttribute("data-path");
    await page.route((url) => url.pathname === path, (route) => route.abort());
    await page.locator("#preview-chart-button").click();
    const box = page.locator("#preview-chart .message--error");
    await expect(box).toHaveText("Error: Foreman could not draw this planet from a real game.");
    await expect(box.locator("strong")).toHaveText("Error:");
    // An alert added after load is often missed (VoiceOver on iOS), so the
    // announcer says the box once and the box has no role to say it twice.
    await expect(box).not.toHaveAttribute("role", "alert");
    await expect(page.locator("#announcer")).toHaveText("Error: Foreman could not draw this planet from a real game.");
    await checkPage(page);
  });

  // DESIGN 7.7: each (i) tip in the preview opens wholly inside the window, is not clipped by the pane or
  // its card, and opening it adds no scroll bar to any box around it nor moves its button.
  for (const [name, size] of [["a wide window", { width: 1920, height: 950 }], ["the project's window", null]] as const) {
    test(`the preview's info tips stay on screen and add no scroll bar in ${name}`, { tag: "@looks" }, async ({ page }) => {
      if (size) await page.setViewportSize(size);
      await openNewMap(page, { name: "Mega base" });
      await expect(planetPictures(page)).toHaveCount(1);
      await expect(page.locator("#preview-chart-button")).toBeVisible();
      const tips = page.locator("#preview button.tip");
      expect(await tips.count()).toBeGreaterThanOrEqual(1);
      for (const button of await tips.all()) {
        await button.scrollIntoViewIfNeeded();
        const before = (await button.boundingBox())!;
        await button.click();
        const text = page.locator(`#${await button.getAttribute("aria-controls")}`);
        await expect(text).toBeVisible();
        await page.screenshot({ path: `../screenshots/preview-tip-${await button.getAttribute("aria-controls")}-${size ? size.width : "project"}-${test.info().project.name}.png` });
        const box = (await text.boundingBox())!;
        const width = await page.evaluate(() => document.documentElement.clientWidth);
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
        // Nothing around the tip scrolls sideways because of it, and none of it is cut off or covered.
        const clipped = await text.evaluate((el) => {
          const r = el.getBoundingClientRect();
          const found: string[] = [];
          for (let a = el.parentElement; a; a = a.parentElement) {
            const s = getComputedStyle(a);
            if (a.scrollWidth > a.clientWidth + 1 && s.overflowX !== "visible") found.push(`${a.tagName}#${a.id}.${a.className} scrolls`);
          }
          // Each corner of the tip is the tip itself, not a box that cut it off or lies over it.
          for (const [x, y] of [[r.left + 2, r.top + 2], [r.right - 2, r.top + 2], [r.left + 2, r.bottom - 2], [r.right - 2, r.bottom - 2]]) {
            if (!el.contains(document.elementFromPoint(x, y))) found.push(`corner ${x},${y} is hidden`);
          }
          return found;
        });
        expect(clipped).toEqual([]);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
        expect((await button.boundingBox())!).toEqual(before);
        await page.keyboard.press("Escape");
        await expect(text).toBeHidden();
      }
    });
  }

  // The same in every language (the language cookie, as the menu sets it): the longest texts wrap, they never
  // run into each other. Layout does not follow the theme, so one theme at each width keeps the run short.
  for (const lang of ["en", "de", "es", "fr", "pl", "ru", "cs", "zh-Hans"]) {
    test(`the real-game button, its info and the download links never overlap in ${lang}`, { tag: "@looks" }, async ({ page }, info) => {
      test.skip(!["phone-dark", "desktop-light"].includes(info.project.name), "one theme at each width");
      await page.context().addCookies([{ name: "foreman_lang", value: lang, url: page.url() }]);
      await openNewMap(page);
      await expect(page.locator("#preview a.picture")).toHaveCount(1);
      await expect(page.locator("#preview-chart-button")).toBeVisible();
      await page.locator("#preview-amounts").check();
      await expect(page.locator("#preview li a.download")).toHaveAttribute("href", /amounts=1$/);
      await expectApart(page);
    });
  }

  test("a box with data-disables turns its element off and redraws the preview", async ({ page }) => {
    await openNewMap(page);
    await expect(planetPictures(page)).toHaveCount(1);
    // A minimal stand-in for a resource's on and off box and its settings.
    await page.locator("#map-settings").evaluate((el) => {
      el.insertAdjacentHTML("beforeend", '<label class="check"><input type="checkbox" id="t-on" data-disables="t-group" checked> On</label><fieldset id="t-group"><legend>Group</legend><input id="t-inner" aria-label="Inner"></fieldset>');
    });
    const sent = autoRequests(page);
    await page.locator("#t-on").uncheck();
    await expect(page.locator("#t-inner")).toBeDisabled();
    await page.locator("#t-on").check();
    await expect(page.locator("#t-inner")).toBeEnabled();
    await expect.poll(() => sent.length).toBe(1);
  });
});

// Enter in a text field presses Save map settings, never the hidden preset reset.
test("Enter in a text field saves the map settings with the changed settings", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  const id = await openNewMap(page);
  await expect(planetPictures(page)).toHaveCount(1);
  const refreshes: string[] = [];
  page.on("request", (r) => { if (r.url().endsWith("/new-map/refresh")) refreshes.push(r.url()); });
  await page.locator("#mg-nauvis-iron-ore-size").evaluate((s) => {
    (s as HTMLSelectElement).value = "200";
    s.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await expect(page.locator("#preset-modified")).toHaveText("[modified]");
  // With a seed that is no number the form comes back with its error, the change kept.
  await typeBadSeed(page);
  await page.locator("#generate-seed").press("Enter");
  await expect(page.locator("#error-summary")).toBeFocused();
  await expect(page.locator("#mg-nauvis-iron-ore-size")).toHaveValue("200");
  await page.locator("#generate-seed").fill("5150");
  await page.locator("#generate-seed").press("Enter");
  await expect(page).toHaveURL(`/worlds/${id}?setup=done`);
  expect(refreshes).toEqual([]);
  const mapGen = JSON.parse(readFileSync(join(foreman.dataDir, "worlds", id, "config", "map-gen-settings.json"), "utf8"));
  expect(mapGen.autoplace_controls["iron-ore"].size).toBe(2);
});

// Without script the page works as before: Preview map draws every planet
// and each picture link opens the picture itself.
test.describe("without script", () => {
  test.use({ javaScriptEnabled: false });

  test("Preview map shows every planet and a link opens the picture", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await openNewMap(page, { noScript: true });
    await expect(section(page)).toHaveCount(0);
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(planetPictures(page)).toHaveCount(5);
    // The seeded world is plain Space Age: it has no planets run, and shows the game's own star map.
    await expect(section(page).getByRole("img", { name: /^Star map/ })).toHaveCount(1);
    // The one-or-all choice needs script, so it is not offered.
    await expect(section(page).getByRole("radio")).toHaveCount(0);
    const link = section(page).getByRole("link", { name: /^Map preview of Nauvis, seed \d+\. The pin is where players start\. \(opens the full-size picture\)$/ });
    const href = await link.getAttribute("href");
    await link.click();
    await expect(page).toHaveURL(href!);
  });

  // SPEC 5.6: the page Preview map answers with carries what the page around
  // the preview said: step 3 skipped as (none), and the controls the world's
  // mods no longer add.
  test("Preview map keeps the step bar and the gone controls", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    const id = await openNewMap(page, { noScript: true });
    writeFileSync(join(foreman.dataDir, "worlds", id, "config", "map-gen-settings.json"), JSON.stringify({ autoplace_controls: { "fake-ore": { frequency: 1, size: 1, richness: 1 } } }));
    await page.goto(newMapPath(id));
    await page.locator("#newmap-wait").click();
    await expect(page.locator("#newmap-gone")).toContainText("fake-ore", { timeout: 60_000 });
    await expect(page.locator("#flow-steps")).toContainText("Mod settings (none)");
    await page.getByRole("button", { name: "Preview map" }).click();
    await expect(planetPictures(page).first()).toBeVisible();
    await expect(page.locator("#newmap-gone")).toContainText("fake-ore");
    await expect(page.locator("#flow-steps")).toContainText("Mod settings (none)");
    // axe needs script, so the page's looks are checked with script elsewhere.
  });
});

// The preview's text is in American English: nothing says "centre". The size
// hint wraps at DESIGN's 60ch hint width, so its line count is not checked.
test("the preview's words are spelled the American way", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  await setUp(page, foreman, fakeGame!);
  await openNewMap(page);
  await expect(planetPictures(page)).toHaveCount(1);
  const hint = page.locator("#generate-preview-size-hint");
  await expect(hint).toHaveText("How much of the map, around its center, the preview shows. The pin is where players start.");
  // The large view's words are in the page too, so this covers them.
  expect(await page.evaluate(() => document.body.textContent)).not.toMatch(/\b(centre|colour|labelled|behaviour)\b/i);
});
