// Stop countdowns (SPEC 7.6). Counts each "N seconds left" down in place from
// its data-left, the milliseconds left by the server's clock when the page or
// the live update was sent, changing only that text, so the buttons beside it
// stay the same elements and a screen reader is not interrupted (DESIGN 7.6).
// The device's own clock is used only to measure time since then, so a
// device whose clock is wrong still shows the right time left. Without this
// script the text shows the time left when the page was sent.
(() => {
  "use strict";

  const t = window.foremanText;

  // When each countdown ends on this page's monotonic clock, set when the
  // element is first seen. A live update swaps in new elements, which carry
  // the server's time left afresh.
  const ends = new WeakMap();

  // The same words as the server's stepList.Left.
  function left(end) {
    const n = Math.ceil((end - performance.now()) / 1000);
    if (n <= 0) return t("server.step.ending_now");
    return t("server.step.seconds_left", { count: n });
  }

  // One timer for the page. New content is read at once as well, so the
  // time until the next tick is not lost from the count.
  function tick() {
    for (const el of document.querySelectorAll("[data-left]")) {
      let end = ends.get(el);
      if (end === undefined) {
        const ms = Number(el.dataset.left);
        if (!Number.isFinite(ms)) continue;
        end = performance.now() + ms;
        ends.set(el, end);
      }
      const text = left(end);
      if (el.textContent !== text) el.textContent = text;
    }
  }
  setInterval(tick, 250);
  document.addEventListener("htmx:load", tick);
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", tick);
  else tick();
})();
