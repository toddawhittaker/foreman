// The real-game picture on Generate (SPEC 5.6, 14.3), one planet drawn from a
// real game on request. preview.js calls foremanPreviewChart once its form is
// in, with the functions of the preview it uses, and gets back endChart.
// Load it before preview.js.
"use strict";

window.foremanPreviewChart = (shared) => {
  const { el, formEl, setBusy, newest, inTurn, announce, words } = shared;

  // The real-game picture (SPEC 5.6, 14.3): one planet drawn from a real game
  // on request, in the preview's turn. While it draws the form's actions wait,
  // as they do for Preview map, and the section is busy; a new draw or a change
  // of settings drops it. The result is said once. It takes the fast
  // picture's place until "Back to the fast preview".
  const chartActions = "#preview-button, #generate-button, #generate-default, #newmap-save, #preview-chart-button";
  const charted = newest();
  function chartBusy(on) {
    const wait = el("preview-chart-wait");
    if (wait) wait.hidden = !on;
    const slot = el("preview");
    if (slot) slot.setAttribute("aria-busy", on ? "true" : "false");
    setBusy(chartActions, on, el("preview-chart-button"), "preview-chart-wait");
  }
  function endChart() {
    if (!charted.pending) return;
    charted.drop();
    chartBusy(false);
  }
  function fastShown(on) {
    const list = document.querySelector("#preview section > ul.pictures");
    // The list's own display outranks the hidden attribute.
    if (list) list.style.display = on ? "" : "none";
    const offer = el("preview-chart-offer");
    if (offer) offer.hidden = !on;
  }
  // A busy action does nothing while the picture draws.
  document.addEventListener("click", (e) => {
    if (charted.pending && e.target.closest && e.target.closest(chartActions)) {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }, true);
  document.addEventListener("click", async (e) => {
    if (!e.target.closest) return;
    if (e.target.closest("#preview-chart-back")) {
      el("preview-chart").replaceChildren();
      fastShown(true);
      // The button pressed is gone, so focus goes to the one that drew the picture.
      const draw = el("preview-chart-button");
      if (draw) draw.focus();
      return;
    }
    if (!e.target.closest("#preview-chart-button") || charted.pending) return;
    const box = el("preview-chart-box");
    const body = new URLSearchParams(new FormData(formEl()));
    body.set("planet", box.dataset.planet);
    const req = charted.start();
    el("preview-chart").replaceChildren();
    chartBusy(true);
    const wait = el("preview-chart-wait");
    if (wait) announce(words(wait));
    let html = "";
    try {
      html = await inTurn(box.dataset.path, body, req.signal);
    } catch {
      if (req.signal.aborted) return;
    }
    if (req.stale()) return;
    req.done();
    chartBusy(false);
    const slot = el("preview-chart");
    const reply = html && new DOMParser().parseFromString(html, "text/html").getElementById("chart-reply");
    if (!reply) {
      // The server sent the box, so its bold word and its words are in the
      // page's language. An alert added after load is often missed (VoiceOver
      // on iOS), so the announcer says the box once and the box has no role.
      slot.replaceChildren(el("preview-chart-failed").content.cloneNode(true));
      announce(words(slot.querySelector(".message")));
      return;
    }
    slot.replaceChildren(...reply.childNodes);
    if (slot.querySelector("img")) {
      fastShown(false);
      el("preview-chart-back").focus();
      announce(box.dataset.ready);
      return;
    }
    const error = slot.querySelector(".message");
    if (error) announce(words(error));
  });

  return { endChart };
};
