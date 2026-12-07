// The user menu's About item (DESIGN 6, "User menu"). Without this script it
// is a link to the About page. With it, the item opens the same content in
// the page's native modal dialog: the browser moves focus into it, keeps it
// inside and closes the dialog on Escape. When it closes, focus goes back to
// the menu's button: the menu closes as focus moves into the dialog, and a
// closed menu hides its items. The dialog and the item are found at each
// press, as a whole page drawn with htmx, such as the mods plan from a link
// or a page back from htmx's history, brings its own (SPEC 16.3).
(() => {
  "use strict";
  const dialogOf = () => {
    const dialog = document.getElementById("about-dialog");
    return dialog && typeof dialog.showModal === "function" ? dialog : null;
  };

  // On the window in the capture phase, so it runs ahead of any page's own
  // document-level link handlers whatever the script order (Generate asks
  // before leaving the page): opening the dialog leaves nothing.
  window.addEventListener("click", (e) => {
    if (e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    if (!e.target.closest || !e.target.closest("a[data-about]")) return;
    const dialog = dialogOf();
    const close = document.getElementById("about-close");
    if (!dialog || !close) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    dialog.showModal();
    close.focus();
  }, true);

  document.addEventListener("click", (e) => {
    const dialog = dialogOf();
    if (!dialog || !dialog.open) return;
    // The close button, or a press on the dim area outside the box, which
    // the dialog element itself receives.
    if (e.target === dialog || (e.target.closest && e.target.closest("#about-close"))) dialog.close();
  });
  // The browser keeps focus out of the page behind the dialog, but Tab from its
  // last control would leave the document for the browser's own controls. The
  // dialog wraps instead, both ways, so focus stays inside it.
  document.addEventListener("keydown", (e) => {
    const dialog = dialogOf();
    if (e.key !== "Tab" || !dialog || !dialog.open) return;
    const items = [...dialog.querySelectorAll("a[href], button:not([disabled])")];
    if (items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  });
  // "close" does not bubble, so it is caught on the way down.
  document.addEventListener("close", (e) => {
    if (e.target !== dialogOf()) return;
    const link = document.querySelector("a[data-about]");
    const summary = link && link.closest("details") && link.closest("details").querySelector(":scope > summary");
    if (summary) summary.focus();
  }, true);
})();
