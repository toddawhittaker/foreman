import { test, expect, createAdmin, seedWorld, seedSecond } from "./foreman.js";
import { expectIdle } from "./busy.js";

// DESIGN 7.1, "While a request runs": every button that waits on a request
// is busy the same way, a plain post's too, from its submit until the next
// page comes. A second press sends nothing and says so in the busy toast. A
// stopped load leaves the page idle again. A drop zone's Clear is held,
// not disabled, while its file uploads (DESIGN 7.10).
test.use({ fakeGameOn: true });

const emptyZip = Buffer.concat([Buffer.from("PK\x05\x06"), Buffer.alloc(18)]);

test("a plain post's button is busy until the next page, and a second press says so", async ({ page, foreman }) => {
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
  // attributes, whether it is disabled and focused, and the busy toast.
  // Once the toast shows, the page stops its own load, as Esc would.
  const seen: string[] = [];
  await page.exposeFunction("report", (s: string) => seen.push(s));
  await page.evaluate(() => {
    const report = (window as unknown as { report: (s: string) => void }).report;
    const b = document.querySelector<HTMLButtonElement>("main button.button--danger")!;
    const state = () => `busy=${b.getAttribute("aria-busy")} held=${b.getAttribute("aria-disabled")} disabled=${b.disabled} focused=${document.activeElement === b}`;
    new MutationObserver(() => report(state())).observe(b, { attributes: true, attributeFilter: ["aria-busy", "aria-disabled"] });
    new MutationObserver(() => {
      if (!document.querySelector('#toasts [data-toast-key="swap-busy"]')) return;
      report("toast");
      setTimeout(() => window.stop(), 100);
    }).observe(document.getElementById("toasts")!, { childList: true });
  });
  const button = page.getByRole("button", { name: "Delete world" });
  await button.focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => seen).toContain("busy=true held=true disabled=false focused=true");
  // A second press sends nothing and shows the busy toast.
  await page.keyboard.press("Enter");
  await expect.poll(() => seen).toContain("toast");
  // The stopped load leaves this page live, so the button is ready again.
  await expect.poll(() => seen).toContain("busy=null held=null disabled=false focused=true");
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
