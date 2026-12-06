import { test, expect, checkPage, createAdmin, inPlace, seedSecond, seedWorld } from "./foreman.js";
import type { Page } from "@playwright/test";
import { cpSync, readdirSync } from "node:fs";
import { join } from "node:path";

// Taking and restoring a snapshot asks Docker whether the game is running.
test.use({ fakeGameOn: true });

async function takeSnapshot(page: Page, label: string) {
  await page.goto("/worlds/second/snapshots");
  await page.getByLabel("Label (optional)").fill(label);
  await page.getByRole("button", { name: "Take snapshot" }).click();
  await expect(page.locator("#toasts").getByText(`Done: Foreman took the snapshot "${label}".`)).toBeVisible();
}

// SPEC 17.4: Select all automatic redraws the page in place, so it says what it ticked
// and puts focus on that line; when it ticked none, a toast says so.
test("Select all automatic says what it ticked and moves focus to it", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman); // not active, so a restore ends on its Snapshots page
  await takeSnapshot(page, "Only a manual one");

  await page.goto("/snapshots");
  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  // Nothing to tick: a toast says so, which takes no room and no focus (DESIGN 6, "Toasts").
  await expect(page.locator("#toasts .toast--success")).toHaveText("Done: There are no automatic snapshots to tick.");
  await expect(page.locator("#tick-note")).toHaveCount(0);

  // A restore takes a "Before restore" snapshot, which is automatic.
  await page.goto("/worlds/second/snapshots");
  await page.getByRole("link", { name: /^Restore Only a manual one/ }).click();
  await page.getByRole("button", { name: "Restore snapshot" }).click();
  // The restore ends on the world's Snapshots tab with its toast; the toast
  // drops the result parameter from the address (DESIGN 6, Toasts, Shown once).
  await expect(page.locator("#toasts").getByText(/The world is restored\. Foreman took the snapshot "Before restore" first/)).toBeVisible();
  await expect(page).toHaveURL(/\/worlds\/second\/snapshots$/);

  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  await expect(page.locator("#tick-note")).toHaveText("Select all automatic ticked 1 snapshot.");
  await expect(page.locator("#tick-note")).toBeFocused();
  await expect(page.locator('input[name="snap"]:checked')).toHaveCount(1);
  await checkPage(page);

  await page.goto("/snapshots");
  await expect(page.locator("#tick-note")).toHaveCount(0);
  await page.getByRole("button", { name: "Select all automatic", exact: true }).click();
  await expect(page.locator("#tick-note")).toHaveText("Select all automatic ticked 1 snapshot.");
  await expect(page.locator("#tick-note")).toBeFocused();
  await checkPage(page);
});

// An in-place answer keeps the scroll, but a message it draws to take focus
// is brought into view, so the focus is never off screen (WCAG 2.4.11).
test("the tick note that takes focus is in view after the in-place answer", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await takeSnapshot(page, "Only a manual one");
  await page.goto("/worlds/second/snapshots");
  await page.getByRole("link", { name: /^Restore Only a manual one/ }).click();
  await page.getByRole("button", { name: "Restore snapshot" }).click();
  await expect(page).toHaveURL(/\/worlds\/second\/snapshots$/);

  await page.setViewportSize({ width: 1280, height: 400 });
  const select = page.getByRole("button", { name: "Select all automatic", exact: true });
  // The button just below the window, so the note drawn under it is out of view.
  await select.evaluate((b) => window.scrollTo(0, b.getBoundingClientRect().top + window.scrollY - window.innerHeight - 10));
  // Pressed from the keyboard, as a click would first scroll the button into view.
  await select.evaluate((b) => b.focus({ preventScroll: true }));
  await inPlace(page, () => page.keyboard.press("Enter"), "Select all automatic");
  await expect(page.locator("#tick-note")).toBeFocused();
  await expect(page.locator("#tick-note")).toBeInViewport({ ratio: 1 });
});

// With script, Select all automatic redraws the list in place: the button
// posts the ticked boxes and swaps <main> with the list it gets back, so
// nothing reloads and no history entry is added; hand ticks are kept, and
// the selection bar works on the new list (SPEC 17.4, DESIGN 6 "Toasts").
for (const at of ["/worlds/second/snapshots", "/snapshots"]) {
  test(`Select all automatic on ${at} redraws the list in place`, async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    seedSecond(foreman);
    await takeSnapshot(page, "Only a manual one");

    await page.goto(at);
    const select = page.getByRole("button", { name: "Select all automatic", exact: true });

    await inPlace(page, () => select.click(), "Select all automatic");
    // A toast still showing from the snapshot stays, under this one.
    await expect(page.locator("#toasts .toast--success").first()).toHaveText("Done: There are no automatic snapshots to tick.");
    await expect(select).toBeFocused();

    // A hand tick goes with the post and comes back ticked, and the bar
    // on the new list counts it.
    await page.locator('input[name="snap"]').first().check();
    await inPlace(page, () => select.click(), "Select all automatic");
    await expect(page.locator('input[name="snap"]:checked')).toHaveCount(1);
    await expect(page.locator("[data-select-bar]")).toBeVisible();
    await expect(page.locator("[data-tick-count]")).toHaveText("1");
    await expect(page.locator("[data-select-all]")).toBeVisible();
    await page.locator('input[name="snap"]').first().uncheck();
    await expect(page.locator("[data-select-bar]")).toBeHidden();
    // The post redirects to the list, which names the kept selection, so
    // the address is the answer's own, as a reload would show it (SPEC 17.24).
    await expect(page).toHaveURL(new RegExp(`${at.replace(/\//g, "\\/")}\\?sel=[\\w-]+$`));
    await checkPage(page);
  });
}

// DESIGN 8.3, WCAG 2.4.3: Delete selected is one Shift+Tab from the first box,
// however long the list, and is still drawn at the list's foot, after its rows.
test("Delete selected is one Shift+Tab from the first box", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  for (const label of ["First", "Second", "Third"]) await takeSnapshot(page, label);

  await page.goto("/worlds/second/snapshots");
  const first = page.locator('input[name="snap"]').first();
  await first.focus();
  await page.keyboard.press("Space");
  await expect(first).toBeChecked();
  await page.keyboard.press("Shift+Tab");
  const button = page.getByRole("button", { name: "Delete selected" });
  await expect(button).toBeFocused();
  await expect(page.locator(".select-bar__count")).toHaveText("1");
  // On screen the bar comes after the last row, never above the list.
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  const bar = (await page.locator(".select-bar").boundingBox())!;
  const lastRow = (await page.locator("table.snapshot-list tbody tr").last().boundingBox())!;
  expect(bar.y).toBeGreaterThanOrEqual(lastRow.y + lastRow.height - 0.5);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/snapshots/review");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("Delete");

  // On the Snapshots tab the bar comes just before the first world's list:
  // Shift+Tab passes the world's name and then reaches it.
  await page.goto("/snapshots");
  const firstAll = page.locator('input[name="snap"]').first();
  await firstAll.focus();
  await page.keyboard.press("Space");
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("link", { name: "Second", exact: true })).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("button", { name: "Delete selected" })).toBeFocused();
  await checkPage(page);
});

// DESIGN 8.3, 8.4: past 50 snapshots the list ends with "Show older"; the
// selection bar is drawn between the last row and that link.
test("the selection bar sits between the rows and Show older", { tag: "@looks" }, async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await takeSnapshot(page, "Template");
  // Copies of the one snapshot under 50 more names make a list past the cap.
  const dir = join(foreman.dataDir, "snapshots", "second");
  const [first] = readdirSync(dir).filter((n) => /^\d{8}T\d{6}Z/.test(n));
  for (let i = 1; i <= 50; i++) cpSync(join(dir, first), join(dir, `20200101T0000${String(i).padStart(2, "0")}Z`), { recursive: true });

  await page.goto("/worlds/second/snapshots");
  const older = page.getByRole("link", { name: "Show older" });
  await expect(older).toBeVisible();
  await page.locator('input[name="snap"]').last().check();
  await older.scrollIntoViewIfNeeded();
  const bar = (await page.locator(".select-bar").boundingBox())!;
  const lastRow = (await page.locator("table.snapshot-list tbody tr").last().boundingBox())!;
  const link = (await older.boundingBox())!;
  expect(bar.y, "the bar is under the last row").toBeGreaterThanOrEqual(lastRow.y + lastRow.height - 0.5);
  expect(bar.y + bar.height, "the bar is above Show older").toBeLessThanOrEqual(link.y + 0.5);
});

// WCAG 1.4.4: at 200% text on a phone the tables stay inside their panel and
// a button label breaks only between words.
test.describe("at 320 px and 200% text", () => {
  test.use({ viewport: { width: 320, height: 640 } });

  async function expectFits(page: Page) {
    await page.evaluate(() => {
      document.documentElement.style.fontSize = "200%";
    });
    const problems = await page.evaluate(() => {
      const out: string[] = [];
      const root = document.documentElement;
      if (root.scrollWidth > root.clientWidth) out.push(`page scrolls sideways: ${root.scrollWidth} > ${root.clientWidth}`);
      for (const t of document.querySelectorAll("table")) {
        const panel = t.closest<HTMLElement>(".panel")!.getBoundingClientRect();
        const r = t.getBoundingClientRect();
        if (r.left < panel.left - 0.5 || r.right > panel.right + 0.5) out.push(`table ${t.querySelector("caption")?.textContent} is ${r.width}px wide in a ${panel.width}px panel`);
      }
      // A word that splits across lines shows as two boxes.
      for (const b of document.querySelectorAll<HTMLElement>("main button, main .button")) {
        const walker = document.createTreeWalker(b, NodeFilter.SHOW_TEXT);
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          const text = n.textContent ?? "";
          for (const m of text.matchAll(/\S+/g)) {
            const range = document.createRange();
            range.setStart(n, m.index!);
            range.setEnd(n, m.index! + m[0].length);
            const lines = new Set([...range.getClientRects()].map((q) => Math.round(q.top)));
            if (lines.size > 1) out.push(`"${m[0]}" splits across lines in the ${b.textContent?.trim()} button`);
          }
        }
      }
      return out;
    });
    expect(problems).toEqual([]);
    // Stacked rows are still a table to a screen reader: Safari drops the
    // native roles when the cells are display:block, so the markup states them.
    await expect(page.locator("table.snapshot-list")).not.toHaveCount(0);
    await expect(page.locator("table.snapshot-list:not([role=table])")).toHaveCount(0);
    await expect(page.getByRole("table").first()).toBeVisible();
    await expect(page.getByRole("columnheader")).toHaveCount(3 * (await page.getByRole("table").count()));
    await expect(page.getByRole("row")).not.toHaveCount(0);
    await expect(page.getByRole("cell")).not.toHaveCount(0);
  }

  test("the Snapshots tab and a world's snapshots page fit", { tag: "@looks" }, async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    seedSecond(foreman);
    await takeSnapshot(page, "A label long enough to wrap");
    await page.goto("/snapshots");
    await expectFits(page);
    await page.goto("/worlds/second/snapshots");
    await expectFits(page);
  });
});
