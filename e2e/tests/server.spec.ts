import { test, expect, checkPage, createAdmin, seedWorld, image21, inPlace, recordSaid, said, type Foreman, type FakeGame } from "./foreman.js";
import type { Page } from "@playwright/test";

// The Server page (SPEC 7, 8.1) against the fake game.

const container = "foreman-base";
// The monitor polls Docker every 5 seconds, so a change it has to
// notice can take that long to show.
const live = { timeout: 20_000 };

const badge = (page: Page) => page.locator("main h1 .state");

async function setUp(page: Page, f: Foreman, g: FakeGame, opts: { image?: boolean; fixture?: string; spaceAge?: boolean; mods?: Record<string, string> } = {}) {
  await createAdmin(page);
  seedWorld(f, { fixture: opts.fixture, spaceAge: opts.spaceAge, mods: opts.mods });
  if (opts.image ?? true) await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(badge(page)).toHaveText("Stopped", live);
}

async function start(page: Page) {
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/); // the toast drops ?result once shown
  await expect(badge(page)).toHaveText("Running", live);
}

// On a phone Force stop folds under the closed "Emergency actions" disclosure;
// on a wide screen the script has already opened it (DESIGN 7.5).
async function openEmergency(page: Page) {
  const emergency = page.locator("details.emergency");
  if (!(await emergency.evaluate((d) => (d as HTMLDetailsElement).open))) await emergency.locator("summary").click();
}

async function commands(g: FakeGame): Promise<string[]> {
  return (await g.state()).containers.find((c) => c.name === container)?.commands ?? [];
}

// Lets a post through to Foreman but holds its answer until the live stream
// has redrawn the element with this id, then gives the answer, or none.
async function answerAfterRedraw(page: Page, url: string, id: string, opts: { abort?: boolean } = {}) {
  await page.evaluate((id) => ((window as unknown as { __old: Element | null }).__old = document.getElementById(id)), id);
  await page.route(
    url,
    async (route) => {
      const answer = await route.fetch({ maxRedirects: 0 });
      await expect.poll(() => page.evaluate(() => !(window as unknown as { __old: Element }).__old.isConnected), live).toBe(true);
      if (opts.abort) await route.abort();
      else await route.fulfill({ response: answer });
    },
    { times: 1 },
  );
}

test.describe("with the fake game", () => {
  test.use({ fakeGameOn: true });

  // WCAG 2.1.2, 2.4.11: Emergency actions floats over the facts once open,
  // so like a menu it closes on Escape, giving focus back to its button, and
  // on a click outside it.
  test("Emergency actions closes on Escape and on a click outside", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    const emergency = page.locator("details.emergency");
    const summary = emergency.locator("> summary");
    await summary.click();
    await expect(emergency).toHaveJSProperty("open", true);
    await page.getByRole("link", { name: "Force stop" }).focus();
    await page.keyboard.press("Escape");
    await expect(emergency).toHaveJSProperty("open", false);
    await expect(summary).toBeFocused();
    await summary.click();
    await expect(emergency).toHaveJSProperty("open", true);
    await page.locator("main h1").click();
    await expect(emergency).toHaveJSProperty("open", false);
  });

  test("start, see a player join, then stop with a countdown", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    // A stopped world lists its save's players with nobody marked online (SPEC 8.1).
    const players = page.getByRole("region", { name: "Players", exact: true });
    await expect(players).toBeVisible();
    await checkPage(page);

    await start(page);
    await expect(players.locator(".badge--online")).toHaveCount(0);
    await fakeGame!.call("/join", { name: container, player: "alice" });
    // The list follows the game without a reload (SPEC 8.1, 16.3).
    await expect(page.locator("#pr-alice")).toBeVisible(live);
    await expect(page.getByRole("table")).toContainText("1 online");
    await checkPage(page);

    await page.getByRole("link", { name: "Stop server" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Stop Base");
    await expect(page.getByLabel("Countdown in seconds")).toHaveValue("60");
    await checkPage(page);
    await page.getByLabel("Countdown in seconds").fill("2");
    await page.getByRole("button", { name: "Stop server" }).click();
    await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/); // the toast drops ?result once shown
    await expect(badge(page)).toHaveText("Stopped", live);
    const sent = await commands(fakeGame!);
    expect(sent).toContain("The server will save and stop in 2 seconds.");
    expect(sent).toContain("/server-save");
    expect(foreman.logs()).not.toMatch(/"level":"ERROR"/);
  });

  test("a bad countdown is refused with the field's error", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await page.getByRole("link", { name: "Stop server" }).click();
    await page.getByLabel("Countdown in seconds").fill("900");
    await page.getByRole("button", { name: "Stop server" }).click();
    await expect(page.getByRole("heading", { name: /Fix this problem/ })).toBeVisible();
    await expect(page.locator("#countdown-error")).toHaveText("Error: Enter a whole number of seconds from 0 to 600");
    await expect(page.getByLabel("Countdown in seconds")).toHaveAttribute("aria-invalid", "true");
    await checkPage(page);
    await page.goto("/");
    await expect(badge(page)).toHaveText("Running");
  });

  test("a state change shows without a reload, and is announced", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await page.evaluate(() => ((window as unknown as { marker: number }).marker = 1));
    // The game is stopped from elsewhere, with the same session; this page
    // follows. A second tab would leave this one in the background, where
    // the browser stops checking it.
    const stopped = await page.request.post("/worlds/base/force-stop", { form: {}, maxRedirects: 0 });
    expect(stopped.status()).toBe(303);
    await expect(badge(page)).toHaveText("Stopped", live);
    await expect(page.locator("#announcer")).toHaveText("Server is now stopped");
    expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1);
    await expect(page.getByRole("button", { name: "Start server" })).toBeVisible();
  });

  test("restart", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    const creates = async () => (await fakeGame!.state()).calls.filter((c) => c.startsWith("POST ") && c.includes("/containers/create")).length;
    const before = await creates();
    await page.getByRole("link", { name: "Restart server" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Restart Base");
    await checkPage(page);
    await page.getByLabel("Countdown in seconds").fill("0");
    await page.getByRole("button", { name: "Restart server" }).click();
    await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/); // the toast drops ?result once shown
    // A fresh container for every start, running again.
    await expect.poll(creates, live).toBe(before + 1);
    await expect(badge(page)).toHaveText("Running", live);
    expect(await commands(fakeGame!)).toContain("/server-save");
  });

  test("forced stop has its own confirmation", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await openEmergency(page);
    await page.getByRole("link", { name: "Force stop" }).click();
    const confirm = page.locator("section.confirm");
    await expect(confirm).toContainText("Lose all progress since the last save");
    await expect(confirm.getByRole("button", { name: "Force stop" })).toHaveClass(/button--danger/);
    await checkPage(page);
    await confirm.getByRole("button", { name: "Force stop" }).click();
    await expect(badge(page)).toHaveText("Stopped", live);
    expect(await commands(fakeGame!)).not.toContain("/server-save");
  });

  test("a crash is shown", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await fakeGame!.call("/hold-restarts", { name: container, on: true });
    await fakeGame!.call("/crash", { name: container });
    await expect(badge(page)).toHaveText("Crashed", live);
    await expect(page.locator("main").getByText(/The game crashed/)).toBeVisible();
    await checkPage(page);
  });

  // SPEC 8.7, 8.9: a crash loop names the game's reason, links to the full
  // log, and says why a start would not run instead of offering Start server.
  test("a crash loop is stopped and shown with the game's reason", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await fakeGame!.call("/crash-loop", { name: container, on: true });
    await expect(badge(page)).toHaveText("Crash-looping", { timeout: 40_000 });
    const crash = page.locator(".message--warning").filter({ hasText: "crashed again and again, so Foreman stopped it" });
    await expect(crash).toBeVisible();
    await expect(page.locator("main pre")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Start server" })).toHaveCount(0);
    // Crash-looping shows once the crash-loop stop held, so no container is
    // up and Force stop has nothing to kill (SPEC 7.7, 8.9).
    await expect(page.locator("#act-force-stop")).toHaveCount(0);
    // One box says what happened and what to do; no second note repeats it (SPEC 17.9).
    await expect(crash).toContainText("then try to start it again");
    await expect(page.locator(".message--note")).toHaveCount(0);
    const retry = page.getByRole("button", { name: "Try to start again" });
    await expect(retry).toBeVisible();
    // The button keeps the actions' place, and the message grows under it,
    // never flush against it (DESIGN 6, rule 4).
    const noteRect = (await crash.boundingBox())!;
    const buttonRect = (await retry.boundingBox())!;
    expect(noteRect.y - (buttonRect.y + buttonRect.height)).toBeGreaterThanOrEqual(8);
    await checkPage(page);
    await expect(page.locator("#announcer")).toContainText("Start server is replaced by Try to start again");
    await crash.getByRole("link", { name: "Read the full log on the Console page" }).click();
    await expect(page).toHaveURL(/\/console/);
  });

  // SPEC 8.9: a blocked start can still be started by hand once fixed.
  test("Try to start again starts the world by hand", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await fakeGame!.call("/crash-loop", { name: container, on: true });
    await expect(badge(page)).toHaveText("Crash-looping", { timeout: 40_000 });
    await expect(page.locator("main .button--primary")).toHaveCount(0);
    await checkPage(page);
    await fakeGame!.call("/crash-loop", { name: container, on: false });
    await page.getByRole("button", { name: "Try to start again" }).click();
    await expect(badge(page)).toHaveText("Running", live);
    await expect(page.getByRole("button", { name: "Try to start again" })).toHaveCount(0);
  });

  // SPEC 7.4, 17.5: the refusal box is the confirmation for start anyway.
  test("a refused start lists the problems, and start anyway takes a snapshot first", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { fixture: "2.1.24-space-age-testmod.zip", spaceAge: true });
    await page.getByRole("button", { name: "Start server" }).click();
    // A refusal that offers a choice is a warning, not an error (DESIGN 7.3).
    const refusal = page.locator(".message--warning").filter({ hasText: "does not match the world" });
    await expect(refusal).toContainText("foreman-test", live);
    await expect(refusal.locator("p strong").first()).toHaveText("Warning:");
    await expect(refusal).toContainText("base.zip uses foreman-test, but this world has no file for it.");
    await expect(refusal).not.toContainText("removes everything");
    // The fix is the button; nothing sends the admin to the host's files (SPEC 9.8, 17.9).
    await expect(refusal.getByRole("link", { name: "Match the mods to the save" })).toBeVisible();
    await expect(refusal).not.toContainText("cannot add mods");
    await expect(refusal).not.toContainText("on the host");
    await expect(refusal).toContainText('labeled "Before start anyway"');
    await expect(refusal).toContainText("To undo, restore that snapshot from the Snapshots page.");
    await expect(badge(page)).toHaveText("Stopped");
    // The box alone leads: nothing tells the admin to fix the world first.
    await expect(page.locator("main")).not.toContainText("Fix the world first");
    await expect(page.getByRole("button", { name: "Try to start again" })).toHaveCount(0);
    await expect(page.locator(".message--note")).toHaveCount(0);
    // One reading width for all the text in the box.
    const widths = await refusal.locator("p:visible, li:visible").evaluateAll((els) => els.map((e) => e.getBoundingClientRect().right));
    expect(Math.max(...widths) - Math.min(...widths)).toBeLessThan(2);
    // Nothing was tried, so the list is titled "Start refused" and leaves out
    // the steps that never ran; the check reads Refused, styled as a warning
    // like the box.
    await expect(page.getByRole("heading", { name: "Start refused" })).toBeVisible();
    const steps = page.locator(".steps li");
    const check = steps.filter({ hasText: "Check the world" }).locator(".step-state");
    await expect(check).toHaveText("Refused");
    await expect(check).toHaveClass(/step-state--warning/);
    await expect(page.locator(".steps > li")).toHaveCount(1);
    await expect(page.locator(".steps")).not.toContainText("Skipped");
    await checkPage(page);

    await refusal.locator("summary", { hasText: "Or start anyway" }).click();
    await refusal.getByRole("button", { name: "Start anyway" }).click();
    await expect(badge(page)).toHaveText("Running", live);

    await page.goto("/worlds/base/snapshots");
    await expect(page.getByRole("table")).toContainText("Before start anyway");
  });

  // SPEC 7.4: mods made for another Factorio would stop the game from loading,
  // so the start is refused and cannot be started past.
  test("mods made for another Factorio refuse the start, with no Start anyway", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { mods: { "old-mod": "2.0", "older-mod": "1.1" } });
    await page.getByRole("button", { name: "Start server" }).click();
    const refusal = page.locator(".message--error").filter({ hasText: "cannot run in this game" });
    await expect(refusal).toContainText("Base cannot run on Factorio 2.1.24: 1 of its mods was made for Factorio 1.1, and the game refuses to load it: older-mod.", live);
    await expect(refusal).toContainText("1 of its mods was made for Factorio 2.0, and the game refuses to load it: old-mod.");
    await expect(refusal).toContainText("Update its mods to versions made for Factorio 2.1.");
    await expect(refusal).toContainText("Foreman did not start the game, because Base cannot run in this game:");
    await expect(refusal.getByRole("button", { name: "Start anyway" })).toHaveCount(0);
    await expect(badge(page)).toHaveText("Stopped");
    const check = page.locator(".steps li").filter({ hasText: "Check the world" }).locator(".step-state");
    await expect(check).toHaveText("Refused");
    await expect(check).toHaveClass(/step-state--failed/);
    // A start known to be refused is not offered as if it would run.
    await expect(page.getByRole("button", { name: "Start server" })).toHaveCount(0);
    await expect(page.locator(".message--note")).toContainText("Foreman refused the last start of Base");
    await expect(page.getByRole("button", { name: "Try to start again" })).toBeVisible();
    await checkPage(page);
  });

  // DESIGN 5: a live update never drops keyboard focus to the top of the page.
  test("focus stays on an action across a live update, or moves to the heading", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    const focused = () => page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName);

    // The crash notice is added, and Stop server stays: focus stays on it.
    await page.getByRole("link", { name: "Stop server" }).focus();
    await fakeGame!.call("/crash", { name: container });
    await expect(badge(page)).toHaveText("Crashed", live);
    await expect(page.locator("main").getByText(/The game crashed/)).toBeVisible();
    expect(await focused()).toBe("act-stop");

    // Force stop goes away with the game: focus moves to the section's heading.
    await openEmergency(page);
    await page.getByRole("link", { name: "Force stop" }).focus();
    expect((await page.request.post("/worlds/base/force-stop", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect(badge(page)).toHaveText("Stopped", live);
    await expect(page.getByRole("button", { name: "Start server" })).toBeVisible();
    expect(await focused()).toBe("control-heading");
  });

  // DESIGN 7.5: a failure that arrives live is read out, and the state
  // sentence is not said beside it.
  test("a failed start is announced", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { fixture: "2.1.24-space-age-testmod.zip", spaceAge: true });
    expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect(page.locator(".message--warning")).toContainText("does not match the world", live);
    await expect(page.locator("#announcer")).toHaveText(/^Warning: Foreman did not start the game, because the save that would load does not match the world/);
    await expect(page.locator("#announcer")).toContainText("You can start anyway; the choice is below.");
    await expect(page.locator("#announcer")).not.toContainText("Server is now");
  });

  // DESIGN 7.5: a refused action's error stays on the page, and a crash
  // after it is still read out.
  test("a crash is announced after a refused action", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect(page.locator(".message--error")).toBeVisible(live);
    await expect(page.locator("#announcer")).toHaveText(/^Error: /);
    await fakeGame!.call("/crash", { name: container });
    await expect(badge(page)).toHaveText("Crashed", live);
    await expect(page.locator("#announcer")).toHaveText("Server is now crashed");
  });

  // SPEC 17.1: the step list passes the checks while an operation runs.
  test("the step list of a stop in progress passes the page checks", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await fakeGame!.call("/save-hangs", { name: container, on: true });
    await page.getByRole("link", { name: "Stop server" }).click();
    await page.getByLabel("Countdown in seconds").fill("3");
    await page.getByRole("button", { name: "Stop server" }).click();
    const steps = page.getByRole("list").filter({ has: page.locator("[aria-current=step]") });
    await expect(page.getByRole("heading", { name: "Stopping the server" })).toBeVisible(live);
    await expect(steps).toBeVisible();
    await checkPage(page);
    // The countdown ends and the save hangs: still in progress.
    await expect(steps.locator("[aria-current=step]")).toContainText("Save the game", live);
    await checkPage(page);
    await openEmergency(page);
    await page.getByRole("link", { name: "Force stop" }).click();
    await page.locator("section.confirm").getByRole("button", { name: "Force stop" }).click();
    await expect(badge(page)).toHaveText("Stopped", live);
  });

  // A dropped live connection is said, not silent, and the note goes when
  // the page is live again.
  test("a dropped live connection shows a note until it reconnects", async ({ page, foreman, fakeGame }) => {
    // The stream cannot be reached, as while Foreman restarts.
    // The address may carry a query (the toasts the page was drawn with).
    const stream = /\/worlds\/base\/events(\?.*)?$/;
    await page.route(stream, (route) => route.fulfill({ status: 503, body: "" }));
    await setUp(page, foreman, fakeGame!);
    const note = page.locator("#live-lost");
    await expect(note).toHaveText("Note: Live updates stopped. Reload to see the current state.", live);
    await expect(page.locator("#announcer")).toHaveText("Live updates stopped. Reload to see the current state.");
    await checkPage(page);
    await page.unroute(stream);
    await expect(note).toHaveCount(0, { timeout: 60_000 });
    // Live again: a change shows without a reload.
    expect((await page.request.post("/worlds/base/start", { form: {}, maxRedirects: 0 })).status()).toBe(303);
    await expect(badge(page)).toHaveText("Running", live);
  });

  // SPEC 3.7: the page says the image is missing before any Start, names it,
  // and offers the download in place of Start; then the world is ready.
  test("a missing image is said before Start and downloaded as its own action", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!, { image: false });
    const control = page.locator("main [sse-swap=control]");
    await expect(control).toContainText(`Base runs on the game image ${image21}, which is not on this host, so it cannot start yet.`);
    await expect(control.getByRole("button", { name: "Start server" })).toHaveCount(0);
    await checkPage(page);
    await control.getByRole("button", { name: "Download game image" }).click();
    await expect(page.locator("#toasts .toast--success")).toContainText(`Downloaded ${image21}; Base is ready to start.`, live);
    await expect(control.getByRole("button", { name: "Download game image" })).toHaveCount(0);
    await expect.poll(async () => (await fakeGame!.state()).calls.some((c) => c.startsWith("POST ") && c.includes("/images/create")), live).toBe(true);
    await checkPage(page);
    await start(page);
  });

  // Start, Take snapshot and Cancel stop answer with this same page, so it
  // swaps in place: no reload, no history entry, each result's toast shows
  // once, and the live stream, connected again by the swap, keeps the page
  // current (DESIGN 6, "Toasts"; SPEC 16.3).
  test("Start, Take snapshot and Cancel stop swap the page in place, and live updates go on", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    const toast = (text: string) => page.locator("#toasts [data-toast]", { hasText: text });

    await inPlace(page, () => page.getByRole("button", { name: "Start server" }).click(), "Start");
    await expect(badge(page)).toHaveText("Running", live);
    await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/);
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await expect(page.locator("#pr-alice")).toBeVisible(live);

    await inPlace(page, () => page.getByRole("button", { name: "Take snapshot" }).click(), "Take snapshot");
    const taken = toast("Foreman took the snapshot");
    await expect(taken).toHaveCount(1, live);
    // Long enough for the new stream's first send, which must not repeat it.
    await page.waitForTimeout(1500);
    await expect(taken).toHaveCount(1);

    // The stop is asked on its own page, a full load; Cancel stop is back on this one.
    await page.getByRole("link", { name: "Stop server" }).click();
    await page.getByLabel("Countdown in seconds").fill("60");
    await page.getByRole("button", { name: "Stop server" }).click();
    const cancel = page.getByRole("button", { name: "Cancel stop" });
    await expect(cancel).toBeVisible(live);
    await inPlace(page, () => cancel.click(), "Cancel stop");
    const canceled = toast("The stop was canceled.");
    await expect(canceled).toHaveCount(1, live);
    await page.waitForTimeout(1500);
    await expect(canceled).toHaveCount(1);
    await expect(badge(page)).toHaveText("Running");
    await checkPage(page);
  });

  // The live stream can redraw the controls while a post from them runs, and
  // htmx's own events for that post then fire on a form no longer in the
  // page. The post still ends: "Working" is said only while it runs past a
  // second, a later slow post says it again, and focus goes to the heading
  // once the pressed button is disabled or gone (DESIGN 6, "Toasts"; DESIGN
  // 7.1; SPEC 16.3).
  test("a post whose controls the stream redraws still ends, and focus goes to the heading", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await answerAfterRedraw(page, "**/worlds/base/start", "act-start");
    await recordSaid(page);
    await inPlace(page, () => page.getByRole("button", { name: "Start server" }).click(), "Start");
    await expect(page.locator("#control-heading")).toBeFocused();
    await expect(badge(page)).toHaveText("Running", live);
    await recordSaid(page);
    await page.waitForTimeout(1500);
    expect(await said(page), "no Working once the answer is in").not.toContain("Working");

    let release = () => {};
    const held = new Promise<void>((done) => (release = done));
    await page.route("**/worlds/base/take-snapshot", async (route) => {
      await held;
      await route.continue();
    });
    await inPlace(page, async () => {
      await page.getByRole("button", { name: "Take snapshot" }).click();
      await expect.poll(() => said(page), { timeout: 5000 }).toContain("Working");
      release();
    }, "Take snapshot");
    await expect(page.locator("#toasts [data-toast]", { hasText: "Foreman took the snapshot" })).toHaveCount(1, live);
  });

  test("a post whose controls the stream redraws shows the error toast when its answer is lost", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await answerAfterRedraw(page, "**/worlds/base/start", "act-start", { abort: true });
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(page.locator("#toasts > .toast--error")).toHaveText("Error: Foreman's answer did not arrive. Reload the page to see whether the change was made.");
    await expect(page.locator("#alerts")).toContainText("Foreman's answer did not arrive.");
    // The start went on, and the page follows it live.
    await expect(badge(page)).toHaveText("Running", live);
  });

  // Cancel stop answers once its action ends, so the old page's stream can
  // show its result first. The answer draws the same toast; the one showing
  // stays, in the answer's place, and is not read out again (DESIGN 6,
  // "Toasts").
  test("a result the stream showed during the post is not shown or read twice", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    // With a player on, the stop counts down, so it can be canceled.
    await fakeGame!.call("/join", { name: container, player: "alice" });
    await expect(page.locator("#pr-alice")).toBeVisible(live);
    await page.getByRole("link", { name: "Stop server" }).click();
    await page.getByLabel("Countdown in seconds").fill("60");
    await page.getByRole("button", { name: "Stop server" }).click();
    const cancel = page.getByRole("button", { name: "Cancel stop" });
    await expect(cancel).toBeVisible(live);
    const canceled = page.locator("#toasts [data-toast]", { hasText: "The stop was canceled." });
    await page.route(
      "**/worlds/base/cancel-stop",
      async (route) => {
        const answer = await route.fetch({ maxRedirects: 0 });
        await expect(canceled).toHaveCount(1, live);
        await expect(page.locator("#announcer")).toContainText("The stop was canceled.");
        await canceled.evaluate((t) => ((t as unknown as { __first: boolean }).__first = true));
        await recordSaid(page);
        await route.fulfill({ response: answer });
      },
      { times: 1 },
    );
    await inPlace(page, () => cancel.click(), "Cancel stop");
    await expect(canceled).toHaveCount(1);
    expect(await canceled.evaluate((t) => (t as unknown as { __first?: boolean }).__first), "the toast showing stays").toBe(true);
    await page.waitForTimeout(500);
    expect((await said(page)).join(" "), "not read out again").not.toContain("The stop was canceled.");
  });

  test("a snapshot of a running world saves first, and a restore stops and starts it", async ({ page, foreman, fakeGame }) => {
    await setUp(page, foreman, fakeGame!);
    await start(page);
    await page.goto("/worlds/base/snapshots");
    await page.getByLabel(/Label/).fill("While running");
    await page.getByRole("button", { name: "Take snapshot" }).click();
    await expect(page.locator("main").getByText('Foreman took the snapshot "While running".')).toBeVisible();
    expect(await commands(fakeGame!)).toContain("/server-save");

    await page.getByRole("link", { name: /^Restore/ }).first().click();
    await expect(page.getByLabel("Countdown in seconds")).toBeVisible();
    await expect(page.locator("section.confirm")).toContainText("Start the game again");
    await checkPage(page);
    // A Server page already open hears the restore finish. The page the
    // form lands on may load after it finished; it then shows the message
    // but reads nothing out, since a first load is never announced
    // (DESIGN 7.5). The running state's own sentence can follow at once,
    // so every sentence is kept, not only the last.
    const watcher = await page.context().newPage();
    await watcher.goto("/");
    await expect(badge(watcher)).toHaveText("Running", live);
    await watcher.evaluate(() => {
      const seen: string[] = [];
      (window as unknown as { seen: string[] }).seen = seen;
      const a = document.getElementById("announcer")!;
      new MutationObserver(() => { if (a.textContent) seen.push(a.textContent); }).observe(a, { childList: true, characterData: true, subtree: true });
    });
    await page.getByLabel("Countdown in seconds").fill("0");
    await page.getByRole("button", { name: "Restore snapshot" }).click();
    await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/); // the toast drops ?result once shown
    await expect(page.locator("#toasts .toast--success")).toContainText("The world is restored", live);
    // The other page hears it from its toast (DESIGN 6).
    await expect.poll(() => watcher.evaluate(() => (window as unknown as { seen: string[] }).seen.some((s) => s.includes("The world is restored."))), live).toBe(true);
    await watcher.close();
    await expect(badge(page)).toHaveText("Running", live);
    await checkPage(page);
  });
});

test.describe("with Docker unreachable", () => {
  test.use({ foremanEnv: { DOCKER_HOST: "unix:///nonexistent/docker.sock" } });

  test("the page says Unknown and why, and offers no action", async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    await page.goto("/");
    await expect(badge(page)).toHaveText("Unknown", live);
    await expect(page.locator("main [sse-swap=facts]")).toContainText("Foreman cannot reach Docker");
    await expect(page.getByRole("button", { name: "Start server" })).toHaveCount(0);
    await expect(page.locator("main").getByText("Foreman cannot start or stop the game until it can ask Docker about it.")).toBeVisible();
    await checkPage(page);
  });
});

// SPEC 17.9, DESIGN "Empty states": with no world, the Server page names
// Generate and offers it as the first control, then Import, which also
// takes an uploaded save.
test("with no world the Server page offers Generate, then Import", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/");
  await expect(page.getByText("Generate a new world, or import one or upload a save")).toBeVisible();
  const actions = page.locator("section[aria-labelledby='none-heading'] .actions a");
  await expect(actions).toHaveText(["Generate a world", "Import a world"]);
  await expect(actions.first()).toHaveAttribute("href", "/generate");
  await expect(actions.last()).toHaveAttribute("href", "/import");
  await checkPage(page);
});
