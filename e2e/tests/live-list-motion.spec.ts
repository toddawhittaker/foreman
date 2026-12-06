import { test, expect, checkPage, createAdmin, seedWorld, image21, live, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { mkdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// DESIGN 6, Motion; decision (2026-11-29): a list that changes in place eases
// what it shifts, and that holds for the lists a live update swaps too: the
// Server page's players and newest snapshots (server-sent events) and the
// players on the world's Overview (a poll). The rows after the change slide
// with a transform only, a new row fades and slides in, one that goes fades
// out, all over 330 ms; under reduced motion it lands at once. A live update
// never moves focus nor scrolls the window. The projects run each case in
// both themes, at desktop and at 320 px.
test.use({ fakeGameOn: true });

const container = "foreman-base";
const hour = 3600 * 60; // game ticks in an hour

// A players.json that counts as current for the save base loads (SPEC 8.14).
function writeRecord(f: Foreman, players: { name: string; hours: number }[]) {
  const dir = join(f.dataDir, "worlds", "base");
  const st = statSync(join(dir, "saves", "base.zip"), { bigint: true });
  const ms = Number(st.mtimeNs / 1_000_000n);
  const frac = String(st.mtimeNs % 1_000_000_000n).padStart(9, "0").replace(/0+$/, "");
  const modified = new Date(ms).toISOString().replace(/\.\d+Z$/, frac ? `.${frac}Z` : "Z");
  const now = new Date().toISOString();
  writeFileSync(
    join(dir, "players.json"),
    JSON.stringify({
      format_version: 1,
      basis: { save: "base.zip", size: Number(st.size), modified },
      as_of: now,
      seed: { at: now, save: "base.zip", game_version: "2.1.24", result: "ok" },
      tracked_since: now,
      inexact: false,
      game_ticks: players.reduce((n, p) => n + p.hours * hour, 0),
      players: players.map((p) => ({ name: p.name, seeded_ticks: p.hours * hour, tracked_ms: 0, last_seen: "2026-11-21T12:00:00Z" })),
    }),
  );
}

type Result = {
  scripted: number;
  durations: number[];
  moved: string[];
  unkeyed: string[];
  eased: string[];
  came: string[];
  gone: string[];
  ghosts: number;
  ghostsHidden: boolean;
  held: string[];
  heldMoves: boolean;
  focusKept: boolean;
  scrollKept: boolean;
  left: number;
  ghostsLeft: number;
  transforms: string[];
};

// Arms a watch on the next swap of one live list that leaves ready showing:
// sse names the region's event, target the id a poll swaps. It reads which
// parts animate in the same task as the swap, then, once every slide has
// had time to end and none runs, where each part ends. Read the result with seen().
async function watch(page: Page, on: { sse?: string; target?: string }, parts: string, ready: string) {
  await page.evaluate(
    ({ on, parts, ready }) => {
      const tracked = () =>
        [...document.querySelectorAll<HTMLElement>(parts)].filter((el) => {
          const r = el.getBoundingClientRect();
          return (r.width || r.height) && !el.matches(".visually-hidden") && !el.closest("[data-ghost]");
        });
      const own = (el: HTMLElement) => el.dataset.flip || el.id;
      const key = (el: HTMLElement, all: HTMLElement[]) => {
        const path = [own(el)];
        for (let up = el.parentElement; up; up = up.parentElement) if (all.includes(up)) path.unshift(own(up));
        return path.join("/");
      };
      const boxes = () => {
        const all = tracked();
        return new Map(all.map((el) => [key(el, all), el.getBoundingClientRect()]));
      };
      const mine = (e: Event) => {
        const ev = e as CustomEvent;
        return on.sse ? (ev.target as Element | null)?.getAttribute?.("sse-swap") === on.sse : ev.detail?.target?.id === on.target;
      };
      const w = window as unknown as { motion: Promise<unknown> };
      w.motion = new Promise((resolve) => {
        let before: Map<string, DOMRect> | null = null;
        let unkeyed: string[] = [];
        let focus0: Element | null = null;
        let y0 = 0;
        document.addEventListener(on.sse ? "htmx:sseBeforeMessage" : "htmx:beforeSwap", (e) => {
          if (!mine(e) || document.querySelector(ready)) return;
          before = boxes();
          unkeyed = tracked()
            .filter((el) => !own(el))
            .map((el) => el.outerHTML.slice(0, 80));
          focus0 = document.activeElement;
          y0 = scrollY;
        });
        window.addEventListener(on.sse ? "htmx:sseMessage" : "htmx:afterSwap", async function seen(e) {
          if (!mine(e) || !before || !document.querySelector(ready)) return;
          window.removeEventListener(on.sse ? "htmx:sseMessage" : "htmx:afterSwap", seen);
          const was = before;
          const running = document.getAnimations().filter((a) => a.constructor === Animation);
          const targets = running.map((a) => (a.effect as KeyframeEffect).target as HTMLElement);
          const now = tracked();
          const eased = now.filter((el) => targets.includes(el)).map((el) => key(el, now));
          unkeyed.push(...now.filter((el) => !own(el)).map((el) => el.outerHTML.slice(0, 80)));
          const ghostEls = [...document.querySelectorAll<HTMLElement>("[data-ghost]")];
          const ghostsHidden = ghostEls.every((g) => g.getAttribute("aria-hidden") === "true" && g.inert);
          const focus = document.activeElement;
          const holders = now.filter((el) => focus && focus !== document.body && el.contains(focus));
          const focusKept = focus === focus0;
          // Then until no slide runs: on a busy machine one may still run
          // 500 ms after the swap. One that never ends is still running at
          // the cap, and left says so.
          await new Promise((r) => setTimeout(r, 500));
          for (const t = performance.now(); performance.now() - t < 2000 && document.getAnimations().some((a) => a.constructor === Animation); ) await new Promise(requestAnimationFrame);
          const scrollKept = Math.abs(scrollY - y0) < 0.5;
          const after = boxes();
          const near = (a: DOMRect, b: DOMRect) => Math.abs(a.left - b.left) < 0.5 && Math.abs(a.top - b.top) < 0.5;
          const moved: string[] = [];
          const came: string[] = [];
          for (const [k, r] of after) {
            const old = was.get(k);
            const outer = [...after.keys()].find((o) => o !== k && k.startsWith(o + "/") && (!was.has(o) || !near(was.get(o)!, after.get(o)!)));
            if (outer) continue;
            if (!old) came.push(k);
            else if (!near(old, r)) moved.push(k);
          }
          const gone = [...was.keys()].filter((k) => !after.has(k) && ![...was.keys()].some((o) => o !== k && k.startsWith(o + "/") && !after.has(o)));
          resolve({
            scripted: running.length,
            durations: running.map((a) => (a.effect as KeyframeEffect).getTiming().duration as number),
            moved,
            unkeyed,
            eased,
            came,
            gone,
            ghosts: ghostEls.length,
            ghostsHidden,
            held: holders.map((el) => key(el, now)),
            heldMoves: holders.some((el) => targets.includes(el)),
            focusKept,
            scrollKept,
            left: document.getAnimations().filter((a) => a.constructor === Animation).length,
            ghostsLeft: document.querySelectorAll("[data-ghost]").length,
            transforms: tracked().map((el) => getComputedStyle(el).transform),
          });
        });
      });
    },
    { on, parts, ready },
  );
}

const seen = (page: Page) => page.evaluate(() => (window as unknown as { motion: Promise<Result> }).motion);

function expectEased(r: Result, label: string) {
  expect(r.unkeyed, `${label}: parts with no key`).toEqual([]);
  expect(r.moved.length + r.came.length + r.gone.length, `${label}: something moved`).toBeGreaterThan(0);
  for (const k of [...r.moved, ...r.came]) {
    if (r.held.includes(k)) continue;
    expect(r.eased, `${label}: ${k} jumped`).toContain(k);
  }
  if (r.gone.length) expect(r.ghosts, `${label}: ${r.gone.join(", ")} went at once`).toBeGreaterThan(0);
  expect(r.ghostsHidden, `${label}: a ghost is not inert and hidden`).toBe(true);
  for (const d of r.durations) expect(d, label).toBe(330);
  expect(r.heldMoves, `${label}: the part holding focus (${r.held}) slides`).toBe(false);
  expect(r.focusKept, `${label}: the update moved focus`).toBe(true);
  expect(r.scrollKept, `${label}: the update scrolled the window`).toBe(true);
  expect(r.left, label).toBe(0);
  expect(r.ghostsLeft, label).toBe(0);
  for (const t of r.transforms) expect(t, label).toBe("none");
}

function expectAtOnce(r: Result, label: string) {
  expect(r.scripted, label).toBe(0);
  expect(r.ghosts, label).toBe(0);
  expect(r.eased, label).toEqual([]);
  expect(r.focusKept, `${label}: the update moved focus`).toBe(true);
  expect(r.scrollKept, `${label}: the update scrolled the window`).toBe(true);
}

// The parts of each list as listmotion.js keys them.
const playerParts = "#server-players > *, #server-players-table tbody > tr";
const snapParts = "#server-snaps > *, .recent-snaps__list > li";
const overviewParts = "#save-players > *, #save-players-table tbody > tr";

async function setUp(page: Page, f: Foreman, players: { name: string; hours: number }[]) {
  await createAdmin(page);
  seedWorld(f, {});
  writeRecord(f, players);
}

async function startServer(page: Page) {
  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
}

for (const reduced of [false, true]) {
  const how = reduced ? "under reduced motion lands at once" : "eases what it moves";
  const check = reduced ? expectAtOnce : expectEased;

  test(`the Server page's players ${how} when a player joins and leaves`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await setUp(page, foreman, [
      { name: "carol", hours: 2 },
      { name: "bob", hours: 5 },
    ]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    const rows = page.locator("#server-players-table tbody tr");
    await expect(rows).toHaveCount(2, live);
    await expect(rows.nth(0)).toContainText("bob");

    // carol comes online and goes first: bob slides down under her.
    await watch(page, { sse: "players" }, playerParts, "#server-players-table tbody tr:first-child .badge--online");
    await fakeGame!.call("/join", { name: container, player: "carol" });
    const joined = await seen(page);
    check(joined, "join");
    if (!reduced) expect(joined.moved.join(" "), "bob slides").toMatch(/bob/);
    await expect(rows.nth(0)).toContainText("carol");

    // carol leaves and sorts back under bob.
    await watch(page, { sse: "players" }, playerParts, "#server-players-table tbody:not(:has(.badge--online))");
    await fakeGame!.call("/leave", { name: container, player: "carol" });
    const left = await seen(page);
    check(left, "leave");
    if (!reduced) expect(left.moved.join(" "), "bob slides back").toMatch(/bob/);
    await expect(rows.nth(1)).toContainText("carol");
    await checkPage(page);
  });

  test(`the Server page's snapshots ${how} when a snapshot is taken`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await setUp(page, foreman, []);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await page.goto("/");
    const items = page.locator(".recent-snaps__list > li");
    const other = await page.context().newPage();
    await other.goto("/worlds/base/snapshots");
    const take = async (label: string) => {
      await other.getByLabel("Label (optional)").fill(label);
      await other.getByRole("button", { name: "Take snapshot" }).click();
      await expect(other.locator("#toasts").getByText(`Done: Foreman took the snapshot "${label}".`)).toBeVisible(live);
    };

    // The first replaces the empty state.
    await watch(page, { sse: "snaps" }, snapParts, ".recent-snaps__list > li");
    await take("First");
    check(await seen(page), "first snapshot");
    await expect(items).toHaveCount(1);

    // The second comes in at the top, and the first slides down under it.
    await watch(page, { sse: "snaps" }, snapParts, ".recent-snaps__list > li:nth-child(2)");
    await take("Second");
    const second = await seen(page);
    check(second, "second snapshot");
    if (!reduced) expect(second.came.length, "the new snapshot fades in").toBeGreaterThan(0);
    if (!reduced) expect(second.moved.length, "the older snapshot slides").toBeGreaterThan(0);
    await expect(items.nth(0)).toContainText("Second");
    await other.close();
    await checkPage(page);
  });

  test(`the Overview players ${how} when a player joins`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await setUp(page, foreman, [{ name: "alice", hours: 5 }]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await page.goto("/worlds/base");
    const rows = page.locator("#save-players-table tbody tr");
    await expect(rows).toHaveCount(1, live);

    // The poll brings the newcomer in; alice's row moves to make room.
    await watch(page, { target: "save-players" }, overviewParts, "#save-players-table tbody tr:nth-child(2)");
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await seen(page);
    check(r, "join");
    if (!reduced) expect(r.eased.join(" "), "the newcomer's row fades in").toMatch(/newcomer/);
    await expect(rows).toHaveCount(2);
    await checkPage(page);
  });
}

// A live update (no control in use) with focus inside a list: the row that
// holds focus slides with its neighbours instead of jumping, so no row is
// drawn over it while they slide; focus itself never moves.
//
// Online players sort by how long they have been on, so a later joiner always
// lands below an earlier one, and a row never arrives above one that is on.
// The row above leaves instead: carol, on first, goes off and sorts last
// (she has the least play time), so bob's row under her moves up. Her row
// stays, as an offline player's (SPEC 8.14), so the update to wait for is
// the one that takes her Online chip away.
const carolOnline = '#server-players-table tbody tr[data-flip="carol"] .badge--online';
async function twoOnline(page: Page, f: Foreman, fakeGame: { call(path: string, body: object): Promise<unknown> }, others: { name: string; hours: number }[]) {
  await setUp(page, f, [...others, { name: "carol", hours: 0.1 }]);
  await fakeGame.call("/image", { ref: image21, on: true });
  await startServer(page);
  await fakeGame.call("/join", { name: container, player: "carol" });
  await fakeGame.call("/join", { name: container, player: "bob" });
  const rows = page.locator("#server-players-table tbody tr");
  await expect(rows.nth(0).locator(".badge--online")).toBeVisible(live);
  await expect(rows.nth(1).locator(".badge--online")).toBeVisible(live);
  await expect(rows.nth(0)).toContainText("carol");
  await expect(rows.nth(1)).toContainText("bob");
  const bob = page.locator("#ps-bob");
  await bob.focus();
  await expect(bob).toBeFocused();
  // Both joins have settled, so the rows are where they will stay.
  await page.waitForFunction(() => document.getAnimations().length === 0);
  return { rows, bob };
}

test("the Server page's players: a live update with focus in a row slides that row with its neighbours", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  const { rows, bob } = await twoOnline(page, foreman, fakeGame!, [
    { name: "dave", hours: 5 },
    { name: "erin", hours: 4 },
  ]);
  await page.evaluate((carolOnline) => {
    const w = window as unknown as { slide: Promise<{ eased: string[]; worst: number; frames: number }> };
    w.slide = new Promise((resolve) => {
      const rowEls = () => [...document.querySelectorAll<HTMLElement>("#server-players-table tbody tr[data-flip]")];
      window.addEventListener("htmx:sseMessage", function seen(e) {
        if ((e.target as Element).getAttribute("sse-swap") !== "players" || document.querySelector(carolOnline)) return;
        window.removeEventListener("htmx:sseMessage", seen);
        const eased = document
          .getAnimations()
          .map((a) => (a.effect as KeyframeEffect).target as HTMLElement)
          .filter((el) => el.matches("tr[data-flip]") && !el.closest("[data-ghost]"))
          .map((el) => el.dataset.flip!);
        // The rows that stay (all but carol, whose row changes place) keep their order and never meet.
        const t0 = performance.now();
        let worst = 0;
        let frames = 0;
        const sample = () => {
          const all = rowEls().filter((r) => r.dataset.flip !== "carol" && !r.closest("[data-ghost]"));
          for (const [i, r] of all.entries()) {
            const a = r.getBoundingClientRect();
            for (const o of all.slice(i + 1)) {
              const b = o.getBoundingClientRect();
              const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
              const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
              if (w > 1 && h > 1) worst = Math.max(worst, h);
            }
          }
          frames++;
          if (performance.now() - t0 < 450) requestAnimationFrame(sample);
          else resolve({ eased, worst, frames });
        };
        sample();
      });
    });
  }, carolOnline);
  await fakeGame!.call("/leave", { name: container, player: "carol" });
  const r = await page.evaluate(() => (window as unknown as { slide: Promise<{ eased: string[]; worst: number; frames: number }> }).slide);
  await expect(rows.nth(0)).toContainText("bob");
  expect(r.frames, "the slide was watched").toBeGreaterThan(5);
  expect(r.eased, "bob's row, which holds focus, slides with the rest").toEqual(expect.arrayContaining(["bob", "dave", "erin"]));
  expect(r.worst, "a row is drawn over another that stays").toBe(0);
  await expect(bob).toBeFocused();
  await checkPage(page);
});

// A row of a table fades out in its table's tbody, so the table's own cell
// styles reach it; when the table itself goes, its rows leave no ghost.
async function watchGhosts(page: Page, gone: string) {
  await page.evaluate((gone) => {
    const w = window as unknown as { ghosts: Promise<{ rows: string[]; stray: number }> };
    w.ghosts = new Promise((resolve) => {
      window.addEventListener("htmx:sseMessage", function seen(e) {
        if ((e.target as Element).getAttribute("sse-swap") !== "players" || document.querySelector(gone)) return;
        window.removeEventListener("htmx:sseMessage", seen);
        const ghosts = [...document.querySelectorAll<HTMLElement>("[data-ghost]")].filter((g) => g.tagName === "TR");
        resolve({ rows: ghosts.map((g) => g.parentElement!.tagName), stray: ghosts.filter((g) => !g.closest("table")).length });
      });
    });
  }, gone);
}
const ghosts = (page: Page) => page.evaluate(() => (window as unknown as { ghosts: Promise<{ rows: string[]; stray: number }> }).ghosts);

test("the Server page's players: a row pushed off the list fades out inside the table's tbody", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  // Ten players are listed at most: when one comes online, the last one is pushed off.
  await setUp(page, foreman, Array.from({ length: 10 }, (_, i) => ({ name: `p${i}`, hours: 10 - i })));
  await fakeGame!.call("/image", { ref: image21, on: true });
  await startServer(page);
  await expect(page.locator("#server-players-table tbody tr")).toHaveCount(10, live);
  // The in-place Start swapped in a new stream, whose opening players
  // message may still be on its way; the join's message is the one that
  // pushes p9 off.
  await watchGhosts(page, '#server-players-table tbody > tr[data-flip="p9"]:not([data-ghost])');
  await fakeGame!.call("/join", { name: container, player: "newcomer" });
  const r = await ghosts(page);
  expect(r.stray, "a row's ghost is drawn outside a table").toBe(0);
  expect(r.rows, "the row's ghost sits in the table's tbody").toEqual(["TBODY"]);
  await checkPage(page);
});

// Scroll anchoring: with the list's top above the window's, a live swap must
// not make rows that stay where they showed slide. (Chrome moves the window by
// the height of the list itself while htmx has both the old and the new rows
// in; the rows then are not where they showed, and listmotion.js counts that
// scroll as the page's own, so nothing slides for it.)
test("the Server page's players: a live update with the list above the window top eases only what moves", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  test.skip((page.viewportSize()?.width ?? 0) > 400, "the list starts above the window top only at phone width");
  const { bob } = await twoOnline(page, foreman, fakeGame!, Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: i + 1 })));
  // The table's top goes above the window's, bob's row still shows.
  await page.evaluate(() => {
    const t = document.querySelector("#server-players-table tbody")!.getBoundingClientRect();
    scrollBy({ top: t.top + 40, behavior: "instant" });
  });
  await page.evaluate((carolOnline) => {
    const w = window as unknown as { still: Promise<{ slid: string[]; scrolled: number }> };
    w.still = new Promise((resolve) => {
      let top = new Map<string, number>();
      let y = 0;
      const rowEls = () => [...document.querySelectorAll<HTMLElement>("#server-players-table tbody tr[data-flip]")];
      document.addEventListener("htmx:sseBeforeMessage", (e) => {
        if ((e.target as Element).getAttribute("sse-swap") !== "players") return;
        top = new Map(rowEls().map((r) => [r.dataset.flip!, r.getBoundingClientRect().top]));
        y = scrollY;
      });
      window.addEventListener("htmx:sseMessage", function seen(e) {
        if ((e.target as Element).getAttribute("sse-swap") !== "players" || !top.size || document.querySelector(carolOnline)) return;
        window.removeEventListener("htmx:sseMessage", seen);
        const slid: string[] = [];
        for (const r of rowEls()) {
          const old = top.get(r.dataset.flip!);
          const a = r.getAnimations()[0];
          if (old === undefined || !a) continue;
          // Where the row is laid out: where it is drawn less the start of its slide.
          const from = String((a.effect as KeyframeEffect).getKeyframes()[0].transform);
          const dy = Number(/translate\([^,]+,\s*(-?[\d.]+)px/.exec(from)?.[1] ?? 0);
          if (Math.abs(r.getBoundingClientRect().top - dy - old) < 0.5) slid.push(r.dataset.flip!);
        }
        resolve({ slid, scrolled: scrollY - y });
      });
    });
  }, carolOnline);
  await fakeGame!.call("/leave", { name: container, player: "carol" });
  const r = await page.evaluate(() => (window as unknown as { still: Promise<{ slid: string[]; scrolled: number }> }).still);
  expect(r.slid, `rows that stayed where they showed slid (the window scrolled ${r.scrolled}px)`).toEqual([]);
  await expect(bob).toBeFocused();
  await checkPage(page);
});

// A live update to a list whose top is above the window's keeps what the
// window shows where it was: the browser's scroll anchoring would hold an old
// row while htmx has the old and new rows in, then jump when they go
// (DESIGN 6, Motion). listmotion.js scrolls the window by what the list grew
// or shrank instead, so the row at the window's top stays, with motion and
// without, at desktop and at 320 px; focus stays where it was.
type Kept = { key: string; moved: number; scrolled: number };

// Arms a watch on the next swap of the live list root (sse names its event)
// that leaves ready showing: the part of the list at the window's top is
// found by its key before the swap and measured again once all has settled.
async function watchTop(page: Page, root: string, sse: string, ready: string) {
  await page.evaluate(
    ({ root, sse, ready }) => {
      const w = window as unknown as { kept: Promise<Kept> };
      w.kept = new Promise((resolve) => {
        let key = "";
        let top = 0;
        let y = 0;
        const find = () => document.querySelector<HTMLElement>(`${root} [data-flip="${CSS.escape(key)}"]:not([data-ghost])`);
        document.addEventListener("htmx:sseBeforeMessage", (e) => {
          if ((e.target as Element).getAttribute("sse-swap") !== sse || document.querySelector(ready)) return;
          const list = document.querySelector(root)!.getBoundingClientRect();
          const at = document.elementFromPoint(list.left + list.width / 2, 2)?.closest<HTMLElement>(`${root} [data-flip]`);
          key = at?.dataset.flip ?? "";
          top = at ? at.getBoundingClientRect().top : 0;
          y = scrollY;
        });
        window.addEventListener("htmx:sseMessage", async function seen(e) {
          if ((e.target as Element).getAttribute("sse-swap") !== sse || !key || !document.querySelector(ready)) return;
          window.removeEventListener("htmx:sseMessage", seen);
          // Where it ends, once no slide runs.
          await new Promise((r) => setTimeout(r, 600));
          for (const t = performance.now(); performance.now() - t < 2000 && document.getAnimations().some((a) => a.constructor === Animation); ) await new Promise(requestAnimationFrame);
          const el = find();
          resolve({ key, moved: el ? el.getBoundingClientRect().top - top : NaN, scrolled: scrollY - y });
        });
      });
    },
    { root, sse, ready },
  );
}
const kept = (page: Page) => page.evaluate(() => (window as unknown as { kept: Promise<Kept> }).kept);

// Scrolls the window so its top falls 2 px into the part of the list the
// selector names, so the list's top is above the window's.
async function topAt(page: Page, part: string) {
  await page.locator(part).evaluate((el) => scrollBy({ top: el.getBoundingClientRect().top + 2, behavior: "instant" }));
  const r = await page.locator(part).evaluate((el) => el.getBoundingClientRect().top);
  expect(Math.abs(r + 2), `the window cannot scroll ${part} to its top`).toBeLessThan(1);
}

for (const reduced of [false, true]) {
  const how = reduced ? " under reduced motion" : "";

  test(`the Server page's players${how}: a join with the list above the window top keeps the window still`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, [{ name: "bob", hours: 20 }, ...Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: 10 - i }))]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await fakeGame!.call("/join", { name: container, player: "bob" });
    const rows = page.locator("#server-players-table tbody tr");
    await expect(rows.nth(0).locator(".badge--online")).toBeVisible(live);
    await page.waitForFunction(() => document.getAnimations().length === 0);
    const bob = page.locator("#ps-bob");
    await bob.focus();
    // bob, p0, p1, then p2 at the window's top; the newcomer comes in under bob.
    await topAt(page, '#server-players-table tbody tr[data-flip="p2"]');
    await watchTop(page, "#server-players", "players", '#server-players [data-flip="newcomer"]');
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await kept(page);
    expect(r.key).toBe("p2");
    if ((page.viewportSize()?.width ?? 0) >= 1024) {
      // In two columns the snapshots show beside the rows, and a scroll would
      // move them, so the window stays and the rows under the newcomer slide.
      expect(r.scrolled, "the window scrolled").toBe(0);
      expect(r.moved, "p2 makes room under the newcomer").toBeGreaterThan(10);
    } else {
      expect(Math.abs(r.moved), `p2 moved ${r.moved}px in the window (it scrolled ${r.scrolled}px)`).toBeLessThan(1);
    }
    await expect(bob).toBeFocused();
    await checkPage(page);
  });

  test(`the Server page's snapshots${how}: a delete with the list above the window top keeps the window still`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, []);
    await fakeGame!.call("/image", { ref: image21, on: true });
    const other = await page.context().newPage();
    await other.goto("/worlds/base/snapshots");
    for (const label of ["First", "Second", "Third"]) {
      await other.getByLabel("Label (optional)").fill(label);
      await other.getByRole("button", { name: "Take snapshot" }).click();
      await expect(other.locator("#toasts").getByText(`Done: Foreman took the snapshot "${label}".`)).toBeVisible(live);
    }
    await page.goto("/");
    const items = page.locator(".recent-snaps__list > li");
    await expect(items).toHaveCount(3);
    const focused = page.locator("#act-recent-snapshots");
    await focused.focus();
    // Third is the newest, at the list's top and above the window's; Second is at the window's top.
    await topAt(page, ".recent-snaps__list > li:nth-child(2)");
    await watchTop(page, "#server-snaps", "snaps", ".recent-snaps__list:not(:has(> li:nth-child(3)))");
    await other.getByRole("link", { name: /^Delete Third/ }).click();
    await other.getByRole("button", { name: "Delete snapshot" }).click();
    const r = await kept(page);
    expect(r.moved, `${r.key} moved in the window (it scrolled ${r.scrolled}px)`).toBeGreaterThan(-1);
    expect(r.moved, `${r.key} moved in the window (it scrolled ${r.scrolled}px)`).toBeLessThan(1);
    await expect(focused).toBeFocused();
    await other.close();
    await checkPage(page);
  });
}

// What the window shows stays still under a live update elsewhere: the first
// row of the list in the window that is still there holds its place, else
// the first thing after the list that shows (DESIGN 6, Motion). Each probe is
// measured just before the swap and again once all has settled.
type Still = { moved: Record<string, number>; scrolled: number };

async function watchStill(page: Page, sse: string, ready: string, probes: string[]) {
  await page.evaluate(
    ({ sse, ready, probes }) => {
      const w = window as unknown as { held: Promise<Still> };
      w.held = new Promise((resolve) => {
        let tops: (number | null)[] = [];
        let y = 0;
        const top = (s: string) => {
          const el = document.querySelector(`${s}:not([data-ghost])`);
          return el ? el.getBoundingClientRect().top : null;
        };
        document.addEventListener("htmx:sseBeforeMessage", (e) => {
          if ((e.target as Element).getAttribute("sse-swap") !== sse || document.querySelector(ready)) return;
          tops = probes.map(top);
          y = scrollY;
        });
        window.addEventListener("htmx:sseMessage", async function seen(e) {
          if ((e.target as Element).getAttribute("sse-swap") !== sse || !tops.length || !document.querySelector(ready)) return;
          window.removeEventListener("htmx:sseMessage", seen);
          // Where it ends, once no slide runs.
          await new Promise((r) => setTimeout(r, 600));
          for (const t = performance.now(); performance.now() - t < 2000 && document.getAnimations().some((a) => a.constructor === Animation); ) await new Promise(requestAnimationFrame);
          const moved: Record<string, number> = {};
          probes.forEach((s, i) => {
            const now = top(s);
            moved[s] = now === null || tops[i] === null ? NaN : now - tops[i]!;
          });
          resolve({ moved, scrolled: scrollY - y });
        });
      });
    },
    { sse, ready, probes },
  );
}
const held = (page: Page) => page.evaluate(() => (window as unknown as { held: Promise<Still> }).held);
const row = (name: string) => `#server-players-table tbody tr[data-flip="${name}"]`;

// Each player in turn comes online and the list shows it.
async function online(page: Page, fakeGame: { call(path: string, body: object): Promise<unknown> }, names: string[]) {
  for (const name of names) {
    await fakeGame.call("/join", { name: container, player: name });
    await expect(page.locator(`${row(name)} .badge--online`)).toBeVisible(live);
  }
  await page.waitForFunction(() => document.getAnimations().length === 0);
}

for (const reduced of [false, true]) {
  const how = reduced ? " under reduced motion" : "";

  test(`the Server page's players${how}: a join below the window, with the list above its top, moves nothing in view`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 160 });
    const on = ["o0", "o1", "o2", "o3", "o4", "o5"];
    await setUp(page, foreman, on.map((name, i) => ({ name, hours: 10 - i })));
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, on);
    await topAt(page, row("o0"));
    // The newcomer comes in after the last one on, below the window.
    const last = await page.locator(row("o5")).evaluate((el) => el.getBoundingClientRect().top);
    expect(last, "the last row on is below the window").toBeGreaterThan(160);
    await watchStill(page, "players", row("newcomer"), [row("o0"), row("o1"), "#players-heading"]);
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await held(page);
    for (const [k, d] of Object.entries(r.moved)) expect(Math.abs(d), `${k} moved ${d}px in the window`).toBeLessThan(1);
    expect(Math.abs(r.scrolled), "the window scrolled").toBeLessThan(1);
    await checkPage(page);
  });

  test(`the Server page's players${how}: a join in view, with the list above the window top, slides only the rows under it`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 240 });
    await setUp(page, foreman, [{ name: "bob", hours: 20 }, ...Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: 10 - i }))]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, ["bob"]);
    // bob's row is at the window's top; the newcomer comes in under it, in view.
    await topAt(page, row("bob"));
    await watchStill(page, "players", row("newcomer"), [row("bob"), row("p0")]);
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await held(page);
    expect(Math.abs(r.moved[row("bob")]), `bob moved ${r.moved[row("bob")]}px in the window`).toBeLessThan(1);
    expect(r.moved[row("p0")], "p0 makes room under the newcomer").toBeGreaterThan(10);
    expect(Math.abs(r.scrolled), "the window scrolled").toBeLessThan(1);
    await checkPage(page);
  });

  test(`the Server page in two columns${how}: a join with the players above the window leaves the snapshots still`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    test.skip((page.viewportSize()?.width ?? 0) < 1024, "two columns only from 64rem");
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, [{ name: "alice", hours: 5 }]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await expect(page.locator(row("alice"))).toBeVisible(live);
    // The whole players list is above the window; the snapshots beside it show.
    await page.locator("#server-players").evaluate((el) => scrollBy({ top: el.getBoundingClientRect().bottom + 4, behavior: "instant" }));
    const snaps = await page.locator(".recent-snaps").evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { top: r.top, bottom: r.bottom, list: document.querySelector("#server-players")!.getBoundingClientRect().bottom };
    });
    expect(snaps.list, "the players list is above the window").toBeLessThan(0);
    expect(snaps.bottom > 0 && snaps.top < 200, "the snapshots show").toBe(true);
    await watchStill(page, "players", row("newcomer"), [".recent-snaps", "#recent-snaps-heading"]);
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await held(page);
    for (const [k, d] of Object.entries(r.moved)) expect(Math.abs(d), `${k} moved ${d}px in the window`).toBeLessThan(1);
    await checkPage(page);
  });

  // DESIGN 6, "Controls stay put": with the players beside the snapshots, a
  // join above the rows in view moves only the players' list, never the
  // column beside it, and the window stays where it is.
  test(`the Server page in two columns${how}: a join above the players in view leaves the snapshots beside them still`, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1280, height: 200 });
    await setUp(page, foreman, [{ name: "bob", hours: 20 }, ...Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: 10 - i }))]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, ["bob"]);
    await page.locator("#ps-bob").focus();
    // bob's row is above the window, p1 at its top; the snapshots show beside.
    await topAt(page, row("p1"));
    const snaps = await page.locator(".recent-snaps").evaluate((el) => el.getBoundingClientRect());
    expect(snaps.bottom > 0 && snaps.top < 200, `the snapshots show (top ${snaps.top})`).toBe(true);
    await watchStill(page, "players", row("newcomer"), [".recent-snaps", "#recent-snaps-heading", "#act-recent-snapshots", ".shortcuts"]);
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    const r = await held(page);
    for (const [k, d] of Object.entries(r.moved)) expect(Math.abs(d), `${k} moved ${d}px in the window`).toBeLessThan(1);
    expect(Math.abs(r.scrolled), "the window scrolled").toBeLessThan(1);
  });

  // A player who leaves keeps their row, now an offline player's, and it
  // keeps focus as it moves down the list (DESIGN 8.12): the window holds the
  // row where it showed, so the focused row stays in view.
  test(`the Server page's players${how}: when the player whose row has focus leaves, their row keeps focus and stays in view`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, [...Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: i + 1 })), { name: "carol", hours: 0.1 }]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, ["carol"]);
    const carol = page.locator("#ps-carol");
    await carol.focus();
    // The list's top and its heading are above the window; carol's row shows in full.
    await page.locator(row("carol")).evaluate((el) => scrollBy({ top: el.getBoundingClientRect().top - 8, behavior: "instant" }));
    const was = await page.locator("#players-heading").evaluate((el) => el.getBoundingClientRect().bottom);
    expect(was, "the heading is above the window").toBeLessThan(0);
    await fakeGame!.call("/leave", { name: container, player: "carol" });
    await expect(page.locator(carolOnline)).toHaveCount(0, live);
    // Her row sorts last, under every player with more play time.
    await expect(page.locator("#server-players-table tbody tr").last()).toHaveAttribute("data-flip", "carol");
    await expect(carol).toBeFocused();
    await page.waitForFunction(() => document.getAnimations().length === 0);
    await page.waitForTimeout(100);
    const r = await page.locator(row("carol")).evaluate((el) => el.getBoundingClientRect());
    expect(r.top >= 0 && r.bottom <= 200, `carol's row is out of the window (top ${r.top})`).toBe(true);
    await checkPage(page);
  });

  // A focused row that shows only in part and does not move in a live
  // update never scrolls the page to show the rest of it (DESIGN 6).
  test(`the Server page's players${how}: a live update that leaves a focused row in part view where it was scrolls nothing`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, [{ name: "bob", hours: 20 }, ...Array.from({ length: 5 }, (_, i) => ({ name: `p${i}`, hours: 10 - i }))]);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, ["bob"]);
    await page.locator("#ps-bob").focus({ preventScroll: true } as never);
    await expect(page.locator("#ps-bob")).toBeFocused();
    // bob's row shows by 24 px at the window's foot, past its scroll padding.
    await page.locator(row("bob")).evaluate((el) => scrollBy({ top: el.getBoundingClientRect().top - (innerHeight - 24), behavior: "instant" }));
    const before = await page.evaluate((sel) => ({ y: scrollY, top: document.querySelector(sel)!.getBoundingClientRect().top }), row("bob"));
    expect(before.top, "bob's row shows only in part").toBeGreaterThan(170);
    // The newcomer joins after bob, so bob's row stays where it is.
    await fakeGame!.call("/join", { name: container, player: "newcomer" });
    await expect(page.locator(`${row("newcomer")} .badge--online`)).toHaveCount(1, live);
    await page.waitForFunction(() => document.getAnimations().length === 0);
    const after = await page.evaluate((sel) => ({ y: scrollY, top: document.querySelector(sel)!.getBoundingClientRect().top }), row("bob"));
    expect(Math.abs(after.y - before.y), "the window scrolled").toBeLessThan(1);
    expect(Math.abs(after.top - before.top), "bob's row moved in the window").toBeLessThan(1);
    await expect(page.locator("#ps-bob")).toBeFocused();
  });

  // Only a row that keeps no actions sends focus to the panel heading: here
  // both lists an offline row's actions need cannot be read (DESIGN 8.12).
  test(`the Server page's players${how}: when the row that has focus keeps no actions, the heading that takes focus shows`, { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
    if (reduced) await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: page.viewportSize()!.width, height: 200 });
    await setUp(page, foreman, [...Array.from({ length: 7 }, (_, i) => ({ name: `p${i}`, hours: i + 1 })), { name: "carol", hours: 0.1 }]);
    const config = join(foreman.dataDir, "worlds", "base", "config");
    mkdirSync(config, { recursive: true });
    writeFileSync(join(config, "server-adminlist.json"), "{not json");
    writeFileSync(join(config, "server-banlist.json"), "{not json");
    await fakeGame!.call("/image", { ref: image21, on: true });
    await startServer(page);
    await online(page, fakeGame!, ["carol"]);
    await page.locator("#ps-carol").focus();
    // The list's top and its heading are above the window; carol's row shows.
    await topAt(page, row("carol"));
    await fakeGame!.call("/leave", { name: container, player: "carol" });
    const heading = page.locator("#players-heading");
    await expect(heading).toBeFocused(live);
    await expect(page.locator("#ps-carol")).toHaveCount(0);
    await page.waitForFunction(() => document.getAnimations().length === 0);
    await page.waitForTimeout(100);
    const r = await heading.evaluate((el) => el.getBoundingClientRect());
    expect(r.top >= 0 && r.bottom <= 200, `the heading is out of the window (top ${r.top})`).toBe(true);
    await checkPage(page);
  });
}
