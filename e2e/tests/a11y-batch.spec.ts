import { test, expect, createAdmin, seedWorld, image21, type FakeGame, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { request as httpRequest } from "node:http";

// Accessibility fixes found in the UI batch review (SPEC 17, WCAG 2.2 AA):
// state changes on the Console page are spoken, the open user menu never
// hides the focus, headings follow on from the h1, and Copy address is
// announced every time.

const live = { timeout: 20_000 };
const badge = (page: Page) => page.locator("main h1 .state");

async function started(page: Page, f: Foreman, g: FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(badge(page)).toHaveText("Running", live);
}

test.describe("with the fake game", () => {
  test.use({ fakeGameOn: true });

  // The Console page follows the live stream, so a crash is spoken there too.
  // Docker's restart policy is held, so the game stays crashed until the
  // sentence is read.
  test("the Console page announces a crash", async ({ page, foreman, fakeGame }) => {
    await started(page, foreman, fakeGame!);
    await page.goto("/console");
    await expect(badge(page)).toHaveText("Running");
    await fakeGame!.call("/hold-restarts", { name: "foreman-base", on: true });
    await fakeGame!.call("/crash", { name: "foreman-base" });
    await expect(page.locator("#announcer")).toHaveText("Server is now crashed", live);
  });

  // DESIGN 7.5: a crash after the page was drawn and before its stream
  // opened is read out too, not swapped in silently.
  test("a crash before the Console page's stream opens is announced", async ({ page, foreman, fakeGame }) => {
    await started(page, foreman, fakeGame!);
    let crashed!: () => void;
    const crash = new Promise<void>((resolve) => (crashed = resolve));
    await page.route(/\/worlds\/base\/events(\?.*)?$/, async (route) => {
      await crash;
      await route.continue();
    });
    await page.goto("/console");
    await expect(badge(page)).toHaveText("Running");
    await fakeGame!.call("/hold-restarts", { name: "foreman-base", on: true });
    await fakeGame!.call("/crash", { name: "foreman-base" });
    crashed();
    await expect(badge(page)).toHaveText("Crashed", live);
    await expect(page.locator("#announcer")).toHaveText("Server is now crashed", live);
  });

  // DESIGN 7.5: a stream refused on a reconnect (a proxy's 502 while Foreman
  // restarts) is closed for good, and htmx opens a new one from the page's
  // stream address. That address names the state the page shows now, so a
  // crash already read out is not read out again.
  test("a stream opened again after a refused reconnect does not repeat a crash", async ({ page, foreman, fakeGame }) => {
    await started(page, foreman, fakeGame!);
    await page.addInitScript(() => {
      const w = window as unknown as { said: string[]; opens: number };
      w.said = [];
      w.opens = 0;
      document.addEventListener("htmx:sseBeforeMessage", (e) => {
        if ((e.target as Element).getAttribute("sse-swap") !== "announce") return;
        const said = new DOMParser().parseFromString((e as CustomEvent).detail.data, "text/html").body.textContent!.trim();
        if (said) w.said.push(said);
      });
      document.addEventListener("htmx:sseOpen", () => w.opens++);
    });
    // The first stream is passed on until the crash has been sent, then
    // ends, as a restarting Foreman's would; the browser's own reconnect is
    // refused, as a proxy does while Foreman is down; the stream htmx then
    // opens goes through.
    let crashed!: () => void;
    const crash = new Promise<void>((resolve) => (crashed = resolve));
    const asked: string[] = [];
    await page.route(/\/worlds\/base\/events(\?.*)?$/, async (route) => {
      const n = asked.push(route.request().url());
      if (n === 1) {
        const body = await firstSends(route.request().url(), await route.request().allHeaders(), crash, "Server is now crashed");
        await route.fulfill({ status: 200, contentType: "text/event-stream", body });
      } else if (n === 2) {
        await route.fulfill({ status: 502, body: "" });
      } else {
        await route.continue();
      }
    });
    await page.goto("/console");
    await expect(badge(page)).toHaveText("Running");
    await fakeGame!.call("/hold-restarts", { name: "foreman-base", on: true });
    await fakeGame!.call("/crash", { name: "foreman-base" });
    crashed();
    await expect(page.locator("#announcer")).toHaveText("Server is now crashed", live);

    await expect.poll(() => page.evaluate(() => (window as unknown as { opens: number }).opens), live).toBe(2);
    expect(asked).toHaveLength(3);
    expect(new URL(asked[2]).searchParams.get("shown")).toBe("crashed");
    // The new stream's first send has come and gone with nothing said.
    await expect(badge(page)).toHaveText("Crashed");
    await page.waitForTimeout(1000);
    expect(await page.evaluate(() => (window as unknown as { said: string[] }).said)).toEqual(["Server is now crashed"]);
  });

  // Headings go h1, then h2, never h3 straight after the h1, even while an
  // operation shows its step list.
  test("the headings during an operation do not skip a level", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await started(page, foreman, fakeGame!);
    await fakeGame!.call("/join", { name: "foreman-base", player: "alice" });
    await expect(page.locator("#pr-alice")).toBeVisible(live);
    await page.getByRole("link", { name: "Stop server" }).click();
    await page.getByRole("button", { name: "Stop server" }).click();
    await expect(page.locator(".steps li").filter({ hasText: "Warn players" })).toBeVisible(live);
    const levels = await page.locator("main").getByRole("heading").evaluateAll((els) => els.map((el) => Number(el.tagName.slice(1))));
    expect(levels[0]).toBe(1);
    expect(levels.length).toBeGreaterThan(2);
    levels.forEach((level, i) => {
      if (i > 0) expect(level, `heading ${i} after ${levels.slice(0, i)}`).toBeLessThanOrEqual(levels[i - 1] + 1);
    });
  });
});

// Tab from the last item of the open menu moves on and closes the menu, so
// the control that takes focus is not behind the panel (WCAG 2.4.11).
test("tabbing out of the user menu closes it and leaves the focus visible", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/");
  const menu = page.locator("details.menu");
  await menu.locator(":scope > summary").focus();
  await page.keyboard.press("Enter");
  await expect(menu).toHaveAttribute("open", "");
  await page.getByRole("button", { name: "Sign out" }).focus();
  await page.keyboard.press("Tab");
  await expect(menu).not.toHaveAttribute("open", "");
  const covered = await page.evaluate(() => {
    const el = document.activeElement!;
    const r = el.getBoundingClientRect();
    const top = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
    return !(top === el || el.contains(top));
  });
  expect(covered).toBe(false);
});

// The other ways to close still work after the focus rule is added.
test("Escape returns focus to the menu button and a click outside closes the menu", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  await page.goto("/");
  const menu = page.locator("details.menu");
  await menu.locator(":scope > summary").focus();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Escape");
  await expect(menu).not.toHaveAttribute("open", "");
  await expect(menu.locator(":scope > summary")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(menu).toHaveAttribute("open", "");
  await page.mouse.click(5, 600);
  await expect(menu).not.toHaveAttribute("open", "");
});

test.describe("with a public address", () => {
  test.use({ foremanEnv: { FOREMAN_PUBLIC_ADDRESS: "factorio.example.com" } });

  // A screen reader speaks a live region only when its text changes, so the
  // second press has to empty the region and fill it again.
  test("Copy address is announced on every press", async ({ page, foreman, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await createAdmin(page);
    seedWorld(foreman);
    await page.goto("/");
    await page.evaluate(() => {
      const seen: string[] = [];
      (window as unknown as { seen: string[] }).seen = seen;
      const announcer = document.getElementById("announcer")!;
      new MutationObserver(() => seen.push(announcer.textContent!)).observe(announcer, { childList: true, characterData: true, subtree: true });
    });
    const copy = page.getByRole("button", { name: "Copy address" });
    const announcer = page.locator("#announcer");
    await copy.click();
    await expect(announcer).toHaveText("Address copied");
    await copy.click();
    await expect(async () => {
      const seen = await page.evaluate(() => (window as unknown as { seen: string[] }).seen);
      expect(seen.filter((s) => s === "Address copied").length).toBe(2);
      expect(seen).toContain("");
    }).toPass();
    await expect(announcer).toHaveText("Address copied");
  });
});

// firstSends reads a live stream at url from Foreman itself, once after has
// settled, until text has been sent and the send it is in has ended, and
// gives what came: a stream cut off there, for a route to answer with.
function firstSends(url: string, headers: Record<string, string>, after: Promise<void>, text: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const req = httpRequest(url, { headers }, (res) => {
      let body = "";
      let waited = false;
      res.setEncoding("utf8");
      res.on("data", async (chunk: string) => {
        body += chunk;
        if (!waited) {
          waited = true;
          await after;
        }
        const at = body.indexOf(text);
        if (at >= 0 && body.indexOf("\n\n", at) >= 0) {
          req.destroy();
          resolve(body);
        }
      });
    });
    req.on("error", reject);
    req.end();
  });
}
