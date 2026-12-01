// A selection bar's buttons wait for a ticked box: the bar shows, with the
// number ticked, once there is one. data-needs-tick names the boxes it
// counts ("snap" when empty). Select all, above the list, ticks or unticks
// every one of those boxes and shows ticked, mixed or unticked to match.
// Without script the buttons stay in view and enabled, Select all stays
// out of the page, and the server says when nothing was ticked. The number
// is aria-hidden, so a change the user makes is read out in words through
// #announcer, once per form, never on load (DESIGN 7.5, WCAG 4.1.3).
(() => {
  "use strict";
  // Each button and each form is set up once, now and in every part of the
  // page swapped in later (a form posted in place brings a new list).
  const forms = new WeakSet();
  window.foremanEach("[data-needs-tick]", (button) => {
    const form = button.form;
    if (!form) return;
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
    sync();
    if (!forms.has(form)) {
      forms.add(form);
      setUpForm(form);
    }
  });

  // Select all is bound once per form, whatever the number of buttons. Its
  // own change bubbles to the form, so each button's sync follows.
  function setUpForm(form) {
    announceChanges(form);
    const all = form.querySelector("[data-select-all]");
    const allBox = all && all.querySelector("input");
    if (!allBox) return;
    const name = form.querySelector("[data-needs-tick]").dataset.needsTick || "snap";
    all.hidden = false;
    allBox.addEventListener("change", () => {
      for (const box of form.querySelectorAll(`input[name="${name}"]`)) box.checked = allBox.checked;
    });
  }

  // A form has several buttons, each with its own sync; this one listener
  // says the count once. The bar's data-tick-text names the catalogue key,
  // and the page's language picks the plural form.
  function announceChanges(form) {
    const text = form.querySelector("[data-tick-text]");
    const first = form.querySelector("[data-needs-tick]");
    if (!text || !first) return;
    const name = first.dataset.needsTick || "snap";
    const ticked = () => form.querySelectorAll(`input[name="${name}"]:checked`).length;
    let last = ticked();
    form.addEventListener("change", () => {
      const now = ticked();
      if (now === last) return;
      last = now;
      window.foremanSay(window.foremanText(text.dataset.tickText, { count: now }));
    });
  }
})();
