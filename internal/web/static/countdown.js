// Stop countdowns (SPEC 7.6). Counts each "N seconds left" down in place from
// its data-left, the milliseconds left by the server's clock when the page or
// the live update was sent, changing only that text, so the buttons beside it
// stay the same elements and a screen reader is not interrupted (DESIGN 7.6).
// The device's clock only measures the time since then: an offset in it
// cancels out, so a device whose clock is wrong still shows the right time
// left. The wall clock is used, not performance.now, which stands still
// while a device sleeps. Without this script the text shows the time left
// when the page was sent.
(() => {
  "use strict";

  const t = window.foremanText;

  // The same words as the server's stepList.Left.
  function left(end) {
    const n = Math.ceil((end - Date.now()) / 1000);
    if (n <= 0) return t("server.step.ending_now");
    return t("server.step.seconds_left", { count: n });
  }

  // One timer for the page. New content is read at once as well, so the
  // time until the next tick is not lost from the count. Each element's end
  // is set when it is first seen; a live update swaps in new elements, which
  // carry the server's time left afresh.
  function tick() {
    for (const el of document.querySelectorAll("[data-left]")) {
      if (!el.dataset.end) {
        const ms = Number(el.dataset.left);
        if (!Number.isFinite(ms)) continue;
        el.dataset.end = String(Date.now() + ms);
      }
      const text = left(Number(el.dataset.end));
      if (el.textContent !== text) el.textContent = text;
    }
  }
  setInterval(tick, 250);
  document.addEventListener("htmx:load", tick);
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", tick);
  else tick();
})();
