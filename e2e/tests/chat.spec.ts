import { test, expect, checkPage, createAdmin, seedWorld, live, image21, pickLanguage, type Foreman, type FakeGame } from "./foreman.js";
import type { Locator, Page } from "@playwright/test";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// The Chat tab (SPEC 8.5) against the fake game.

const container = "foreman-base";

function chatAudit(f: Foreman): { username: string; world_id: string; detail: string }[] {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    return db.prepare("SELECT username, world_id, detail FROM audit_log WHERE action = 'chat' ORDER BY id").all() as never;
  } finally {
    db.close();
  }
}

async function commands(g: FakeGame): Promise<string[]> {
  return (await g.state()).containers.find((c) => c.name === container)?.commands ?? [];
}

async function setUp(page: Page, f: Foreman, g: FakeGame, opts: { running?: boolean; visit?: boolean } = {}) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  if (opts.running ?? true) {
    expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect.poll(async () => (await page.request.get("/")).text(), live).toContain("state--running");
  }
  if (opts.visit ?? true) {
    await page.goto("/chat");
    await expect(page.getByRole("link", { name: "Chat", exact: true })).toHaveAttribute("aria-current", "page");
  }
}

// One chat row: the time in the viewer's zone, clock only, with the full time
// in its title; the name; and the text as written, in its own direction.
async function expectRow(row: Locator, name: string, text: string) {
  const time = row.locator("time");
  await expect(time).toHaveAttribute("data-local", "true");
  await expect(time).toHaveText(/^\d{1,2}:\d\d(\s?[AP]M)?$/);
  await expect(time).toHaveAttribute("title", /\d{1,2}:\d\d/);
  await expect(row.locator(".chat-name")).toHaveText(name);
  await expect(row.locator(".chat-text")).toHaveText(text);
  await expect(row.locator(".chat-text")).toHaveAttribute("dir", "auto");
}

const log = (page: Page) => page.getByRole("log", { name: "Chat messages" });
const rows = (page: Page) => log(page).locator("li");
const atBottom = (box: Locator) => box.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight <= 4);
const field = (page: Page) => page.getByLabel("Message", { exact: true });

// Sends a message and waits until its answer has been swapped in. The panel is
// replaced whole, field included, so typing the next message before then is
// lost, and an error left from the last refusal would pass for this one.
async function send(page: Page, message: string) {
  await field(page).fill(message);
  await page.locator("#chat-panel").evaluate((el) => el.setAttribute("data-sent", ""));
  await field(page).press("Enter");
  await expect(page.locator("#chat-panel[data-sent]")).toHaveCount(0);
}

test.describe("with the fake game", () => {
  test.use({ fakeGameOn: true });

  test("the tab shows the history, follows the game live and sends as the server", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { visit: false });
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await fakeGame!.call("/chat", { name: container, player: "alice", text: "is anyone near the oil field?" });
    // The history is in the page as it loads.
    await expect.poll(async () => (await page.request.get("/chat")).text(), live).toContain("is anyone near the oil field?");
    await page.goto("/chat");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(/^Base\s+Running$/);
    await expect(page.getByRole("navigation", { name: "Server pages" }).getByRole("link", { name: "Chat" })).toHaveAttribute("aria-current", "page");
    await expect(rows(page)).toHaveCount(1);
    // The list sits in the box's shadow root (DESIGN 8.5); its items still
    // reach screen readers as list items inside the polite log.
    await expect(log(page).getByRole("list").getByRole("listitem")).toHaveCount(1);
    await expectRow(rows(page).first(), "alice", "is anyone near the oil field?");
    await expect(page.getByText("No chat since the server started.")).toHaveCount(0);
    await checkPage(page);

    // A new line arrives without reloading the page.
    // The first line is marked: it must still be the same node afterwards, so
    // the polite log never reads the history out again (DESIGN 8.14).
    await page.evaluate(() => {
      (window as unknown as { marker: number }).marker = 1;
      (document.querySelector(".log")!.shadowRoot!.querySelector(".chat-lines > li") as unknown as { marker: number }).marker = 1;
    });
    await fakeGame!.call("/chat", { name: container, player: "alice", text: "<b>on my way</b>" });
    await expect(log(page)).toContainText("<b>on my way</b>", live);
    await expect(log(page).locator("b")).toHaveCount(0);
    await expect(rows(page)).toHaveCount(2);
    // A live row has the same markup as the page's own (DESIGN 8.14).
    await expectRow(rows(page).nth(1), "alice", "<b>on my way</b>");
    expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);
    expect(await rows(page).first().evaluate((el) => (el as unknown as { marker?: number }).marker)).toBe(1);

    // Sending: the field empties and keeps focus, the message arrives once
    // from the game's own echo, and it is recorded.
    await field(page).focus();
    await send(page, "welcome, all");
    await expect(rows(page).filter({ hasText: "welcome, all" })).toHaveCount(1, live);
    const echo = rows(page).filter({ hasText: "welcome, all" });
    await expectRow(echo, "Server", "welcome, all");
    await expect(echo).toHaveClass("chat-line--server");
    await expect(rows(page).first()).not.toHaveClass(/chat-line--server/);
    await expect(field(page)).toHaveValue("");
    await expect(field(page)).toBeFocused();
    await expect(page.locator("#announcer")).toHaveText("Message sent");
    expect(await commands(fakeGame!)).toContain("welcome, all");
    expect(chatAudit(foreman)).toEqual([{ username: "admin", world_id: "base", detail: "welcome, all" }]);
    await checkPage(page);
  });

  test("the log follows new lines only while at the bottom, offers Jump to newest, and keeps 200 lines", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await fakeGame!.call("/join", { name: container, player: "alice" });
    const box = log(page);
    const jump = page.getByRole("button", { name: "Jump to newest" });
    for (let i = 0; i < 40; i++) await fakeGame!.call("/chat", { name: container, player: "alice", text: `line ${i}` });
    await expect(box).toContainText("line 39", live);
    await expect.poll(() => atBottom(box)).toBe(true);
    await expect(jump).toBeHidden();
    await checkPage(page);

    // Reading older lines: new ones arrive but the view stays where it is.
    await field(page).focus();
    await box.evaluate((el) => (el.scrollTop = 0));
    await fakeGame!.call("/chat", { name: container, player: "alice", text: "late line" });
    await expect(box).toContainText("late line", live);
    expect(await box.evaluate((el) => el.scrollTop)).toBe(0);
    await expect(jump).toBeVisible();
    await expect(field(page)).toBeFocused();
    await jump.click();
    await expect.poll(() => atBottom(box)).toBe(true);
    await expect(jump).toBeHidden();

    // The page keeps at most the last 200 lines.
    for (let i = 0; i < 205; i += 5) {
      await Promise.all([0, 1, 2, 3, 4].map((k) => fakeGame!.call("/chat", { name: container, player: "alice", text: `bulk ${i + k}` })));
    }
    await expect(box).toContainText("bulk 204", live);
    await expect(rows(page)).toHaveCount(200);
    await expect(box).not.toContainText("line 0");
  });

  test("a message that starts with / is refused, however it is spaced, and never sent", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    for (const message of ["/c game.print(1)", "  /c rcon.print('ran')", "\u00a0/silent-command x"]) {
      await send(page, message);
      const error = page.locator("#chat-error");
      await expect(error).toContainText("A chat message cannot start with /. To run a command, use the Console.");
      await expect(field(page)).toHaveAttribute("aria-invalid", "true");
      await expect(field(page)).toHaveValue(message);
      await expect(page.locator("#chat-panel").getByRole("link", { name: "Go to the Console" })).toHaveAttribute("href", "/console");
    }
    await checkPage(page);
    // Without a script the refusal is a whole page with the same words.
    const res = await page.request.post("/worlds/base/chat", { form: { message: "   /c rcon.print('ran')" } });
    expect(res.status()).toBe(400);
    expect(await res.text()).toContain("A chat message cannot start with /.");
    // Foreman itself asks the game who is online now and then, so look for the messages.
    expect((await commands(fakeGame!)).filter((c) => /c |silent-command|game\.print/.test(c))).toEqual([]);
    expect(chatAudit(foreman)).toEqual([]);
  });

  // SPEC 8.5: the field empties as a message goes, so the next one can be
  // typed while it is sent; the answer never takes what was typed meanwhile.
  test("text typed while a message is sending is kept", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    let release = () => {};
    const held = new Promise<void>((done) => (release = done));
    await page.route("**/worlds/base/chat", async (route) => {
      await held;
      await route.continue();
    });
    await field(page).fill("first message");
    await page.locator("#chat-panel").evaluate((el) => el.setAttribute("data-sent", ""));
    await field(page).press("Enter");
    await expect(field(page)).toHaveValue("");
    await field(page).pressSequentially("second");
    release();
    await expect(page.locator("#chat-panel[data-sent]")).toHaveCount(0);
    await expect(field(page)).toHaveValue("second");
    await expect(field(page)).toBeFocused();
    await expect(rows(page).filter({ hasText: "first message" })).toHaveCount(1, live);
    await page.unroute("**/worlds/base/chat");

    // A refused message comes back into a field left empty, and stays out of
    // one that holds new words.
    await send(page, "/c game.print(1)");
    await expect(field(page)).toHaveValue("/c game.print(1)");
    const slow = new Promise<void>((done) => (release = done));
    await page.route("**/worlds/base/chat", async (route) => {
      await slow;
      await route.continue();
    });
    await page.locator("#chat-panel").evaluate((el) => el.setAttribute("data-sent", ""));
    await field(page).press("Enter");
    await expect(field(page)).toHaveValue("");
    await field(page).pressSequentially("hello");
    release();
    await expect(page.locator("#chat-panel[data-sent]")).toHaveCount(0);
    await expect(field(page)).toHaveValue("hello");
  });

  test("a send that fails after a live swap elsewhere keeps its text", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    let release = () => {};
    const held = new Promise<void>((done) => (release = done));
    await page.route("**/worlds/base/chat", async (route) => {
      await held;
      await route.abort();
    });
    await field(page).fill("lost?");
    await field(page).press("Enter");
    await expect(field(page)).toHaveValue("");
    // The live stream swaps another region while the send is in flight,
    // as a facts event does; htmx fires afterSwap for it.
    await page.locator('[sse-swap="facts"]').evaluate((el) => el.dispatchEvent(new CustomEvent("htmx:afterSwap", { bubbles: true, detail: { target: el, elt: el } })));
    release();
    await expect(field(page)).toHaveValue("lost?", live);
  });

  test("an empty, a long and a multi-line message are refused", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await send(page, "   ");
    await expect(page.locator("#chat-error")).toContainText("Enter a message to send");
    for (const [message, words] of [
      ["x".repeat(501), "at most 500 characters"],
      ["a\nb", "one line"],
      ["a\tb", "control character"],
    ] as const) {
      const res = await page.request.post("/worlds/base/chat", { form: { message } });
      expect(res.status()).toBe(400);
      expect(await res.text()).toContain(words);
    }
    expect(chatAudit(foreman)).toEqual([]);
  });

  test("a stopped server says so, and a message is not sent", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { running: false });
    await expect(page.locator("#chat-not-running")).toContainText("The server is not running, so no one can read chat.");
    await expect(page.locator("section.panel").getByRole("link", { name: "Go to the Server page" })).toHaveAttribute("href", "/");
    // While stopped the plate shows only that, with no log and no form (DESIGN 8.14).
    await expect(page.locator("#chat-panel")).toBeHidden();
    await expect(page.locator("section.panel .log-frame")).toBeHidden();
    // A message posted anyway is refused, and the refusal sums it up as a toast.
    const answer = await page.request.post("/worlds/base/chat", { form: { message: "hello" }, maxRedirects: 0 });
    expect(answer.status()).toBe(409);
    expect(await answer.text()).toContain("The game is not running, so the message was not sent.");
    expect(chatAudit(foreman)).toEqual([]);
    await checkPage(page);
  });

  // DESIGN 5, 8.14: when the game stops while the message field has focus,
  // the form goes, and focus goes to the page's heading, which says the game
  // stopped, not to the top of the page.
  test("focus goes to the heading when the game stops under the message field", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await field(page).focus();
    expect((await page.request.post("/worlds/base/stop", { form: { countdown: "0" }, maxRedirects: 0 })).status()).toBe(303);
    await expect(page.locator("#chat-not-running")).toBeVisible(live);
    await expect(page.locator("#chat-panel")).toBeHidden();
    await expect(page.locator("#control-heading")).toBeFocused();
  });

  // DESIGN 8.14: a message the game refuses (409) is not swapped in, so it
  // keeps no scroll: a later swap must not jump the page back to where it was
  // when the message was sent.
  test("a refused message keeps no scroll for a later swap", async ({ page, foreman, fakeGame }) => {
    await page.setViewportSize({ width: 390, height: 500 });
    await setUp(page, foreman, fakeGame!);
    await page.route("**/worlds/base/chat", (route) =>
      route.fulfill({
        status: 409,
        contentType: "text/html",
        body: `<div hx-swap-oob="afterbegin:#toasts"><div class="toast toast--error" data-toast><p class="toast__text"><strong>Error:</strong> <span data-toast-text>Refused.</span></p><button type="button" class="toast__close" aria-label="Close this message" data-toast-close></button></div></div>`,
      }),
    );
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: "instant" }));
    await field(page).fill("hello");
    await field(page).press("Enter");
    await expect(page.locator("#toasts .toast--error")).toBeVisible();
    const y = await page.evaluate(() => {
      window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
      return window.scrollY;
    });
    expect(y).toBeGreaterThan(0);
    // A new line, and a later swap of any live region (here the heading's
    // badge, as the stream sends it), leave the page where the person put it.
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await fakeGame!.call("/chat", { name: container, player: "alice", text: "a new line" });
    await expect(log(page)).toContainText("a new line", live);
    await page.evaluate(() => document.dispatchEvent(new CustomEvent("htmx:afterSettle", { bubbles: true })));
    expect(await page.evaluate(() => window.scrollY)).toBe(y);
  });

  test("the tab is translated", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await pickLanguage(page, "de");
    await page.goto("/chat");
    await expect(page.getByRole("log", { name: "Chatnachrichten" })).toBeVisible();
    await expect(page.getByLabel("Nachricht", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Senden" })).toBeVisible();
  });
});

test("with no world the Chat tab says there is none", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/chat");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Chat");
  await expect(page.getByText("No world is active yet")).toBeVisible();
  await expect(page.getByLabel("Message", { exact: true })).toHaveCount(0);
  await checkPage(page);
});

test("the Chat tab and its stream need a signed-in user", async ({ page }) => {
  for (const path of ["/chat", "/worlds/base/chat/events"]) {
    const res = await page.request.get(path, { maxRedirects: 0 });
    expect(res.status(), path).not.toBe(200);
  }
  const post = await page.request.post("/worlds/base/chat", { form: { message: "hi" }, maxRedirects: 0 });
  expect(post.status()).not.toBe(200);
});
