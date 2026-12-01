// Tab rows that scroll sideways (DESIGN 6, "Sub-navigation"): the current
// tab is brought fully into view, and data-more names the edge that has
// more tabs past it, so the style sheet can fade that edge. A row inside
// <main> comes again with each in-place swap, and is set up again.
(() => {
  "use strict";
  // One listener for every row. A row swapped away is let go when the next
  // one is set up, so a page swapped many times with no resize keeps none.
  const rows = new Map();
  const sweep = () => {
    for (const row of rows.keys()) if (!row.isConnected) rows.delete(row);
  };
  window.addEventListener("resize", () => {
    sweep();
    for (const mark of rows.values()) mark();
  });
  window.foremanEach(".subnav :is(ul, ol), .tablist", (row) => {
    sweep();
    const mark = () => {
      const max = row.scrollWidth - row.clientWidth;
      // Scroll positions are fractional, and negative in right-to-left text.
      const at = Math.abs(row.scrollLeft);
      const start = at > 1;
      const end = max - at > 1;
      if (start && end) row.dataset.more = "both";
      else if (start) row.dataset.more = "start";
      else if (end) row.dataset.more = "end";
      else delete row.dataset.more;
    };
    const current = row.querySelector("[aria-current], :checked + *, [aria-selected='true']");
    const reveal = () => {
      // Only the row scrolls, never the page, which a swap may have left
      // anywhere; its scroll padding keeps the tab clear of the faded edge.
      if (current && row.scrollWidth > row.clientWidth) {
        const s = getComputedStyle(row);
        const box = row.getBoundingClientRect();
        const r = current.getBoundingClientRect();
        const left = box.left + (parseFloat(s.scrollPaddingLeft) || 0);
        const right = box.right - (parseFloat(s.scrollPaddingRight) || 0);
        if (r.left < left) row.scrollLeft -= left - r.left;
        else if (r.right > right) row.scrollLeft += r.right - right;
      }
      mark();
    };
    reveal();
    // The tabs widen once the web fonts arrive, which can push the current one part way out again.
    document.fonts.ready.then(reveal);
    row.addEventListener("scroll", mark, { passive: true });
    rows.set(row, mark);
  });
})();

// A disclosure that is folded only on a phone (the Server page's Emergency
// actions): on a wide screen the script opens it and marks it, so the style
// sheet hides its summary. Without the script it stays a working disclosure.
// data-open-wide may name the width, such as "64rem" for the Mods page's
// tools, which sit in a rail only once the list has room beside them.
(() => {
  "use strict";
  const queries = new Map();
  const wideFor = (el) => {
    const at = el.dataset.openWide || "40rem";
    if (!queries.has(at)) {
      const q = window.matchMedia(`(min-width: ${at})`);
      q.addEventListener("change", () => apply());
      queries.set(at, q);
    }
    return queries.get(at);
  };
  const apply = () => {
    for (const el of document.querySelectorAll("details[data-open-wide]")) {
      if (wideFor(el).matches) {
        el.open = true;
        el.setAttribute("data-wide", "");
      } else if (el.hasAttribute("data-wide")) {
        el.open = false;
        el.removeAttribute("data-wide");
      }
    }
  };
  apply();
  document.addEventListener("htmx:afterSwap", apply);
})();
