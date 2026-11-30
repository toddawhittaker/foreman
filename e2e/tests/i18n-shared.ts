import { test, expect, checkPage, createAdmin, postFrom, adminPassword, seedWorld, seedSecond, image21, type Foreman, type FakeGame } from "./foreman.js";
import type { BrowserContext, Page } from "@playwright/test";
import { copyFileSync, mkdirSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { languages, t, type Lang } from "./i18n.js";
import { openNewMap, newMapPath } from "./newmap.js";

// What the i18n specs share (SPEC 22): the language cookie and the 320 px
// matrix. The matrix is split by language over three spec files so no one file
// is longer than a CI slice (docs/WORKFLOW.md, "Checks"); each file declares
// the layout tests of the languages it names. Text is chosen by catalogue key
// (tests/i18n.ts), never by wording.

export const langCookie = "foreman_lang";

export async function chooseLanguage(context: BrowserContext, lang: Lang, url: string) {
  await context.addCookies([{ name: langCookie, value: lang, url }]);
}

// SPEC 22.7, 17.2, 17.12: every page meets 17.1 and 17.2 in every language,
// at 320 px with text at 100% and at 200% (WCAG 1.4.4). checkPage scans with
// axe and, at 320 px, fails on horizontal scroll, a wrapped date or size, and
// a target under 24 px. Each page is visited in each language and size, and
// every failing case is listed at the end, not only the first.
export const textSizes = [100, 200] as const;

// The matrix is 8 languages by 22 pages and error states by 2 sizes. Colour does not change
// layout and every other spec already runs checkPage in all four projects, so
// each language runs in one project only. The languages are spread over the
// projects, two each in the order of `languages`, so no CI shard holds the
// whole matrix: en and de in desktop-dark, ru and zh-Hans in desktop-light,
// fr and es in phone-dark, pl and cs in phone-light. Every test sets the 320 px
// viewport itself, so a desktop project checks at the same width.
const matrixProjects = ["desktop-dark", "desktop-light", "phone-dark", "phone-light"];

// Test titles in the matrix start with "<language>:".
export function oneProjectPerLanguage() {
  test.beforeEach(({}, testInfo) => {
    const lang = testInfo.title.split(":")[0] as Lang;
    if (!languages.includes(lang)) throw new Error(`test title "${testInfo.title}" does not start with a language`);
    const mine = matrixProjects[Math.floor(languages.indexOf(lang) / 2)];
    test.skip(testInfo.project.name !== mine, `${lang} runs in ${mine} only; see the comment above`);
  });
}

// Sets the text size the way the other 200% tests do: on the root element.
export async function setTextSize(page: Page, percent: number) {
  await page.evaluate((p) => {
    document.documentElement.style.fontSize = `${p}%`;
  }, percent);
}

export async function checkCase(page: Page, label: string, failures: string[]) {
  try {
    await checkPage(page);
  } catch (e) {
    // The first line says what failed; Expected and Received carry the widths.
    const lines = (e as Error).message.split("\n").map((l) => l.trim());
    const numbers = lines.filter((l) => /^(Expected|Received)\b/.test(l));
    failures.push(`${label}: ${[lines[0], ...numbers].join(" | ")}`);
  }
}

// Visits each path at each text size and records what fails.
export async function sweep(page: Page, lang: Lang, paths: string[], failures: string[]) {
  for (const path of paths) {
    for (const size of textSizes) {
      await page.goto(path);
      await expect(page.locator("html"), path).toHaveAttribute("lang", lang);
      await setTextSize(page, size);
      await checkCase(page, `${lang} ${path} at ${size}%`, failures);
    }
  }
}

// Submits a form that comes back with an error, once per text size, and checks the
// error page. The error response is not a page that can be reloaded, so each size
// repeats the submit.
async function sweepSubmit(page: Page, lang: Lang, label: string, submit: () => Promise<void>, failures: string[]) {
  for (const size of textSizes) {
    await submit();
    await expect(page.locator("html"), label).toHaveAttribute("lang", lang);
    await setTextSize(page, size);
    await checkCase(page, `${lang} ${label} at ${size}%`, failures);
  }
}

// A second, older save with its own Load next button, which a test may then remove.
function copyExtraSave(f: Foreman) {
  const p = join(f.dataDir, "worlds", "base", "saves", "extra.zip");
  copyFileSync(join(fixtures, "2.1.24-no-space-age.zip"), p);
  const old = new Date(Date.now() - 2 * 3_600_000);
  utimesSync(p, old, old);
}

const fixtures = join(import.meta.dirname, "..", "..", "internal", "savefile", "testdata");

// A third world, written as a folder (SPEC 5.1), so it can be deleted and listed
// under Deleted worlds. The long name tests wrapping in the heading and caption.
function seedThird(f: Foreman) {
  const dir = join(f.dataDir, "worlds", "third");
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(
    join(dir, "world.json"),
    JSON.stringify({ format_version: 1, name: "Third world with a rather long name for a table caption", game_version: "2.1.24", space_age: false, created_at: "2026-11-02T10:00:00Z" }),
  );
  copyFileSync(join(fixtures, "2.1.24-no-space-age.zip"), join(dir, "saves", "base.zip"));
}

// A fourth world that is archived (SPEC 5.9), so its page shows the badge and Unarchive.
function seedArchived(f: Foreman) {
  const dir = join(f.dataDir, "worlds", "fourth");
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(
    join(dir, "world.json"),
    JSON.stringify({ format_version: 1, name: "Fourth world with a rather long name for a heading", game_version: "2.1.24", space_age: false, created_at: "2026-11-03T10:00:00Z", archived: true }),
  );
  copyFileSync(join(fixtures, "2.1.24-no-space-age.zip"), join(dir, "saves", "base.zip"));
}

// Writes audit entries with a token, an unknown world and a long detail, so the audit table's stacked rows at 320 px hold every kind of cell (SPEC 12.9).
function seedAuditEntries(f: Foreman) {
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    const now = Math.floor(Date.now() / 1000);
    const add = db.prepare("INSERT INTO audit_log (time, username, action, world_id, detail, token_name) VALUES (?, ?, ?, ?, ?, ?)");
    add.run(now - 20, "a-user-with-a-very-long-name-indeed", "start", "base", "x".repeat(150), "A-token-name-of-32-characters-xx");
    add.run(now - 10, "carol", "frobnicate", "gone-world-with-a-long-id", "/c game.print(" + "word ".repeat(30) + ")", "");
  } finally {
    db.close();
  }
}

// Writes n automatic snapshots into the base world's folder, as Foreman would have taken them, so lowering retention has something to trim.
function seedAutomaticSnapshots(f: Foreman, n: number) {
  const dir = join(f.dataDir, "snapshots", "base");
  for (let i = 0; i < n; i++) {
    const at = new Date(Date.UTC(2026, 10, 1, 10, i));
    const name = at.toISOString().replace(/[-:]/g, "").replace(/\.\d+Z$/, "Z");
    mkdirSync(join(dir, name), { recursive: true });
    writeFileSync(join(dir, name, "snapshot.json"), JSON.stringify({ label: "Before switch", reason: "switch", taken_at: at.toISOString(), taken_by: "admin", files: [] }));
  }
}

// What every part of the 320 px matrix starts from: an admin, four worlds, a
// rollback, a deleted world, a running game with a player, and two snapshots.
// It is set up in English with the real controls, before the page language changes.
interface Matrix {
  mapWorld: string;
  restoreBase: string;
  deleteBase: string;
  restoreDeleted: string;
  ticked: string[];
}

async function setUpMatrix(page: Page, foreman: Foreman, fakeGame: FakeGame): Promise<Matrix> {
  const live = { timeout: 20_000 };
  await page.setViewportSize({ width: 320, height: 640 });
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  seedThird(foreman);
  seedArchived(foreman);
  seedAuditEntries(foreman);
  await fakeGame.call("/image", { ref: image21, on: true });
  // A world whose map is not made yet has a step 3 to look at.
  const mapWorld = await openNewMap(page, { name: "Map world" });

  // An update leaves the "Before update" snapshot, which makes a rollback page.
  await page.goto("/worlds/base/update");
  await page.getByLabel("Or type a version").fill("2.1.25");
  await page.getByRole("button", { name: "Update game version" }).click();
  await expect(page).toHaveURL(/:\d+\/(\?result=1)?$/); // the toast drops ?result once shown
  await expect(page.locator("main h1 .state")).toHaveText("Stopped", live);
  await expect.poll(() => page.request.get("/worlds/base/rollback").then((r) => r.status()), live).toBe(200);

  // Delete the third world with its final snapshot, so Deleted worlds lists it.
  await page.goto("/worlds/third/delete");
  await page.getByLabel("Type the world's name to confirm").fill("Third world with a rather long name for a table caption");
  await page.getByRole("button", { name: "Delete world" }).click();
  await expect(page).toHaveURL(/\/worlds(\?deleted=third)?$/);

  await page.goto("/");
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(page.locator("main h1 .state")).toHaveText("Running", live);
  await fakeGame.call("/join", { name: "foreman-base", player: "alice" });
  await expect(page.locator("#pr-alice")).toBeVisible(live);
  await page.goto("/worlds/base/snapshots");
  await page.getByLabel("Label (optional)").fill("Before the big rocket launch rebuild");
  await page.getByRole("button", { name: "Take snapshot" }).click();
  await expect(page.locator("#toasts").getByText(/^Done: Foreman took the snapshot/)).toBeVisible();

  // The confirmation pages for one snapshot, and for ticking several, by their
  // links, read here in English while the controls have English names.
  const longRow = page.locator("tbody tr", { hasText: "Before the big rocket launch rebuild" });
  const restoreBase = await longRow.getByRole("link", { name: /^Restore/ }).getAttribute("href");
  const deleteBase = await longRow.getByRole("link", { name: /^Delete/ }).getAttribute("href");
  const ticked = await page.locator("input[name=snap]").evaluateAll((els) => els.map((e) => (e as HTMLInputElement).value));
  expect(ticked.length, "snapshots of the base world").toBeGreaterThanOrEqual(2);
  await page.goto("/deleted");
  const restoreDeleted = await page.getByRole("link", { name: /^Restore/ }).first().getAttribute("href");
  expect(restoreBase && deleteBase && restoreDeleted, "snapshot links").toBeTruthy();
  return { mapWorld, restoreBase: restoreBase!, deleteBase: deleteBase!, restoreDeleted: restoreDeleted!, ticked };
}

// The pages the matrix reads, given the links the setup found.
function matrixPages(m: Matrix): string[] {
  return [
    "/",
    "/worlds",
    "/worlds/base",
    "/worlds/base/saves",
    "/snapshots",
    "/worlds/base/snapshots",
    "/import",
    "/console",
    "/worlds/second/switch",
    "/worlds/base/stop",
    "/worlds/base/force-stop",
    "/worlds/base/update",
    "/worlds/second/delete",
    "/deleted",
    m.restoreBase,
    m.restoreDeleted,
    m.deleteBase,
    "/worlds/base/rollback",
    "/generate",
    "/worlds/base/clone",
    "/worlds/base/settings",
    "/worlds/base/settings?section=players",
    "/worlds/base/settings?section=gameplay",
    "/worlds/base/settings?section=saving",
    "/worlds/base/settings?section=network",
    "/worlds/base/settings?section=admins",
    "/worlds/base/settings?section=bans",
    "/worlds/base/settings?section=whitelist",
    "/worlds/base/settings/raw/server-settings.json",
    // The settings tabs, and a world page with the archived badge.
    "/settings/general",
    "/settings/users",
    "/settings/audit-log",
    "/worlds/fourth",
  ];
}

async function openStep3(page: Page, m: Matrix) {
  await page.goto(newMapPath(m.mapWorld));
  await expect(page.locator("#generate-form")).toBeVisible({ timeout: 60_000 });
}

// The matrix is split into parts so each test stays under the 30-second cap
// (docs/WORKFLOW.md, "Checks"); each part sets up its own Foreman the same way.
export interface MatrixPart {
  name: string;
  run: (page: Page, lang: Lang, foreman: Foreman, m: Matrix, failures: string[]) => Promise<void>;
}

// Each part repeats the setup (about 8 s in CI), and six pages take about 8 s more.
const pagesPerPart = 6;
// Only the list's length is read here; the links come from each test's setup.
const pageCount = matrixPages({} as Matrix).length;

export const matrixParts: MatrixPart[] = [
  ...Array.from(
    { length: Math.ceil(pageCount / pagesPerPart) },
    (_, i): MatrixPart => ({
      name: `pages ${i * pagesPerPart + 1} to ${Math.min((i + 1) * pagesPerPart, pageCount)}`,
      run: async (page, lang, _foreman, m, failures) => {
        await sweep(page, lang, matrixPages(m).slice(i * pagesPerPart, (i + 1) * pagesPerPart), failures);
      },
    }),
  ),
  {
    name: "ticked snapshots and settings change previews",
    run: async (page, lang, _foreman, m, failures) => {
      // The confirmation for ticking several is the answer to a post.
      await sweepSubmit(
        page,
        lang,
        "/snapshots/review",
        () => postFrom(page, "/snapshots", "/snapshots/review", m.ticked.map((v) => ["snap", v])),
        failures,
      );
      await sweepSubmit(
        page,
        lang,
        "/worlds/base/settings change preview",
        async () => {
          await page.goto("/worlds/base/settings");
          await page.locator("#name").fill("Base server");
          await page.locator("form.settings button.button--primary").click();
          await expect(page.locator("ul.changes")).toBeVisible();
        },
        failures,
      );
      await sweepSubmit(
        page,
        lang,
        "/worlds/base/settings players change preview",
        async () => {
          await page.goto("/worlds/base/settings?section=players");
          await page.locator("#max-players").fill("7");
          await page.locator("form.settings button.button--primary").click();
          await expect(page.locator("ul.changes")).toBeVisible();
        },
        failures,
      );
    },
  },
  // Step 3 of Generate with its exchange string open, on its other tabs, and
  // with its errors (SPEC 5.6, 5.7, 11; DESIGN 8.6 to 8.10).
  ...(
    [
      ["exchange string open", "#exchange-fill summary"],
      ["Enemy tab", "label.tab:has(#tab-enemy)"],
      ["Advanced tab", "label.tab:has(#tab-advanced)"],
    ] as const
  ).map(
    ([label, control]): MatrixPart => ({
      name: `Generate step 3 in ${label}`,
      run: async (page, lang, _foreman, m, failures) => {
        await sweepSubmit(
          page,
          lang,
          `step 3 in ${label}`,
          async () => {
            await openStep3(page, m);
            await page.locator(control).click();
          },
          failures,
        );
      },
    }),
  ),
  {
    name: "Generate step 3 with its errors",
    run: async (page, lang, _foreman, m, failures) => {
      await sweepSubmit(
        page,
        lang,
        "step 3 with its errors",
        async () => {
          await openStep3(page, m);
          await page.locator("#exchange-fill summary").click();
          await page.locator("#exchange-fill-button").click();
          await expect(page.locator("#error-summary")).toBeVisible();
        },
        failures,
      );
    },
  },
  {
    name: "save and rename errors",
    run: async (page, lang, foreman, _m, failures) => {
      // The 422 error pages of the load-save and rename forms. Each Load next
      // button always sends a choice, so its name is removed here.
      await sweepSubmit(
        page,
        lang,
        "/worlds/base/saves with no save chosen",
        async () => {
          await copyExtraSave(foreman);
          await page.goto("/worlds/base/saves");
          const button = page.locator("form[action$=load-save] button[value='extra.zip']");
          await button.evaluate((e) => e.removeAttribute("name"));
          await button.click();
          await expect(page.locator("#load-save-error")).toBeVisible();
        },
        failures,
      );
      await sweepSubmit(
        page,
        lang,
        "/worlds/base/saves with a save that is gone",
        async () => {
          await copyExtraSave(foreman);
          await page.goto("/worlds/base/saves");
          rmSync(join(foreman.dataDir, "worlds", "base", "saves", "extra.zip"));
          await page.locator("button[name=load][value='extra.zip']").click();
          await expect(page.locator("#load-save-error")).toBeVisible();
        },
        failures,
      );
      await sweepSubmit(
        page,
        lang,
        "/worlds/base with an empty name",
        async () => {
          await page.goto("/worlds/base");
          await page.locator("#name").fill("");
          await page.locator("form[action$=rename] button[type=submit]").click();
          await expect(page.locator("#name-error")).toBeVisible();
        },
        failures,
      );
    },
  },
  {
    name: "retention confirm and sign-in",
    run: async (page, lang, foreman, _m, failures) => {
      // Lowering retention below what exists asks first (SPEC 6.6, 17.5).
      seedAutomaticSnapshots(foreman, 4);
      await sweepSubmit(
        page,
        lang,
        "/settings/general confirm",
        async () => {
          await page.goto("/settings/general");
          await page.locator("input[name=snapshot_retention]").fill("1");
          await page.locator("#act-general-save").click();
          await expect(page.locator("#general-trim")).toBeVisible();
        },
        failures,
      );

      // The sign-in page, plain and at its longest (the rate-limit message).
      await page.context().clearCookies();
      await chooseLanguage(page.context(), lang, foreman.url);
      await sweep(page, lang, ["/signin"], failures);
      await page.goto("/signin");
      for (let i = 0; i < 6; i++) {
        await page.locator("#username").fill("admin");
        await page.locator("#password").fill(i < 5 ? `wrong password ${i}` : adminPassword);
        await page.locator("form.panel button[type=submit]").click();
      }
      await expect(page.locator("#toasts .toast")).toContainText(t("common.error.label", {}, lang));
      for (const size of textSizes) {
        await setTextSize(page, size);
        await checkCase(page, `${lang} /signin rate-limited at ${size}%`, failures);
      }
    },
  },
];

// The title and body of the layout test of one part of the matrix. The tests
// themselves are declared in the spec files, so a report names the file that
// ran them and CI's timings (e2e/shard-times.json) stay per file.
export const layoutTitle = (lang: Lang, part: MatrixPart) => `${lang}: ${part.name} fit and pass axe at 100% and 200% text`;

export async function checkLayoutPart(page: Page, foreman: Foreman, fakeGame: FakeGame, lang: Lang, part: MatrixPart) {
  const failures: string[] = [];
  const m = await setUpMatrix(page, foreman, fakeGame);
  await chooseLanguage(page.context(), lang, foreman.url);
  await part.run(page, lang, foreman, m, failures);
  expect(failures, "pages that break at 320 px").toEqual([]);
}
