// A click on a checkbox's or radio's words focuses the control, and the
// browser then scrolls it clear of the page's scroll padding: the room a
// sticky foot bar keeps clear for focus (shell.css, WCAG 2.4.11). A control
// in that room near the window's foot moved the whole page when chosen by
// mouse. Here a press on such a label focuses its control without scrolling;
// the click still checks it as before. Keyboard focus is untouched, so it
// still scrolls clear of the bar.
(() => {
  "use strict";
  document.addEventListener("mousedown", (e) => {
    if (e.button !== 0 || !(e.target instanceof Element)) return;
    const label = e.target.closest("label");
    const control = label && label.control;
    if (!control || control.disabled || (control.type !== "checkbox" && control.type !== "radio")) return;
    // A press on the control itself focuses it without scrolling already.
    if (e.target === control) return;
    e.preventDefault();
    control.focus({ preventScroll: true });
  });
})();
