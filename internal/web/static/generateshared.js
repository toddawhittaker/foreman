// What the Generate page's two scripts, generate.js and preview.js, share
// (SPEC 5.6; DESIGN 8.6 to 8.8): starting once the form is in, the buttons a
// run marks busy, and which htmx requests redraw the settings. Load it
// before either.
"use strict";

window.foremanGenerate = (() => {
  // Step 3 of the guided Generate loads its form after the page (SPEC 5.6),
  // so a script starts once the form is in; every other page starts at
  // once. waiting(load) runs while the form loads; what it returns is
  // passed to started, which runs after start.
  function whenForm(start, hooks = {}) {
    document.addEventListener("DOMContentLoaded", () => {
      const load = document.getElementById("newmap-load");
      if (!load) {
        start();
        return;
      }
      const kept = hooks.waiting ? hooks.waiting(load) : undefined;
      document.body.addEventListener("htmx:afterSettle", function loaded() {
        if (document.getElementById("newmap-load") || !document.getElementById("generate-form")) return;
        document.body.removeEventListener("htmx:afterSettle", loaded);
        start();
        if (hooks.started) hooks.started(kept);
      });
    });
  }

  // While a run is on its way the actions in selector are held with
  // aria-disabled rather than disabled, so they stay in the tab order, and
  // the one that sent it is busy (window.foremanBusy, swap.js), so it keeps
  // focus and shows the ring. Off clears both.
  function setBusy(selector, on, pressed) {
    document.querySelectorAll(selector).forEach((b) => {
      if (on) b.setAttribute("aria-disabled", "true");
      else window.foremanBusy(b, false);
    });
    if (on) window.foremanBusy(pressed, true);
  }
  const isBusy = (b) => Boolean(b) && b.getAttribute("aria-disabled") === "true";

  // Generate and step 3 each redraw their settings at their own refresh path.
  const refreshPath = /\/(generate|new-map)\/refresh$/;
  const requestPath = (e) => (e.detail.pathInfo ? e.detail.pathInfo.requestPath : "");
  const isRefresh = (e) => refreshPath.test(requestPath(e));

  return { whenForm, setBusy, isBusy, refreshPath, requestPath, isRefresh };
})();
