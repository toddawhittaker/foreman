import { test, expect, createAdmin, seedWorld, seedSecond, checkPage } from "./foreman.js";
import { expectIdle } from "./busy.js";
import type { Page } from "@playwright/test";

// DESIGN 7.1, "While a request runs": every button that waits on a request
// is busy the same way, a plain post's too, from its submit until the next
// page comes, and one that runs past a second says "Working". A second
// press sends nothing and says nothing new: the busy toast is for a press
// on another control while a change runs. A stopped load leaves
// the page idle again: at once with the Navigation API, and only then, as
// a slow answer must not be sent twice; without it after two minutes, with
// a toast that says the change may still be running. A post whose answer is
// a file, a get, a post into another tab and sign-out are never held. A
// drop zone's Clear is held, not disabled, while its file uploads (DESIGN
// 7.10).
test.use({ fakeGameOn: true });

// The page reports each button that turns busy or idle, what #announcer
// says, and "sent" once a submit has been seen through, after swap.js has
// marked its button or not. A page on its way out is out of the test's
// reach, so it reports instead, and with stop it then stops its own load,
// as Esc would. reporting is called once per test, observe on each page.
async function reporting(page: Page): Promise<string[]> {
  const seen: string[] = [];
  await page.exposeFunction("report", (s: string) => seen.push(s));
  return seen;
}
async function observe(page: Page, stop = false) {
  await page.evaluate((stop) => {
    const report = (window as unknown as { report: (s: string) => void }).report;
    new MutationObserver((changes) => {
      for (const c of changes) {
        const el = c.target as Element;
        report(`${el.getAttribute("aria-busy") === "true" ? "busy" : "idle"} ${el.textContent!.trim()}`);
      }
    }).observe(document.body, { attributes: true, attributeFilter: ["aria-busy"], subtree: true });
    const said = document.getElementById("announcer")!;
    new MutationObserver(() => report(`said ${said.textContent}`)).observe(said, { childList: true, characterData: true, subtree: true });
    window.addEventListener("submit", () => setTimeout(() => setTimeout(() => {
      report("sent");
      if (stop) window.stop();
    })));
  }, stop);
}

const emptyZip = Buffer.concat([Buffer.from("PK\x05\x06"), Buffer.alloc(18)]);

test("a plain post's button is busy until the next page, and a second press sends nothing", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second/delete");
  let posts = 0;
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/worlds/second/delete", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    await held;
    await route.continue();
  });
  // While its post is held the page is on its way out, and the test cannot
  // reach into it, so the page reports what it shows: the button's busy
  // attributes, whether it is disabled and focused, and any busy toast.
  // After the second press, which the window sees before swap.js drops it,
  // the page stops its own load, as Esc would.
  const seen: string[] = [];
  await page.exposeFunction("report", (s: string) => seen.push(s));
  await page.evaluate(() => {
    const report = (window as unknown as { report: (s: string) => void }).report;
    const b = document.querySelector<HTMLButtonElement>("main button.button--danger")!;
    const state = () => `busy=${b.getAttribute("aria-busy")} held=${b.getAttribute("aria-disabled")} disabled=${b.disabled} focused=${document.activeElement === b}`;
    new MutationObserver(() => report(state())).observe(b, { attributes: true, attributeFilter: ["aria-busy", "aria-disabled"] });
    const said = document.getElementById("announcer")!;
    new MutationObserver(() => report(`said ${said.textContent}`)).observe(said, { childList: true, characterData: true, subtree: true });
    new MutationObserver(() => {
      if (document.querySelector('#toasts [data-toast-key="swap-busy"]')) report("toast");
    }).observe(document.getElementById("toasts")!, { childList: true });
    let presses = 0;
    window.addEventListener("click", (e) => {
      if (e.target !== b || ++presses < 2) return;
      setTimeout(() => {
        report("pressed again");
        window.stop();
      }, 300);
    }, true);
  });
  const button = page.getByRole("button", { name: "Delete world" });
  await button.focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => seen).toContain("busy=true held=true disabled=false focused=true");
  // Past a second, a screen reader hears that it runs.
  await expect.poll(() => seen).toContain("said Working");
  // A second press sends nothing, and says nothing new: the ring and
  // "Working" already say it runs (DESIGN 7.1).
  await page.keyboard.press("Enter");
  await expect.poll(() => seen).toContain("pressed again");
  // The stopped load leaves this page live, so the button is ready again.
  await expect.poll(() => seen).toContain("busy=null held=null disabled=false focused=true");
  expect(seen, "no busy toast for the same button").not.toContain("toast");
  expect(posts, "the second press is not sent").toBe(1);
  release();
  await expectIdle(button);
});

test("a drop zone's Clear is held, not disabled, while its file uploads", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/favorites");
  await page.locator("#favorite-file").setInputFiles({ name: "pack.zip", mimeType: "application/zip", buffer: emptyZip });
  const chosen = page.locator(".dropzone__chosen");
  await expect(chosen).toContainText("pack.zip");
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/favorites/import", async (route) => {
    await held;
    await route.continue();
  });
  await page.getByRole("button", { name: "Import favorite" }).click();
  const clear = chosen.getByRole("button", { name: /^Clear/ });
  await expect(clear).toHaveAttribute("aria-disabled", "true");
  await expect(clear).toHaveJSProperty("disabled", false);
  await expect(clear).not.toHaveAttribute("aria-busy", /.*/);
  await clear.click({ force: true });
  await expect(chosen).toContainText("pack.zip");
  release();
  // The answer refuses the empty file in place; the zone takes files again.
  await expect(page.locator(".dropzone--sending")).toHaveCount(0);
});

test("a post whose answer is a file, a get and a post into a new tab leave their button idle", async ({ page, foreman }) => {
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  const seen = await reporting(page);

  // The world export's answer is the file; the page stays as it was.
  await page.goto("/worlds/base");
  await observe(page);
  const download = page.waitForEvent("download");
  const exportButton = page.getByRole("button", { name: "Export world", exact: true });
  await exportButton.click();
  await download;
  await expect.poll(() => seen).toContain("sent");
  await expectIdle(exportButton);

  // A get, here the audit log's filter.
  seen.length = 0;
  await page.goto("/settings/audit-log");
  await observe(page, true);
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/settings/audit-log?*", async (route) => {
    await held;
    await route.continue();
  });
  await page.getByRole("button", { name: "Filter" }).click();
  await expect.poll(() => seen).toContain("sent");
  release();

  // A post into another tab leaves this page here; its answer is stubbed,
  // so nothing is deleted.
  seen.length = 0;
  await page.goto("/worlds/second/delete");
  await observe(page);
  await page.context().route("**/worlds/second/delete", (route) => (route.request().method() === "POST" ? route.fulfill({ body: "posted" }) : route.continue()));
  await page.locator("main form[method=post]").first().evaluate((f) => f.setAttribute("target", "_blank"));
  const popup = page.waitForEvent("popup");
  const del = page.getByRole("button", { name: "Delete world" });
  await del.click();
  await (await popup).close();
  await expect.poll(() => seen).toContain("sent");
  await expectIdle(del);

  expect(seen.filter((s) => s.startsWith("busy")), "no button turned busy").toEqual([]);
});

test("every busy button draws the ring, the user menu's too, and the page passes its checks", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/general");
  await page.locator("details.menu > summary").click();
  await page.locator("details.menu__langs > summary").click();
  const dark = page.getByRole("button", { name: "Dark" });
  const lang = page.locator("details.menu__langs button").first();
  for (const b of [dark, lang]) {
    await b.evaluate((el) => (window as unknown as { foremanBusy: (b: Element, on: boolean) => void }).foremanBusy(el, true));
    const ring = await b.evaluate((el) => {
      const r = getComputedStyle(el, "::before");
      return `${r.content} ${r.borderTopStyle} ${r.animationName}`;
    });
    expect(ring, "the ring is drawn").toBe('"" solid spin');
  }
  await checkPage(page);
});

test("sign-out is never held busy", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/general");
  const seen = await reporting(page);
  await observe(page, true);
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/signout", async (route) => {
    await held;
    await route.continue();
  });
  await page.locator("details.menu > summary").click();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect.poll(() => seen).toContain("sent");
  expect(seen.filter((s) => s.startsWith("busy"))).toEqual([]);
  release();
});

// Without the Navigation API nothing reports a stopped load, so the wait
// ends after two minutes, longer than any plain post takes, and says in its
// own toast that the change may still be running, not the busy toast, which
// speaks of another change, so the button can be pressed again.
test("a stopped plain post is idle again after two minutes without the Navigation API, and says so", async ({ page, foreman }) => {
  await page.addInitScript(() => Object.defineProperty(window, "navigation", { value: undefined, configurable: true }));
  await page.clock.install();
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second/delete");
  const seen = await reporting(page);
  await observe(page);
  await page.evaluate(() => {
    const b = document.querySelector("main button.button--danger")!;
    new MutationObserver(() => {
      if (b.getAttribute("aria-busy") === "true") setTimeout(() => window.stop(), 100);
    }).observe(b, { attributes: true, attributeFilter: ["aria-busy"] });
  });
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/worlds/second/delete", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await held;
    await route.continue();
  });
  const button = page.getByRole("button", { name: "Delete world" });
  await button.click();
  await expect.poll(() => seen).toContain("busy Delete world");
  await page.clock.fastForward(1000);
  await expect.poll(() => seen).toContain("said Working");
  // The load is stopped; this page is live again, and still busy, past
  // the 15 seconds a slow answer can take.
  await page.clock.fastForward(30_000);
  await expect(button).toHaveAttribute("aria-busy", "true");
  await page.clock.fastForward(90_000);
  await expectIdle(button);
  await expect(page.locator("#announcer")).toHaveText("");
  await expect(page.locator('#toasts [data-toast-key="swap-waited"]')).toContainText("Your change may still be running.");
  await expect(page.locator('#toasts [data-toast-key="swap-busy"]')).toHaveCount(0);
  release();
});

// DESIGN 7.1, SPEC 17.19: with the Navigation API only a stopped load or a
// page brought back ends the wait, so a slow plain post, such as Generate
// step 3's save, which runs the game, keeps its button busy however long it
// takes, and a second press is never sent.
// The page is on its way out while its post is held, so the test cannot
// drive a fake clock in it; the post is held past 15 seconds of real time,
// which makes it slow.
test("a slow plain post stays busy past 15 seconds with the Navigation API", { tag: "@slow" }, async ({ page, foreman }) => {
  test.setTimeout(60_000);
  await createAdmin(page);
  seedWorld(foreman);
  seedSecond(foreman);
  await page.goto("/worlds/second/delete");
  const seen = await reporting(page);
  await observe(page);
  let posts = 0;
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route("**/worlds/second/delete", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    await held;
    await route.continue();
  });
  // A click would wait for the held navigation; a key press does not.
  await page.getByRole("button", { name: "Delete world" }).focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => seen).toContain("busy Delete world");
  await expect.poll(() => seen).toContain("said Working");
  await new Promise((r) => setTimeout(r, 16_000));
  expect(seen.filter((s) => s.startsWith("idle")), "the button stays busy").toEqual([]);
  release();
  await expect(page.getByRole("heading", { level: 1 })).not.toHaveText("Delete Second?");
  expect(posts).toBe(1);
});

// WCAG contrast of two computed rgb() colours.
function contrast(a: string, b: string): number {
  const lum = (c: string) => {
    const [r, g, bl] = c.match(/[\d.]+/g)!.slice(0, 3).map((v) => {
      const x = Number(v) / 255;
      return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// DESIGN 7.1: a link or button with no padding to give draws no ring, so
// its busy look is a 2 px dotted underline in its full text colour, on a
// link the page draws without an underline too, the accent tint behind its
// words, and a progress pointer. It takes no room: at 320 px nothing in the
// line or under it moves. Its words keep at least 4.5:1 on the tint in
// both themes.
test("a bare busy link and button look busy and move nothing at 320 px", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await createAdmin(page);
  await page.goto("/settings/general");
  const looks = await page.evaluate(() => {
    const main = document.querySelector("main")!;
    const p = document.createElement("p");
    p.innerHTML = 'Words before <a href="#" id="bare-link">a link in a sentence</a>, <a href="#" id="bare-plain" style="text-decoration: none">a link drawn with no underline</a> and <button type="button" id="bare-button" style="padding: 0; border: 0; background: none; min-inline-size: 0; min-block-size: 0">a bare button</button>, then words after that run on to the next line.';
    main.prepend(p);
    const after = document.createElement("p");
    after.textContent = "The line under it.";
    p.after(after);
    const busy = (window as unknown as { foremanBusy: (b: Element, on: boolean) => void }).foremanBusy;
    const style = (el: Element) => {
      const s = getComputedStyle(el);
      return `${s.textDecorationLine} ${s.textDecorationStyle} ${s.textDecorationThickness} ${s.textDecorationColor} ${s.cursor}`;
    };
    const boxes = () => [p, after, ...p.querySelectorAll("a, button")].map((el) => JSON.stringify(el.getBoundingClientRect()));
    const out: Record<string, { idle: string; busy: string; bare: boolean; color: string }> = {};
    const before = boxes();
    for (const id of ["bare-link", "bare-plain", "bare-button"]) {
      const el = document.getElementById(id)!;
      const idle = style(el);
      busy(el, true);
      out[id] = { idle, busy: style(el), bare: el.hasAttribute("data-busy-bare"), color: getComputedStyle(el).color };
    }
    return { out, moved: JSON.stringify(boxes()) !== JSON.stringify(before) };
  });
  expect(looks.moved, "no box changes").toBe(false);
  for (const [id, l] of Object.entries(looks.out)) {
    expect(l.bare, `${id} is bare`).toBe(true);
    expect(l.busy, `${id} looks different busy`).not.toBe(l.idle);
    expect(l.busy, `${id}'s underline is dotted, 2 px, in its full text colour`).toBe(`underline dotted 2px ${l.color} progress`);
  }
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    const tint = await page.evaluate(() => {
      const probe = document.createElement("span");
      probe.style.backgroundColor = "var(--color-accent-bg)";
      document.body.append(probe);
      const want = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return {
        want,
        got: ["bare-link", "bare-plain", "bare-button"].map((id) => {
          const s = getComputedStyle(document.getElementById(id)!);
          return { id, background: s.backgroundColor, color: s.color };
        }),
      };
    });
    for (const g of tint.got) {
      expect(g.background, `${g.id} takes the accent tint in ${colorScheme}`).toBe(tint.want);
      expect(contrast(g.color, g.background), `${g.id}'s words on the tint in ${colorScheme}`).toBeGreaterThanOrEqual(4.5);
    }
  }
});

// DESIGN 7.1, 6 "Forced colours": a busy button's ring is drawn in the
// colour of its own words, so on a link drawn as a button it is LinkText,
// as its words are, not ButtonText.
test("under forced colours a busy ring matches its words", async ({ page }) => {
  await createAdmin(page);
  await page.goto("/settings/general");
  await page.emulateMedia({ forcedColors: "active" });
  const looks = await page.evaluate(() => {
    const p = document.createElement("p");
    p.innerHTML = '<a href="#" class="button" id="ring-link">A link drawn as a button</a> <a href="#" class="button button--primary" id="ring-primary">A primary link</a> <button type="button" class="button" id="ring-button">A button</button> <a href="#" id="plain-link">A link</a>';
    document.querySelector("main")!.prepend(p);
    const busy = (window as unknown as { foremanBusy: (b: Element, on: boolean) => void }).foremanBusy;
    const out: Record<string, { words: string; ring: string }> = {};
    for (const id of ["ring-link", "ring-primary", "ring-button"]) {
      const el = document.getElementById(id)!;
      busy(el, true);
      out[id] = { words: getComputedStyle(el).color, ring: getComputedStyle(el, "::before").borderTopColor };
    }
    return { out, linkText: getComputedStyle(document.getElementById("plain-link")!).color, buttonText: getComputedStyle(document.getElementById("ring-button")!).color };
  });
  expect(looks.linkText, "the forced palette tells links from buttons").not.toBe(looks.buttonText);
  expect(looks.out["ring-link"]).toEqual({ words: looks.linkText, ring: looks.linkText });
  expect(looks.out["ring-button"]).toEqual({ words: looks.buttonText, ring: looks.buttonText });
  // A primary link's words are ButtonText (buttons.css), and so is its ring.
  expect(looks.out["ring-primary"]).toEqual({ words: looks.buttonText, ring: looks.buttonText });
});
