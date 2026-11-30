import { test, expect, checkPage, createAdmin, adminPassword, seedWorld, image21, openMenu, pickLanguage } from "./foreman.js";
import type { APIRequestContext, Locator } from "@playwright/test";
import { statSync } from "node:fs";
import { join } from "node:path";
import { catalogue, languages, pluralCategory, t, type Lang } from "./i18n.js";
import { chooseLanguage, checkCase, checkLayoutPart, langCookie, layoutTitle, matrixParts, oneProjectPerLanguage, setTextSize, sweep, textSizes } from "./i18n-shared.js";

// SPEC 22: the language follows a cookie, else Accept-Language, else English;
// counted text uses each language's plural forms; sizes use the language's
// decimal mark; every page holds at 320 px in the languages with long text.
// Text is chosen by catalogue key (tests/i18n.ts), never by wording.
// This file holds those rules and the other 320 px checks, with the 320 px
// matrix for ru and zh-Hans; the matrix for the other languages is in
// i18n-layout-en-de-cs.spec.ts and i18n-layout-es-fr-pl.spec.ts.

async function pageLang(request: APIRequestContext, headers: Record<string, string>, path = "/signed-out") {
  const resp = await request.get(path, { headers });
  expect(resp.status()).toBe(200);
  const body = await resp.text();
  return { lang: /<html lang="([^"]*)"/.exec(body)?.[1], body };
}

// SPEC 22.2: with no cookie, the best match for Accept-Language wins, else English.
test.describe("Accept-Language without a cookie", () => {
  const cases: [string, string, Lang][] = [
    ["a plain tag", "de", "de"],
    ["a region of a supported language", "de-AT,de;q=0.9,en;q=0.8", "de"],
    ["Russian", "ru-RU", "ru"],
    ["Chinese for mainland China is Simplified", "zh-CN", "zh-Hans"],
    ["Canadian French", "fr-CA", "fr"],
    ["Latin American Spanish", "es-419", "es"],
    ["the higher quality wins over the earlier tag", "pl;q=0.3,cs;q=0.8", "cs"],
    ["an unknown tag does not hide a later match", "xx, de;q=0.5", "de"],
    ["a malformed entry does not hide a valid one", "ru, !!!", "ru"],
    ["only unsupported tags", "pt-BR, ja", "en"],
    ["a wildcard", "*", "en"],
    ["an empty header", "", "en"],
  ];
  for (const [what, header, want] of cases) {
    test(`${what}: ${JSON.stringify(header)} shows ${want}`, async ({ request }) => {
      const { lang, body } = await pageLang(request, { "Accept-Language": header });
      expect(lang).toBe(want);
      expect(body).toContain(`<h1>${t("accounts.signedout.heading", {}, want)}</h1>`);
    });
  }
});

// SPEC 22.2: the menu's cookie overrides Accept-Language, including to English.
test("the cookie overrides Accept-Language for every language", async ({ request }) => {
  for (const want of languages) {
    const { lang, body } = await pageLang(request, { "Accept-Language": "de", Cookie: `${langCookie}=${want}` });
    expect(lang, `cookie ${want}`).toBe(want);
    expect(body, `cookie ${want}`).toContain(`<h1>${t("accounts.signedout.heading", {}, want)}</h1>`);
    // The language shown is the menu row itself, not one of the seven listed under it.
    expect(body, `cookie ${want}`).not.toContain(`name="lang" value="${want}"`);
  }
});

// SPEC 22.2: a value that is not a supported language is ignored, not trusted.
test("a bad cookie value falls back to the Accept-Language match", async ({ request }) => {
  for (const bad of ["xx", "klingon", "zh-Hant", "%3Cscript%3Ealert(1)%3C%2Fscript%3E", "..%2F..%2Fetc%2Fpasswd", "", "de%00", "d".repeat(500)]) {
    const { lang, body } = await pageLang(request, { "Accept-Language": "fr", Cookie: `${langCookie}=${bad}` });
    expect(lang, `cookie ${JSON.stringify(bad)}`).toBe("fr");
    expect(body, `cookie ${JSON.stringify(bad)}`).not.toContain("<script>alert");
    expect(body, `cookie ${JSON.stringify(bad)}`).not.toContain("etc/passwd");
  }
  // With nothing else to go on, the page is English.
  const { lang } = await pageLang(request, { Cookie: `${langCookie}=klingon` });
  expect(lang).toBe("en");
});

// SPEC 22.2: the lang attribute names the language shown, in each language.
test("html lang, the menu and the page text agree in every language", async ({ page, foreman }) => {
  for (const lang of languages) {
    await chooseLanguage(page.context(), lang, foreman.url);
    await page.goto("/signed-out");
    await expect(page.locator("html")).toHaveAttribute("lang", lang);
    // The language shown is the row itself, not one of the seven listed under it.
    await expect(page.locator(`details.menu button[value="${lang}"]`)).toHaveCount(0);
    await expect(page.locator("details.menu button[name=lang]")).toHaveCount(7);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(t("accounts.signedout.heading", {}, lang));
    // Off English the label adds the English word, marked lang="en".
    const label = t("common.language.label", {}, lang);
    await expect(page.locator("details.menu__langs > summary > .visually-hidden")).toHaveText(lang === "en" ? label : `${label} (${t("common.language.label")})`);
    expect(await page.title()).toContain(t("accounts.signedout.title", {}, lang));
  }
});

// SPEC 22.2: the menu returns to the page it was used on, signed in or not.
test.describe("the menu returns to the same page", () => {
  test("signed in, on a world page with a query string", async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    await page.goto("/worlds/base?x=1&y=two");
    await pickLanguage(page, "ru");

    await expect(page).toHaveURL("/worlds/base?x=1&y=two");
    await expect(page.locator("html")).toHaveAttribute("lang", "ru");
    // Still signed in, and the page is the world's page.
    await openMenu(page);
    await expect(page.getByRole("button", { name: t("common.signout", {}, "ru") })).toBeVisible();
    await expect(page.getByRole("heading", { level: 1 })).toContainText("Base");

    // Back to English from the Russian page, by tag since the words changed.
    await pickLanguage(page, "en");
    await expect(page).toHaveURL("/worlds/base?x=1&y=two");
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await openMenu(page);
    await expect(page.getByRole("button", { name: t("common.signout") })).toBeVisible();
  });

  test("signed out, on the sign-in page with a destination, and the destination survives", async ({ page, foreman }) => {
    await createAdmin(page);
    await page.context().clearCookies();
    await page.goto("/signin?next=%2Fworlds");
    await pickLanguage(page, "cs");

    await expect(page).toHaveURL("/signin?next=%2Fworlds");
    await expect(page.locator("html")).toHaveAttribute("lang", "cs");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(t("accounts.signin.title", {}, "cs"));

    await page.getByLabel(t("accounts.username.label", {}, "cs")).fill("admin");
    await page.getByLabel(t("accounts.password.label", {}, "cs")).fill(adminPassword);
    await page.getByRole("button", { name: t("accounts.signin.submit", {}, "cs") }).click();
    await expect(page).toHaveURL("/worlds");
    await expect(page.locator("html")).toHaveAttribute("lang", "cs");
    expect((await page.context().cookies(foreman.url)).find((c) => c.name === langCookie)?.value).toBe("cs");
  });

  test("on the first-run setup page", async ({ page }) => {
    await page.goto("/setup");
    await pickLanguage(page, "pl");
    await expect(page).toHaveURL("/setup");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(t("accounts.setup.title", {}, "pl"));
  });

  // SPEC 22.2, 14.17: the menu never sends the browser to another site, and a
  // value that is not a language changes nothing.
  test("the menu refuses a foreign destination and an unknown language", async ({ request }) => {
    for (const dest of ["https://evil.example/x", "//evil.example/x", "/\\evil.example"]) {
      const resp = await request.post("/language", { form: { lang: "de", return: dest }, maxRedirects: 0 });
      expect(resp.status(), dest).toBe(303);
      const to = resp.headers()["location"] ?? "";
      expect(to.startsWith("/") && !to.startsWith("//") && !to.startsWith("/\\"), `${dest} went to ${to}`).toBe(true);
    }
    const bad = await request.post("/language", { form: { lang: "tlh", return: "/" }, maxRedirects: 0 });
    expect(bad.status()).toBe(400);
    expect(bad.headers()["set-cookie"] ?? "").not.toContain(langCookie);
  });
});

// SPEC 22.4: a message that counts has every plural form its language needs.
// The check is against the platform's CLDR, not Foreman's own plural code.
test.describe("plural forms", () => {
  test("the platform's rules say what the tests expect", () => {
    const want: Record<string, Record<number, string>> = {
      en: { 1: "one", 2: "other", 5: "other", 21: "other" },
      de: { 1: "one", 2: "other", 5: "other", 21: "other" },
      fr: { 0: "one", 1: "one", 2: "other", 5: "other", 21: "other" },
      es: { 1: "one", 2: "other", 5: "other", 21: "other" },
      ru: { 1: "one", 2: "few", 5: "many", 11: "many", 21: "one", 22: "few" },
      pl: { 1: "one", 2: "few", 5: "many", 12: "many", 21: "many", 22: "few" },
      cs: { 1: "one", 2: "few", 5: "other", 21: "other" },
      "zh-Hans": { 1: "other", 2: "other", 5: "other", 21: "other" },
    };
    for (const [lang, counts] of Object.entries(want)) {
      for (const [n, cat] of Object.entries(counts)) expect(pluralCategory(lang as Lang, Number(n)), `${lang} ${n}`).toBe(cat);
    }
  });

  // Covers every counting message in the catalogue, now and as pages are converted.
  for (const lang of languages) {
    test(`every counted message in ${lang} has exactly the forms whole numbers need`, () => {
      const needed = new Set<string>();
      for (let n = 0; n < 1000; n++) needed.add(pluralCategory(lang, n));
      let counted = 0;
      for (const [key, entry] of Object.entries(catalogue(lang))) {
        if (typeof entry === "string") continue;
        counted++;
        expect(Object.keys(entry).sort(), `${lang} ${key}`).toEqual([...needed].sort());
        // Only 1 may drop the number from its form ("a problem"); 2, 5 and 21 always show it.
        for (const n of [2, 5, 21]) {
          expect(entry[pluralCategory(lang, n)], `${lang} ${key} for ${n}`).toContain("{count}");
        }
      }
      expect(counted, "counted messages").toBeGreaterThan(0);
    });
  }

  const slavic: Lang[] = ["ru", "pl", "cs"];

  // The setup page's error summary counts the problems: 1, 2 and 3.
  for (const lang of slavic) {
    test(`${lang}: the error summary heading counts 1, 2 and 3 problems`, async ({ page, foreman }) => {
      await chooseLanguage(page.context(), lang, foreman.url);
      const short = "short";
      const attempts: [number, { username: string; password: string; confirm: string }][] = [
        [1, { username: "", password: adminPassword, confirm: adminPassword }],
        [2, { username: "", password: short, confirm: short }],
        [3, { username: "", password: short, confirm: "other" }],
      ];
      for (const [count, f] of attempts) {
        await page.goto("/setup");
        await page.locator("#username").fill(f.username);
        await page.locator("#password").fill(f.password);
        await page.locator("#confirm").fill(f.confirm);
        await page.locator("form.panel button[type=submit]").click();
        await expect(page.locator("#error-summary li")).toHaveCount(count);
        await expect(page.locator("#error-summary h2")).toHaveText(
          `${t("common.error.label", {}, lang)} ${t("common.summary.heading", { count }, lang)}`,
        );
        await checkPage(page);
      }
    });

    // The password hint counts characters; the number comes from the page.
    test(`${lang}: the password hint uses the plural form of the number it shows`, async ({ page, foreman }) => {
      await chooseLanguage(page.context(), lang, foreman.url);
      await page.goto("/setup");
      const shown = await page.locator("#password-hint").innerText();
      const count = Number(/\d+/.exec(shown)?.[0]);
      expect(count).toBeGreaterThan(1);
      expect(shown).toBe(t("accounts.setup.password.hint", { count }, lang));
    });

    // The rate-limit message counts minutes: about fifteen, the teens case.
    test(`${lang}: the rate-limit message uses the plural form of its minutes`, async ({ page, foreman }) => {
      await createAdmin(page);
      await page.context().clearCookies();
      await chooseLanguage(page.context(), lang, foreman.url);
      await page.goto("/signin");
      const attempt = async (password: string) => {
        await page.locator("#username").fill("admin");
        await page.locator("#password").fill(password);
        await page.locator("form.panel button[type=submit]").click();
      };
      for (let i = 0; i < 5; i++) await attempt(`wrong password ${i}`);
      await attempt(adminPassword);
      // The refusal is summed up in a toast over the form (DESIGN 6, "Toasts").
      const shown = (await page.locator("#toasts .toast__text").innerText()).replace(/\s+/g, " ").trim();
      const count = Number(/\d+/.exec(shown)?.[0]);
      expect(count).toBeGreaterThan(0);
      expect(count).toBeLessThanOrEqual(15);
      expect(shown).toBe(`${t("common.error.label", {}, lang)} ${t("accounts.signin.ratelimited.minutes", { count }, lang)}`);
      await checkPage(page);
    });
  }
});

// SPEC 22.4: a size uses the language's decimal mark and its own unit text.
test.describe("sizes", () => {
  for (const lang of ["de", "fr"] as const) {
    test(`${lang}: a save's size has a decimal comma`, { tag: "@looks" }, async ({ page, foreman }) => {
      await createAdmin(page);
      seedWorld(foreman);
      const bytes = statSync(join(import.meta.dirname, "..", "..", "internal", "savefile", "testdata", "2.1.24-no-space-age.zip")).size;
      expect(bytes, "the fixture is in the kilobyte range").toBeGreaterThanOrEqual(10_000);
      expect(bytes).toBeLessThan(1_000_000);
      const kilo = (bytes / 1000).toFixed(1);

      await page.goto("/worlds/base/saves");
      await expect(page.locator("td.num").first()).toHaveText(t("common.bytes.kb", { n: kilo }));

      await chooseLanguage(page.context(), lang, foreman.url);
      await page.goto("/worlds/base/saves");
      const comma = kilo.replace(".", ",");
      await expect(page.locator("td.num").first()).toHaveText(t("common.bytes.kb", { n: comma }, lang));
      expect(comma).toContain(",");

      // The world page shows the whole folder's size the same way.
      await page.goto("/worlds/base");
      const unit = t("common.bytes.kb", { n: "NUM" }, lang).replace("NUM", "").trim();
      await expect(page.locator("dl.facts dd").last()).toHaveText(new RegExp(`^\\d+,\\d\\s*${unit}$`));
    });
  }
});

// The matrix of 320 px pages for ru and zh-Hans (see i18n-shared.ts).
test.describe("layout at 320 px in every language", () => {
  test.use({ fakeGameOn: true });
  oneProjectPerLanguage();

  for (const lang of ["ru", "zh-Hans"] as const) {
    for (const part of matrixParts) {
      test(layoutTitle(lang, part), { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
        await checkLayoutPart(page, foreman, fakeGame!, lang, part);
      });
    }
  }
});

// SPEC 17.2: a zone such as "GMT+5:45" is the widest clock text time.js writes,
// so at 200% text it must wrap onto its own line, not push the page wider.
test.describe("a wide time zone at 320 px and 200% text", () => {
  test.use({ fakeGameOn: true, timezoneId: "Asia/Kathmandu" });
  oneProjectPerLanguage();

  for (const lang of languages) {
    test(`${lang}: the saves and snapshot tables fit`, { tag: "@looks" }, async ({ page, foreman }) => {
      const failures: string[] = [];
      await page.setViewportSize({ width: 320, height: 640 });
      await createAdmin(page);
      seedWorld(foreman);
      await page.goto("/worlds/base/snapshots");
      await page.getByRole("button", { name: "Take snapshot" }).click();
      await expect(page.locator("#toasts").getByText(/^Done: Foreman took the snapshot/)).toBeVisible();
      await chooseLanguage(page.context(), lang, foreman.url);
      await sweep(page, lang, ["/worlds/base/saves", "/worlds/base/snapshots", "/snapshots"], failures);
      await page.goto("/worlds/base/saves");
      await expect(page.locator("td time").first()).toContainText("+5:45");
      // A stacked size sits under its label at the start of the line, not at the end.
      await setTextSize(page, 200);
      const align = await page.locator("td.num").first().evaluate((el) => getComputedStyle(el).textAlign);
      expect(align, "text-align of a stacked size").toMatch(/^(start|left)$/);
      expect(failures, "pages that break at 320 px").toEqual([]);
    });
  }
});

// The first-run page has no admin yet, so it needs a Foreman of its own.
test.describe("first-run setup at 320 px in every language", () => {
  oneProjectPerLanguage();
  for (const lang of languages) {
    test(`${lang}: the setup page fits at 100% and 200% text, also with its error summary`, { tag: "@looks" }, async ({ page, foreman }) => {
      const failures: string[] = [];
      await page.setViewportSize({ width: 320, height: 640 });
      await chooseLanguage(page.context(), lang, foreman.url);
      await sweep(page, lang, ["/setup"], failures);

      // Three problems make the longest summary.
      await page.goto("/setup");
      await page.locator("#password").fill("short");
      await page.locator("#confirm").fill("other");
      await page.locator("form.panel button[type=submit]").click();
      await expect(page.locator("#error-summary li")).toHaveCount(3);
      for (const size of textSizes) {
        await setTextSize(page, size);
        await checkCase(page, `${lang} /setup with errors at ${size}%`, failures);
      }
      expect(failures, "pages that break at 320 px").toEqual([]);
    });
  }
});

// SPEC 22.3: the game's own words stay English, marked so a screen reader
// speaks them in English whatever language the page is in.
test.describe("game text carries lang=en", () => {
  test.use({ fakeGameOn: true });

  test("the log pane and the console history are English in every language", async ({ page, foreman, fakeGame }) => {
    const live = { timeout: 20_000 };
    await createAdmin(page);
    seedWorld(foreman);
    await fakeGame!.call("/image", { ref: image21, on: true });
    await page.goto("/");
    await page.getByRole("button", { name: "Start server" }).click();
    await expect(page.locator("main h1 .state")).toHaveText("Running", live);
    await fakeGame!.call("/join", { name: "foreman-base", player: "alice" });
    await page.goto("/console");
    await page.getByLabel("Command").fill("/players online");
    await page.getByLabel("Command").press("Enter");
    await expect(page.getByRole("region", { name: "Console history" }).locator("pre")).toContainText("Online players");

    // The language of the nearest element that names one, for each piece of game text.
    const langOf = (loc: Locator) => loc.evaluate((el) => el.closest("[lang]")?.getAttribute("lang"));

    for (const lang of languages) {
      await chooseLanguage(page.context(), lang, foreman.url);
      await page.goto("/console");
      await expect(page.locator("html")).toHaveAttribute("lang", lang);
      // The page's own words carry the page language, so the check below is not vacuous.
      expect(await langOf(page.getByRole("heading", { level: 1 })), `${lang} heading`).toBe(lang);

      const logLine = page.locator(".log pre > span", { hasText: "alice joined the game" }).first();
      await expect(logLine, `${lang} log line`).toBeVisible(live);
      expect(await langOf(logLine), `${lang} log line`).toBe("en");
      expect(await langOf(page.locator(".log pre").first()), `${lang} log pane`).toBe("en");

      const reply = page.locator(".console-history pre").first();
      await expect(reply, `${lang} reply`).toContainText("Online players");
      expect(await langOf(reply), `${lang} console reply`).toBe("en");
    }

    // A line that arrives while the page is open goes into the same English block.
    await page.goto("/console");
    await fakeGame!.call("/join", { name: "foreman-base", player: "bob" });
    const fresh = page.locator(".log pre > span", { hasText: "bob joined the game" }).first();
    await expect(fresh).toBeVisible(live);
    expect(await langOf(fresh)).toBe("en");
  });
});
