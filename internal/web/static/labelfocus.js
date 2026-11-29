// A click on a checkbox's or radio's words focuses the control, and the
// browser then scrolls it clear of the page's scroll padding: the room a
// sticky foot bar keeps clear for focus (shell.css, WCAG 2.4.11). A control
// in that room near the window's foot moved the whole page when chosen by
// mouse. Here the browser still focuses the control its own way, so text in
// the label can still be selected and the focus ring follows the browser's
// own rules, and the scroll that focus caused is undone in the same task,
// before the page is drawn. Keyboard focus is untouched, so it still scrolls
// clear of the bar.
(() => {
  "use strict";
  document.addEventListener("mousedown", (e) => {
    if (e.button !== 0 || !(e.target instanceof Element)) return;
    const label = e.target.closest("label");
    const control = label && label.control;
    if (!control || e.target === control || (control.type !== "checkbox" && control.type !== "radio")) return;
    const x = window.scrollX;
    const y = window.scrollY;
    const keep = () => {
      if (window.scrollX !== x || window.scrollY !== y) window.scrollTo(x, y);
    };
    control.addEventListener("focus", keep, { once: true });
    // The focus comes with the click; a press that ends elsewhere brings none.
    document.addEventListener("click", () => setTimeout(() => control.removeEventListener("focus", keep)), { once: true, capture: true });
  });
})();
