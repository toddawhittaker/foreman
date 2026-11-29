// A selection bar's buttons wait for a ticked box: the bar shows, with the
// number ticked, once there is one. data-needs-tick names the boxes it
// counts ("snap" when empty). Select all, above the list, ticks or unticks
// every one of those boxes and shows ticked, mixed or unticked to match.
// Without script the buttons stay in view and enabled, Select all stays
// out of the page, and the server says when nothing was ticked.
(() => {
  "use strict";
  for (const button of document.querySelectorAll("[data-needs-tick]")) {
    const form = button.form;
    if (!form) continue;
    const bar = button.closest("[data-select-bar]");
    const count = bar && bar.querySelector("[data-tick-count]");
    const name = button.dataset.needsTick || "snap";
    const boxes = () => form.querySelectorAll(`input[name="${name}"]`);
    const all = form.querySelector("[data-select-all]");
    const allBox = all && all.querySelector("input");
    const sync = () => {
      const total = boxes().length;
      const ticked = form.querySelectorAll(`input[name="${name}"]:checked`).length;
      button.disabled = ticked === 0;
      if (bar) bar.hidden = ticked === 0;
      if (count) count.textContent = String(ticked);
      if (allBox) {
        allBox.checked = total > 0 && ticked === total;
        allBox.indeterminate = ticked > 0 && ticked < total;
      }
    };
    form.addEventListener("change", sync);
    if (allBox && !allBox.dataset.ready) {
      allBox.dataset.ready = "true";
      all.hidden = false;
      allBox.addEventListener("change", () => {
        for (const box of boxes()) box.checked = allBox.checked;
        sync();
      });
    }
    sync();
  }
})();
