import { expect } from "./foreman.js";
import type { Locator } from "@playwright/test";

// DESIGN 7.1, "While a request runs": every button that waits on a request is
// busy the same way (window.foremanBusy, swap.js). It is aria-disabled and
// aria-busy, never disabled, so it keeps focus; it draws the turning ring
// before its words in its own colours, not the faded unavailable look; and
// its words stay its name. Playwright counts aria-disabled as disabled, so a
// press on it in a test is forced. A link into the mods plan waits as a
// button does while the plan loads.
export async function expectBusy(button: Locator, name?: string) {
  await expect(button).toHaveAttribute("aria-busy", "true");
  await expect(button).toHaveAttribute("aria-disabled", "true");
  // A link into the mods plan waits the same way, and has no disabled.
  if (await button.evaluate((b) => b instanceof HTMLButtonElement)) await expect(button).toHaveJSProperty("disabled", false);
  await expect(button).toBeFocused();
  if (name) await expect(button).toHaveAccessibleName(name);
  const look = await button.evaluate((b) => {
    const ring = getComputedStyle(b, "::before");
    return { ring: ring.content, edge: ring.borderTopStyle, opacity: getComputedStyle(b).opacity };
  });
  expect(look.ring, "the ring is drawn").toBe('""');
  expect(look.edge, "the ring is drawn").toBe("solid");
  expect(look.opacity, "busy is not the unavailable look").toBe("1");
}

// Idle again: neither attribute is left behind, nor the ring's room.
export async function expectIdle(button: Locator) {
  await expect(button).not.toHaveAttribute("aria-busy", /.*/);
  await expect(button).not.toHaveAttribute("aria-disabled", /.*/);
  await expect(button).not.toHaveAttribute("data-busy-room", /.*/);
  await expect(button).not.toHaveAttribute("data-busy-bare", /.*/);
}
