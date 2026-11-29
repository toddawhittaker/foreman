import { test, expect, checkPage, createAdmin, seedWorld, image21, type Foreman, type FakeGame } from "./foreman.js";
import type { Locator, Page } from "@playwright/test";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// The Console tab (SPEC 8.4, 8.6) against the fake game.

const container = "foreman-base";
// The monitor polls Docker every 5 seconds, so a change it has to notice can take that long.
const live = { timeout: 20_000 };

// The audit log's console rows, oldest first.
function consoleAudit(f: Foreman): { username: string; world_id: string; detail: string }[] {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    return db.prepare("SELECT username, world_id, detail FROM audit_log WHERE action = 'console' ORDER BY id").all() as never;
  } finally {
    db.close();
  }
}

async function commands(g: FakeGame): Promise<string[]> {
  return (await g.state()).containers.find((c) => c.name === container)?.commands ?? [];
}

async function setUp(page: Page, f: Foreman, g: FakeGame, opts: { running?: boolean } = {}) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  if (opts.running ?? true) {
    // Through the form post, so this works with JavaScript off too.
    expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect.poll(async () => (await page.request.get("/")).text(), live).toContain("state--running");
  }
  await page.goto("/console");
  await expect(page.getByRole("link", { name: "Console" })).toHaveAttribute("aria-current", "page");
}

const atBottom = (box: Locator) => box.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight <= 4);
const logBox = (page: Page) => page.getByRole("region", { name: "Game log lines" });
const history = (page: Page) => page.getByRole("region", { name: "Console history" });

async function send(page: Page, command: string) {
  await page.getByLabel("Command").fill(command);
  await page.getByLabel("Command").press("Enter");
}

test.describe("with the fake game", () => {
  test.use({ fakeGameOn: true });

  test("the Console tab opens, and the log follows the game only while at the bottom", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(/^Base\s+Running$/);
    await expect(page.getByRole("link", { name: "Console" })).toHaveAttribute("aria-current", "page");
    await checkPage(page);

    const log = logBox(page);
    // The page was not reloaded for any of this.
    await page.evaluate(() => ((window as unknown as { marker: number }).marker = 1));
    await fakeGame!.call("/join", { name: container, player: "first" });
    await expect(log).toContainText("first joined the game", live);
    for (let i = 0; i < 40; i++) await fakeGame!.call("/join", { name: container, player: `p${i}` });
    await expect(log).toContainText("p39 joined the game", live);
    await expect.poll(() => atBottom(log)).toBe(true);
    const jump = page.getByRole("button", { name: "Jump to newest" });
    await expect(jump).toBeHidden();
    // It floats over the log and keeps no row of its own, so showing it moves nothing below the log.
    // On a phone the command row is a sticky bar, so it is measured once focusing it has scrolled the page.
    const consoleTop = () => page.locator("#console-panel").evaluate((el) => el.getBoundingClientRect().top + window.scrollY);

    // Reading older lines: new ones arrive but the view stays where it is.
    const command = page.getByLabel("Command");
    await command.focus();
    const topBefore = await consoleTop();
    await log.evaluate((el) => (el.scrollTop = 0));
    await fakeGame!.call("/join", { name: container, player: "late" });
    await expect(log).toContainText("late joined the game", live);
    expect(await log.evaluate((el) => el.scrollTop)).toBe(0);
    await expect(jump).toBeVisible();
    // The button floats over the log's bottom end corner, inside its box (DESIGN 8.5).
    const logRect = (await log.boundingBox())!;
    const jumpBox = (await jump.boundingBox())!;
    expect(jumpBox.y).toBeGreaterThan(logRect.y + logRect.height / 2);
    expect(jumpBox.y + jumpBox.height).toBeLessThanOrEqual(logRect.y + logRect.height);
    expect(jumpBox.x).toBeGreaterThanOrEqual(logRect.x);
    expect(jumpBox.x + jumpBox.width).toBeLessThanOrEqual(logRect.x + logRect.width);
    // Nearer the end edge than the start edge.
    expect(logRect.x + logRect.width - (jumpBox.x + jumpBox.width)).toBeLessThan(jumpBox.x - logRect.x);
    expect(await consoleTop()).toBe(topBefore);
    await expect(command).toBeFocused();
    await checkPage(page);

    await jump.click();
    await expect.poll(() => atBottom(log)).toBe(true);
    await expect(jump).toBeHidden();
    await expect(log).toBeFocused();
    await fakeGame!.call("/join", { name: container, player: "after" });
    await expect(log).toContainText("after joined the game", live);
    await expect.poll(() => atBottom(log)).toBe(true);
    expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);
  });

  test("the page keeps at most 1,000 log lines", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    // One call writes 1,050 chat lines, q0 to q1049. Chat lines, not joins: the
    // controller records every join, which is slow and not what this test is about.
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await fakeGame!.call("/chat-many", { name: container, player: "alice", text: "q", count: 1050 });
    await expect(logBox(page)).toContainText("alice: q1049", live);
    await expect.poll(() => page.locator(".log pre > span").count(), live).toBe(1000);
    // They are the newest 1,000: q50 to q1049.
    await expect(page.locator(".log pre > span").first()).toHaveText(/alice: q50\s*$/);
    await expect(page.locator(".log pre > span").last()).toContainText("alice: q1049");
    // A reload shows the server's own copy, which holds the same limit.
    await page.reload();
    expect(await page.locator(".log pre > span").count()).toBeLessThanOrEqual(1000);
  });

  // The lines sit in the box's shadow root (DESIGN 8.5) and still read as the
  // page's text: find in page reaches them, and a selection copies their words.
  test("the log's lines can be found, selected and copied", async ({ page, context, foreman, fakeGame }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await setUp(page, foreman, fakeGame!);
    for (const player of ["alice", "bob"]) await fakeGame!.call("/join", { name: container, player });
    const log = logBox(page);
    await expect(log).toContainText("bob joined the game", live);
    const clipboard = () => page.evaluate(() => navigator.clipboard.readText());

    // window.find is the search behind the browser's own find bar.
    expect(await page.evaluate(() => (window as unknown as { find: (text: string) => boolean }).find("bob joined the game"))).toBe(true);
    expect(await page.evaluate(() => getSelection()?.toString())).toBe("bob joined the game");

    // A drag from one line into the next selects across lines, and copies.
    const from = (await log.locator("pre > span", { hasText: "alice joined the game" }).locator(".log-msg").boundingBox())!;
    const to = (await log.locator("pre > span", { hasText: "bob joined the game" }).locator(".log-msg").boundingBox())!;
    await page.mouse.move(from.x + 1, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(to.x + to.width - 1, to.y + to.height / 2, { steps: 5 });
    await page.mouse.up();
    await page.keyboard.press("Control+C");
    expect(await clipboard()).toMatch(/alice joined the game\n(.|\n)*bob joined the game/);

    // Select all on the focused log, then copy, takes every line.
    await log.focus();
    await page.keyboard.press("Control+A");
    await page.keyboard.press("Control+C");
    const all = await clipboard();
    expect(all).toContain("Hosting game at");
    expect(all).toContain("bob joined the game");
  });

  // A batch of new lines costs what it adds, not what the page already holds
  // (DESIGN 8.5; SPEC 8.6, 16): its day marks touch only its own lines
  // and the log's first line, and the marks stay right across batches.
  test("a batch on a full log marks only its own days, and quickly", async ({ page, foreman, fakeGame }) => {
    // Each "lines" batch is timed with the layout it causes, and the log's
    // stream is kept so the test can send dated lines of its own.
    await page.addInitScript(() => {
      const w = window as unknown as { logStream: EventSource; batchMs: number[] };
      w.batchMs = [];
      const listen = EventTarget.prototype.addEventListener;
      EventSource.prototype.addEventListener = function (this: EventSource, type: string, fn: EventListenerOrEventListenerObject, opts?: boolean | AddEventListenerOptions) {
        if (type !== "lines" || typeof fn !== "function") return listen.call(this, type, fn, opts);
        w.logStream = this;
        listen.call(this, type, (e: Event) => {
          const start = performance.now();
          fn.call(this, e);
          void document.querySelector(".log")!.scrollHeight;
          w.batchMs.push(performance.now() - start);
        }, opts);
      } as typeof EventSource.prototype.addEventListener;
    });
    await setUp(page, foreman, fakeGame!);
    const lines = page.locator(".log pre > span");
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await fakeGame!.call("/chat-many", { name: container, player: "alice", text: "q", count: 1050 });
    await expect(logBox(page)).toContainText("alice: q1049", live);
    await expect.poll(() => lines.count(), live).toBe(1000);

    // One real batch on the full log.
    await page.evaluate(() => ((window as unknown as { batchMs: number[] }).batchMs = []));
    await fakeGame!.call("/chat", { name: container, player: "alice", text: "one more" });
    await expect(logBox(page)).toContainText("alice: one more", live);
    const real = await page.evaluate(() => (window as unknown as { batchMs: number[] }).batchMs);
    expect(real.length).toBeGreaterThan(0);
    // The lines sit in the box's shadow root, so a batch restyles only the
    // log: about 1 ms on an idle machine. Among the page's own elements the
    // site's :has() rules restyle the whole page, about 35 ms (DESIGN 8.5).
    // 100 ms leaves a loaded runner a wide margin and still catches a batch
    // that redoes the log line by line.
    expect(await logBox(page).evaluate((box) => box.shadowRoot?.querySelector("pre")?.childElementCount)).toBe(1000);
    expect(Math.max(...real)).toBeLessThan(100);

    // Dated lines sent as the server sends them: a new day, the same day in
    // the next batch, then a day that starts inside a batch. Each batch's
    // day-mark changes are recorded.
    const send = (batch: string[]) => page.evaluate((batch) => {
      const w = window as unknown as { logStream: EventSource; batchMs: number[] };
      const pre = document.querySelector(".log")!.shadowRoot!.querySelector("pre")!;
      const seen = new MutationObserver(() => {});
      seen.observe(pre, { subtree: true, attributeFilter: ["data-day"] });
      w.batchMs = [];
      w.logStream.dispatchEvent(new MessageEvent("lines", { data: JSON.stringify(batch) }));
      const touched = seen.takeRecords().map((r) => r.target as Element);
      seen.disconnect();
      const own = [...pre.children].slice(-batch.length);
      return {
        ms: w.batchMs[0],
        others: touched.filter((el) => !own.includes(el) && el !== pre.firstElementChild).map((el) => el.textContent),
      };
    }, batch);
    const said = (day: string, n: number) => `${day} 10:00:0${n} [CHAT] bob: ${day} line ${n}`;
    const batches = [
      await send([said("2099-01-01", 1), said("2099-01-01", 2)]),
      await send([said("2099-01-01", 3)]),
      await send([said("2099-01-01", 4), said("2099-01-02", 1), said("2099-01-02", 2)]),
    ];
    for (const b of batches) {
      expect(b.others).toEqual([]);
      expect(b.ms).toBeLessThan(100);
    }
    const line = (text: string) => lines.filter({ hasText: text });
    await expect(line("2099-01-01 line 1")).toHaveAttribute("data-day", "");
    for (const text of ["2099-01-01 line 2", "2099-01-01 line 3", "2099-01-01 line 4", "2099-01-02 line 2"]) {
      await expect(line(text)).not.toHaveAttribute("data-day");
    }
    await expect(line("2099-01-02 line 1")).toHaveAttribute("data-day", "");

    // Over the whole log the first shown line of each day, and only it, is
    // marked; the oldest line too, now that the ones before it were dropped.
    const wrong = await page.locator(".log pre").evaluate((pre) => {
      let day = "";
      const out: string[] = [];
      for (const el of pre.children as HTMLCollectionOf<HTMLElement>) {
        const date = el.hidden ? "" : el.querySelector(":scope > .log-time > .log-date")?.textContent?.trim() ?? "";
        const opens = date !== "" && date !== day;
        if (opens) day = date;
        if (opens !== el.hasAttribute("data-day")) out.push(el.textContent ?? "");
      }
      return out;
    });
    expect(wrong).toEqual([]);
    await expect(lines.first()).toHaveAttribute("data-day", "");
    await expect(lines).toHaveCount(1000);
    await expect.poll(() => atBottom(logBox(page))).toBe(true);
  });

  test("a command gets its reply, is announced, and is audited", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await page.evaluate(() => ((window as unknown as { marker: number }).marker = 1));
    await send(page, "/players online");
    await expect(history(page)).toContainText("You sent /players online");
    await expect(history(page)).toContainText("Online players (0):");
    await expect(page.locator("#announcer")).toContainText("Reply to /players online: Online players (0):");
    // Script posted the form: no reload, the field is empty and ready for the next command.
    expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);
    await expect(page.getByLabel("Command")).toHaveValue("");
    await expect(page.getByLabel("Command")).toBeFocused();

    // The Send button keeps the keyboard where it was, too.
    await page.getByLabel("Command").fill("/server-save");
    await page.getByRole("button", { name: "Send" }).click();
    await expect(history(page)).toContainText("Saving the map");
    await expect(page.getByRole("button", { name: "Send" })).toBeFocused();
    await expect(page.locator("#announcer")).toContainText("Reply to /server-save: Saving the map");
    await expect(history(page).locator("li")).toHaveCount(2);
    await checkPage(page);

    expect(await commands(fakeGame!)).toEqual(expect.arrayContaining(["/players online", "/server-save"]));
    expect(consoleAudit(foreman)).toEqual([
      { username: "admin", world_id: "base", detail: "/players online" },
      { username: "admin", world_id: "base", detail: "/server-save" },
    ]);
  });

  // SPEC 8.4: a fresh map answers /time with an empty line. The history says no
  // reply came, rather than an empty box, and the next command still gets its own.
  test("a blank reply is shown as no reply", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await fakeGame!.call("/blank-time", { name: container, on: true });
    await send(page, "/time");
    const first = history(page).locator("li").first();
    await expect(first).toContainText("You sent /time");
    await expect(first).toContainText("The game sent no reply.");
    await expect(first.locator("pre")).toHaveCount(0);
    await expect(page.locator("#announcer")).toContainText("The game sent no reply to /time");

    await fakeGame!.call("/blank-time", { name: container, on: false });
    await send(page, "/time");
    const second = history(page).locator("li").nth(1);
    await expect(second.locator("pre")).toContainText(/\d+ (hour|minute|second)/);
    await expect(history(page).locator("li")).toHaveCount(2);
  });

  test("opening Past commands shows the newest entry, not the oldest", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    for (let i = 0; i < 12; i++) {
      await send(page, i % 2 ? "/server-save" : "/players online");
      await expect(history(page).locator("li")).toHaveCount(i + 1);
    }
    // A fresh page starts with the box closed, so it has no height to scroll yet.
    await page.goto("/console");
    await expect(history(page)).toBeHidden();
    await page.locator("#console-past").click();
    await expect.poll(() => atBottom(history(page))).toBe(true);
    expect(await history(page).evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    await expect(history(page).locator("li").last()).toContainText("You sent /server-save");
  });

  test("a command that sets a password is sent as typed and shown and recorded masked", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await send(page, "/config set password hunter2");
    await expect(history(page)).toContainText("/config set password ••••");
    await expect(history(page)).toContainText("The game sent no reply.");
    await expect(page.locator("#announcer")).toContainText("The game sent no reply to /config set password ••••");
    expect(await page.content()).not.toContain("hunter2");
    await checkPage(page);

    expect(await commands(fakeGame!)).toContain("/config set password hunter2");
    expect(consoleAudit(foreman)).toEqual([{ username: "admin", world_id: "base", detail: "/config set password ••••" }]);
    expect(foreman.logs()).not.toContain("hunter2");
  });

  test("an empty or over-long command is refused with the field's error", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await send(page, "   ");
    await expect(page.getByRole("heading", { name: /Fix this problem/ })).toBeVisible();
    await expect(page.locator("#command-error")).toHaveText("Error: Enter a command to send");
    await expect(page.getByLabel("Command")).toHaveAttribute("aria-invalid", "true");
    await checkPage(page);

    await send(page, "x".repeat(1001));
    await expect(page.locator("#command-error")).toHaveText("Error: Enter a command of at most 1,000 characters");
    await checkPage(page);
    expect(consoleAudit(foreman)).toEqual([]);
    expect(await commands(fakeGame!)).not.toContain("x".repeat(1001));
  });

  test("with the game stopped a command is refused in plain words", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { running: false });
    await send(page, "/players online");
    // The refusal is a toast; the Server tabs lead back to the Server page (DESIGN 6).
    const message = page.locator("#toasts .toast--error");
    await expect(message).toContainText("The game is not running, so it cannot take commands.");
    await expect(page.locator("#alerts")).toContainText("The game is not running, so it cannot take commands.");
    // Nothing was sent, so the field keeps the command to try again.
    await expect(page.getByLabel("Command")).toHaveValue("/players online");
    await checkPage(page);
    expect(consoleAudit(foreman)).toEqual([]);
  });

  test("when RCON cannot be reached the message offers the Server page", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await fakeGame!.call("/rcon-refuse", { name: container, on: true });
    await send(page, "/players online");
    const message = page.locator("#toasts .toast--error");
    await expect(message).toContainText("could not reach the game over RCON");
    await expect(page.getByRole("navigation", { name: "Server pages" }).getByRole("link", { name: "Overview" })).toHaveAttribute("href", "/");
    await checkPage(page);
  });

  // DESIGN 8.5, WCAG 4.1.3: finding and filtering say how many lines are
  // left, in a polite status line, and in the log itself when none are. A
  // filter the browser keeps over a reload applies to the lines drawn, and a
  // day's date stays shown when its first line is filtered out.
  test("find and filter say how many lines show, and a kept filter applies after a reload", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    const log = logBox(page);
    for (const player of ["alice", "bob"]) await fakeGame!.call("/join", { name: container, player });
    await expect(log).toContainText("bob joined the game", live);
    const status = page.getByRole("status").and(page.locator("#log-count"));
    const noMatch = page.locator("#log-no-match");
    const lines = page.locator(".log pre > span");
    const shown = page.locator(".log pre > span:not([hidden])");
    await expect(status).toHaveText("");

    const find = page.getByLabel("Find in the log");
    await find.pressSequentially("bob");
    const total = await lines.count();
    await expect(status).toHaveText(`1 of ${total} lines shown`);
    await expect(shown).toHaveCount(1);
    // Alice's line opened the day; with it hidden, Bob's line carries the date.
    await expect(shown.first()).toHaveAttribute("data-day", "");
    await expect(shown.first().locator(".log-date")).toBeVisible();

    await find.fill("no line holds this");
    await expect(status).toHaveText("No lines match.");
    await expect(noMatch).toBeVisible();
    await expect(noMatch).toHaveText("No lines match.");
    await checkPage(page);

    await find.fill("");
    await expect(status).toHaveText("");
    await expect(noMatch).toBeHidden();
    await page.locator(".log-tools__filter label", { hasText: "Errors" }).click();
    await expect(status).toHaveText("No lines match.");
    // A browser that keeps the chosen filter over a reload has it checked
    // before the script runs; the page is served that way here.
    await page.route("**/console", async (route) => {
      const html = await (await route.fetch()).text();
      await route.fulfill({ contentType: "text/html", body: html.replace('value="" checked>', 'value="">').replace('value="error">', 'value="error" checked>') });
    });
    await page.reload();
    await expect(log).toContainText("bob joined the game", live);
    await expect(page.getByRole("radio", { name: "Errors" })).toBeChecked();
    await expect(shown).toHaveCount(0);
    await expect(noMatch).toBeVisible();
    await expect(status).toHaveText("No lines match.");
  });

  test("a log stream that cannot connect is said, not silent", async ({ page, foreman, fakeGame }) => {
    await page.route("**/worlds/base/console/events", (route) => route.fulfill({ status: 503, body: "" }));
    await setUp(page, foreman, fakeGame!, { running: false });
    await expect(page.locator("#live-lost")).toHaveText("Note: Live updates stopped. Reload to see the current state.", live);
    await expect(page.locator("#announcer")).toHaveText("Live updates stopped. Reload to see the current state.");
    await checkPage(page);
  });
});

test.describe("without JavaScript", () => {
  test.use({ fakeGameOn: true, javaScriptEnabled: false });

  test("the log is drawn by the server and a command redirects to its reply", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await expect(logBox(page)).toContainText("Hosting game at");
    await send(page, "/players online");
    await expect(page).toHaveURL("/console#last-reply");
    await expect(page.locator("#last-reply")).toContainText("Online players (0):");
    await expect(page.getByRole("button", { name: "Jump to newest" })).toBeHidden();
  });
});
