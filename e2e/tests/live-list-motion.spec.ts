import { test, expect, checkPage, createAdmin, seedWorld, image21, live, type Foreman } from "./foreman.js";
import type { Page } from "@playwright/test";
import { statSync, writeFileSync } from "node:fs";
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
// had time to end, where each part ends. Read the result with seen().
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
          await new Promise((r) => setTimeout(r, 500));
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
