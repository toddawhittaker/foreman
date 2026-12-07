// The user menu (DESIGN 6). It is a native details element, with the
// language list a details element inside it, and works without this script;
// the script closes it on Escape, on a click outside, and when focus moves
// on to something outside it, so that on a phone the open panel never
// covers the control that takes focus (WCAG 2.4.11). Escape inside the open
// language list folds the list first, back to its own row.
// The menu is found at each event, as a whole page drawn with htmx, such
// as the mods plan from a link or a page back from htmx's history, brings
// its own (SPEC 16.3).
(() => {
  "use strict";
  const menuOf = () => document.querySelector("details.menu");
  // The menu opens with its language list folded, as it was first drawn. It
  // folds as the menu opens, not as it closes, so that a closed menu is the
  // nearest closed details around a language button that had focus.
  document.addEventListener("click", (e) => {
    const menu = menuOf();
    if (!menu || !e.target.closest) return;
    if (e.target.closest("details.menu > summary") === menu.querySelector(":scope > summary")) {
      const langs = menu.querySelector("details.menu__langs");
      if (!menu.open && langs) langs.open = false;
      return;
    }
    if (menu.open && !menu.contains(e.target)) menu.open = false;
  });
  document.addEventListener("keydown", (e) => {
    const menu = menuOf();
    if (e.key !== "Escape" || !menu || !menu.open) return;
    const langs = menu.querySelector("details.menu__langs");
    if (langs && langs.open && langs.contains(document.activeElement)) {
      langs.open = false;
      langs.querySelector("summary").focus();
      return;
    }
    menu.open = false;
    menu.querySelector("summary").focus();
  });
  // A null relatedTarget is a press on a part that cannot take focus, which
  // the click handler above deals with; closing here would drop the press.
  document.addEventListener("focusout", (e) => {
    const menu = menuOf();
    if (!menu || !menu.open || !menu.contains(e.target)) return;
    if (e.relatedTarget && !menu.contains(e.relatedTarget)) menu.open = false;
  });
})();

// A row's More actions menu (details.row-menu) and the Server page's
// Emergency actions, which floats over the facts, work without this script
// too; the script closes an open one on Escape, returning focus to its
// button, on a click outside it, and when focus leaves it.
(() => {
  "use strict";
  const floats = "details:is(.row-menu, .emergency)[open]";
  const open = () => document.querySelectorAll(floats);
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    for (const m of open()) {
      m.open = false;
      if (m.contains(document.activeElement)) m.querySelector("summary").focus();
    }
  });
  document.addEventListener("click", (e) => {
    for (const m of open()) if (!m.contains(e.target)) m.open = false;
  });
  document.addEventListener("focusout", (e) => {
    const m = e.target.closest && e.target.closest(floats);
    if (m && e.relatedTarget && !m.contains(e.relatedTarget)) m.open = false;
  });
})();
