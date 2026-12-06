// A list that changes in place moves what it shifts rather than jump
// (DESIGN 6, Motion; decision 2026-11-29). When htmx swaps in one of the
// lists below (the mod plan's review, the Plan panel, the search results,
// the Overview's players), or a live update swaps one in by server-sent
// events (the Server page's players and newest snapshots), each part on the
// page is measured where it shows, htmx swaps the new list in, and each part starts from where it was and eases to its new place
// with a transform only (FLIP, as toast.js does). A part that is new waits
// while the slides open its room, then fades and slides in; one that is gone fades out where it was while those after
// it slide into its place. All of it takes 330 ms, ease-out. When what comes
// or goes shows in the window, the window stays where it is and the control
// in use moves with its part, which slides with the rest (the page scrolls
// only to keep that control in view); when it is all out of the window, the
// control keeps its place and the page scrolls by what it moved.
// A live update has no control in use and never moves focus. When the list's top is above the
// window's, the first of its rows that shows in the window and is still
// there after the swap keeps its place in the window (else the first thing
// after the list that shows): the window scrolls by what that one moved, so
// what it shows stays still, with motion or without. Not when the swap moved
// focus (live.js sends it to a heading), whose own scroll stands.
// Under reduced motion it all lands at once. A page load is not eased.
(() => {
  "use strict";
  const slideMs = 330;
  const enterPx = 8;
  // How far through the eased slide a new part starts to show: 0.85 of the
  // way comes about 220 ms in, so it fades in over the last 110 ms.
  const enterAt = 0.85;
  const easing = "ease-out";
  const still = window.matchMedia("(prefers-reduced-motion: reduce)");

  // Each list by the id htmx swaps, and the parts that move in it. A part
  // may hold another (a mod in the plan holds what it needs); the inner one
  // moves by what it moved less what its holder did, so they add up.
  const zones = {
    "mod-plan": {
      parts: [
        "#mod-plan > :not(section)",
        ".confirm__main > :not(fieldset)",
        ".confirm__main fieldset > :not(input)",
        ".confirm__side > :not(ol)",
        "ol.plan-steps > li",
        ".confirm__act > :not(.actions)",
        ".confirm__act > .actions > *",
        ".confirm__changes > :not(dl, details, noscript)",
        ".plan-groups dt",
        ".plan-row",
        ".confirm__changes>details>summary",
        ".form-foot > *",
      ],
    },
    "plan-panel": {
      parts: ["#plan-panel > :not(details)", "#plan-list > :not(ul)", ".plan-tree__pick", ".plan-tree__dep", ".plan-tree__note", ".plan-tree__warn"],
      // The phone's folded list keeps its open state through the redraw
      // (modsearch.js), so its rows are measured open on both sides.
      keepOpen: "#plan-list",
      // The list of picks scrolls in its own box; the redraw keeps its place,
      // unless it brings a pick in: the newest shows at the list's top
      // (DESIGN 8.11), so the list goes there.
      scrolls: ".plan-tree",
      newest: ".plan-tree__pick",
    },
    results: {
      parts: ["#results > :not(.mod-found__list)", ".mod-found__list > :not(ul)", ".hit"],
    },
    // The live lists: each reply is the list's content (inner), not the list.
    // A row is keyed by its player's name or its snapshot's.
    // beside: the Server page's other column, which a scroll for the list
    // would move.
    "server-players": { parts: ["#server-players > *", "#server-players-table>tbody>tr"], inner: true, beside: ".server-grid > :not(.server-players-panel)" },
    "server-snaps": { parts: ["#server-snaps > *", ".recent-snaps__list > li"], inner: true, beside: ".server-grid > .server-players-panel" },
    "save-players": { parts: ["#save-players > *", "#save-players-table>tbody>tr"], inner: true },
  };
  // The look a part keeps when it fades out from outside its list.
  const kept = [
    "display", "boxSizing", "color", "backgroundColor", "fontFamily", "fontSize", "fontWeight", "lineHeight",
    "paddingTop", "paddingRight", "paddingBottom", "paddingLeft", "borderTop", "borderRight", "borderBottom",
    "borderLeft", "borderRadius", "gap", "flexDirection", "flexWrap", "alignItems", "justifyContent", "listStyleType",
  ];
  const mine = new Set();

  const shown = (r) => r.width || r.height;
  const own = (el) => el.dataset.flip || el.id;
  const meets = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

  // The nearest box between a part and its list that clips what overflows
  // it, or null.
  function scrollBox(el, root, seen) {
    for (let up = el.parentElement; up && up !== root; up = up.parentElement) {
      if (!seen.has(up)) {
        const cs = getComputedStyle(up);
        seen.set(up, cs.overflowX !== "visible" || cs.overflowY !== "visible");
      }
      if (seen.get(up)) return up;
    }
    return null;
  }

  // How a box is found again in the redrawn list: by its id, else its tag
  // and classes.
  const sel = (el) => (el.id ? `#${CSS.escape(el.id)}` : el.tagName.toLowerCase() + [...el.classList].map((c) => `.${CSS.escape(c)}`).join(""));

  // A part is known across the swap by its data-flip key or its id, never
  // its words, which a redraw may change (a group's title, the kept count),
  // and by the keys of the parts that hold it. The templates key every part;
  // one they missed lands at once.
  function keyed(root, zone, look) {
    const out = new Map();
    const els = [...root.querySelectorAll(zone.parts.join(", "))];
    const set = new Set(els);
    const path = new Map();
    const clips = new Map();
    for (const el of els) {
      if (el.matches(".visually-hidden") || el.closest("[data-ghost]")) continue;
      let up = el.parentElement;
      while (up && up !== root && !set.has(up)) up = up.parentElement;
      const base = up && up !== root ? path.get(up) : "";
      if (base === undefined || !own(el)) continue;
      const k = (base ? base + "/" : "") + own(el);
      path.set(el, k);
      const r = el.getBoundingClientRect();
      if (!shown(r)) continue;
      // A part scrolled out of its box does not show, so it does not move.
      const box = scrollBox(el, root, clips);
      if (box && !meets(r, box.getBoundingClientRect())) continue;
      const v = { el, r, box: box ? sel(box) : null };
      if (look) {
        const cs = getComputedStyle(el);
        v.look = Object.fromEntries(kept.map((p) => [p, cs[p]]));
        // A part still fading in fades out from where it had got to.
        v.opacity = parseFloat(cs.opacity);
        // A table's row fades out in its table, its cells as wide as they were.
        if (el.tagName === "TR" && el.closest("table")) {
          v.table = sel(el.closest("table"));
          v.cells = [...el.children].map((c) => c.getBoundingClientRect().width);
        }
      }
      out.set(k, v);
    }
    return out;
  }

  // A box shows in the window.
  const inView = (r) => shown(r) && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth;

  // The first element after the list, in the page's order, that shows in
  // the window; never one fixed or stuck in place, which a scroll leaves.
  function following(root) {
    const first = (el) => {
      if (el.tagName === "SCRIPT" || el.hasAttribute("data-ghost")) return null;
      const pos = getComputedStyle(el).position;
      if (pos === "fixed" || pos === "sticky") return null;
      const r = el.getBoundingClientRect();
      if (shown(r)) return inView(r) ? el : null;
      for (const c of el.children) {
        const f = first(c);
        if (f) return f;
      }
      return null;
    };
    for (let el = root; el && el !== document.body; el = el.parentElement) {
      for (let s = el.nextElementSibling; s; s = s.nextElementSibling) {
        const f = first(s);
        if (f) return f;
      }
    }
    return null;
  }

  // A live list whose top is above the window's holds its place there, unless
  // a column beside it shows: a scroll would move that column for a change it
  // has no part in, so the list's own rows slide instead (DESIGN 6, Motion).
  function holds(root, zone) {
    const t = root.getBoundingClientRect();
    if (t.top >= 0) return false;
    if (!zone.beside) return true;
    return ![...document.querySelectorAll(zone.beside)].some((el) => {
      const r = el.getBoundingClientRect();
      return inView(r) && (r.left >= t.right || r.right <= t.left);
    });
  }

  // What holds a live list's place in the window across its swap: its rows
  // that show in the window, by key and in order (a row, not a part that
  // holds rows), and the first thing after the list that shows.
  function anchors(root, zone) {
    const vis = [...keyed(root, zone, false)].filter(([, v]) => inView(v.r));
    const rows = vis.filter(([, v]) => !vis.some(([, w]) => w.el !== v.el && v.el.contains(w.el))).map(([k, v]) => [k, v.r.top]);
    const next = following(root);
    return { rows, next: next && { el: next, top: next.getBoundingClientRect().top } };
  }

  // How far the first of those still there moved in the window.
  function drift(root, zone, hold) {
    const now = keyed(root, zone, false);
    for (const [k, top] of hold.rows) {
      const v = now.get(k);
      if (v) return v.r.top - top;
    }
    return hold.next && hold.next.el.isConnected ? hold.next.el.getBoundingClientRect().top - hold.next.top : 0;
  }

  // What is around the list, up to the body: it moves when the list grows.
  function around(root) {
    const out = [];
    for (let el = root; el && el !== document.body; el = el.parentElement) {
      for (const sib of el.parentElement ? el.parentElement.children : []) {
        if (sib !== el && sib.tagName !== "SCRIPT" && !sib.hasAttribute("data-ghost")) out.push(sib);
      }
    }
    return out;
  }

  // The ids of every list on the page, so a change to one (and what it
  // swaps out of band, such as a result's "+") eases the others too.
  function measure(target, look) {
    const parts = new Map();
    for (const [id, zone] of Object.entries(zones)) {
      const root = document.getElementById(id);
      if (!root) continue;
      for (const [k, v] of keyed(root, zone, look)) parts.set(id + ":" + k, { ...v, zone: id });
      if (id !== target) {
        const r = root.getBoundingClientRect();
        if (shown(r)) parts.set(id, { el: root, r });
      }
    }
    const root = document.getElementById(target);
    const near = root ? around(root).map((el) => ({ el, r: el.getBoundingClientRect() })) : [];
    return { parts, near };
  }

  // A part that only grew or shrank where it is (a button when its words
  // change) does not move. One that moved and changed width eases by its
  // middle.
  const offset = (from, to) =>
    Math.abs(from.left - to.left) < 0.5 && Math.abs(from.top - to.top) < 0.5
      ? { dx: 0, dy: 0 }
      : { dx: from.left + from.width / 2 - (to.left + to.width / 2), dy: from.top - to.top };

  function run(el, frames) {
    const a = el.animate(frames, { duration: slideMs, easing });
    mine.add(a);
    const done = () => mine.delete(a);
    a.onfinish = done;
    a.oncancel = done;
    return a;
  }

  // The part that is gone fades out where it showed, inside its list's box
  // that clips (or the list), so it is cut where the list is and the
  // list's own styles still hold for it. It is out of the flow, so nothing
  // else waits for it, and drawn with no ground of its own, so it never
  // covers what shows now.
  function ghost(v, r) {
    const root = document.getElementById(v.zone);
    if (!root) return;
    const table = v.table ? root.querySelector(v.table) : null;
    // A row whose table is gone (the last one left) goes with it, never loose.
    if (v.table && !table) return;
    const box = table || (v.box && root.querySelector(v.box)) || root;
    // htmx rewrites a swapped box's style as the swap settles, so the box is
    // marked, and base.css makes it hold the ghost.
    if (getComputedStyle(box).position === "static") box.setAttribute("data-ghost-box", "");
    const b = box.getBoundingClientRect();
    const g = v.el.cloneNode(true);
    // What was ticked or typed in it shows as it was.
    const from = [v.el, ...v.el.querySelectorAll("input,select,textarea")];
    const to = [g, ...g.querySelectorAll("input,select,textarea")];
    from.forEach((f, i) => {
      if ("checked" in f) to[i].checked = f.checked;
      if ("value" in f && f.tagName !== "BUTTON" && f.type !== "file") to[i].value = f.value;
    });
    for (const n of [g, ...g.querySelectorAll("[id], [name], [data-flip], [data-row], [hx-post], [hx-get]")]) {
      for (const a of ["id", "name", "data-flip", "data-row", "hx-post", "hx-get", "autofocus"]) n.removeAttribute(a);
    }
    Object.assign(g.style, v.look, {
      position: "absolute",
      margin: "0",
      left: `${r.left - b.left - box.clientLeft + box.scrollLeft}px`,
      top: `${r.top - b.top - box.clientTop + box.scrollTop}px`,
      width: `${r.width}px`,
      height: `${r.height}px`,
      pointerEvents: "none",
      backgroundColor: "transparent",
    });
    if (table) {
      // Out of the table's flow, its cells sit side by side as they showed.
      if (v.look.display === "table-row") g.style.display = "flex";
      [...g.children].forEach((c, i) => Object.assign(c.style, { flex: "none", boxSizing: "border-box", width: `${v.cells[i] || 0}px` }));
    }
    g.setAttribute("data-ghost", "");
    g.setAttribute("aria-hidden", "true");
    g.inert = true;
    // A table's row fades out in its tbody, so the table's styles for its
    // cells (which name the tbody) still reach it.
    (table ? table.querySelector("tbody") || table : box).append(g);
    const from0 = Number.isFinite(v.opacity) ? v.opacity : 1;
    run(g, [{ opacity: from0 }, { opacity: 0 }]).finished.then(
      () => g.remove(),
      () => g.remove(),
    );
  }

  // htmx gives a swapped-in element with an id its old class and style
  // (htmx.config.attributesToSettle) until the swap settles, which would
  // move it after the slides were planned. htmx 2.0.11 settles after it
  // fires htmx:afterSwap even with no settle delay, so the new values are
  // read from the reply and put on at the swap, the same ones htmx then
  // puts on.
  function settled(target, reply) {
    const out = new Map();
    if (typeof reply !== "string") return out;
    const attrs = (window.htmx && window.htmx.config.attributesToSettle) || ["class", "style", "width", "height"];
    const doc = new DOMParser().parseFromString(reply, "text/html");
    // A reply that is the list's content holds its parts at the top.
    const root = zones[target].inner ? doc.body : doc.getElementById(target);
    for (const el of [root, ...(root ? root.querySelectorAll("[id]") : []), ...doc.querySelectorAll("[hx-swap-oob][id], [hx-swap-oob] [id]")]) {
      // An out-of-band part that swaps only its content keeps its own look.
      const oob = el && el.getAttribute("hx-swap-oob");
      if (oob && oob !== "true" && !oob.startsWith("outerHTML")) continue;
      if (el && el.id) out.set(el.id, attrs.map((a) => [a, el.getAttribute(a)]));
    }
    return out;
  }

  // A ghost still fading from the last change goes now: the next one is
  // measured without it.
  function clearGhosts() {
    for (const a of [...mine]) if (a.effect.target.hasAttribute("data-ghost")) a.cancel();
    for (const g of document.querySelectorAll("[data-ghost]")) g.remove();
  }

  let before = null;
  // On the window, so it runs after the page's own scripts have had their
  // say: modsearch.js refuses a stale search reply.
  window.addEventListener("htmx:beforeSwap", (e) => {
    before = null;
    const target = e.detail.target;
    if (!target || !(target.id in zones) || !e.detail.xhr || !e.detail.shouldSwap) return;
    clearGhosts();
    const elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    // The control in use in the list: the one asked with, or the first with
    // an id in it. One outside the list, such as a result's "+" for the
    // Plan panel, is left where its own row puts it.
    const asked = elt instanceof Element && target.contains(elt) ? elt : null;
    const use = asked && (asked.id ? asked : asked.querySelector("[id]"));
    const zone = zones[target.id];
    // Where focus goes when the control asked with names it (the pager).
    const said = elt instanceof Element ? elt.closest("[data-focus]") : null;
    const open = zone.keepOpen ? [...target.querySelectorAll(zone.keepOpen)].filter((d) => d.open).map((d) => d.id) : [];
    const scrolls = zone.scrolls ? [...target.querySelectorAll(zone.scrolls)].map((b) => [b.scrollTop, b.scrollLeft]) : [];
    const had = zone.newest ? new Set([...target.querySelectorAll(zone.newest)].map(own)) : null;
    // Measured under reduced motion too: whether the change shows decides
    // whether the control in use keeps its place.
    const ease = !still.matches;
    const m = measure(target.id, ease);
    const cls = settled(target.id, e.detail.serverResponse);
    const live = Boolean(asked) && !use;
    before = {
      xhr: e.detail.xhr,
      target: target.id,
      // A poll the list makes of itself has no control in use either.
      live,
      use: use && use.id,
      top: use ? use.getBoundingClientRect().top : 0,
      focus: said ? said.dataset.focus : "",
      ease,
      open,
      scrolls,
      had,
      m,
      cls,
      y: window.scrollY,
      hold: live && holds(target, zone) ? anchors(target, zone) : null,
      active: document.activeElement,
    };
  });

  // On the window, so it runs after the page's own scripts have seen the
  // swap (subnav.js opens a list).
  window.addEventListener("htmx:afterSwap", (e) => {
    const was = before;
    if (!was || e.detail.xhr !== was.xhr) return;
    before = null;
    land(was);
  });

  // A live update (server-sent events, which fire no htmx:beforeSwap) is
  // measured the same way just before its swap. It has no control in use
  // and names no focus, and live.js has given focus back by the time it
  // lands. On the window, so live.js has had its say: it takes the
  // announcer's and the toasts' messages itself.
  let coming = null;
  window.addEventListener("htmx:sseBeforeMessage", (e) => {
    coming = null;
    const target = e.target;
    if (e.defaultPrevented || !(target instanceof Element) || !(target.id in zones)) return;
    clearGhosts();
    const ease = !still.matches;
    const m = measure(target.id, ease);
    coming = {
      el: target,
      target: target.id,
      live: true,
      use: "",
      top: 0,
      focus: "",
      ease,
      open: [],
      scrolls: [],
      had: null,
      m,
      cls: settled(target.id, e.detail.data),
      y: window.scrollY,
      hold: holds(target, zones[target.id]) ? anchors(target, zones[target.id]) : null,
      active: document.activeElement,
      activeShown: inWindow(document.activeElement),
      activeTop: inWindow(document.activeElement) ? focusRow(document.activeElement).getBoundingClientRect().top : 0,
    };
  });
  window.addEventListener("htmx:sseMessage", (e) => {
    const was = coming;
    coming = null;
    if (was && e.target === was.el) land(was);
  });

  // The part of the window not under the pinned top bar or a bar stuck to
  // the foot (the page's scroll padding).
  function viewBand() {
    const cs = getComputedStyle(document.documentElement);
    return { top: parseFloat(cs.scrollPaddingTop) || 0, bottom: innerHeight - (parseFloat(cs.scrollPaddingBottom) || 0) };
  }
  // The row that holds a focused element, or the element itself.
  const focusRow = (el) => el.closest("tr") || el.closest("li") || el;
  // Whether a focused element's row shows in that part of the window.
  function inWindow(el) {
    if (!(el instanceof Element) || el === document.body) return false;
    const { top, bottom } = viewBand();
    const r = focusRow(el).getBoundingClientRect();
    return r.bottom > top && r.top < bottom;
  }

  // The new list is in: each part eases from where it showed to its place.
  function land(was) {
    const root = document.getElementById(was.target);
    if (!root) return;
    // Focus a page's own script moved in the swap (live.js) may have
    // scrolled the page to show it: that scroll is the page's too. Focus
    // given back to the control with the same id in the new list has not
    // moved.
    const act = document.activeElement;
    const refocused = act !== was.active && !(was.active && was.active.id && act && act.id === was.active.id);
    const focused = refocused ? window.scrollY - was.y : 0;
    for (const [id, attrs] of was.cls) {
      const el = document.getElementById(id);
      if (!el) continue;
      for (const [a, v] of attrs) {
        if (el.getAttribute(a) === v) continue;
        if (v === null) el.removeAttribute(a);
        else el.setAttribute(a, v);
      }
    }
    // htmx fires the swap event on each element it put in, in turn, and this
    // runs on the first; time.js puts the times in all of them in local
    // words now, so the parts are measured as they will show.
    if (window.foremanTimes) window.foremanTimes.run(document);
    for (const id of was.open) {
      const d = document.getElementById(id);
      if (d && !d.open) d.open = true;
    }
    // A list that scrolls in its own box shows the same rows as before, so
    // none slides in from outside it.
    const zone = zones[was.target];
    const came = was.had && [...root.querySelectorAll(zone.newest)].some((el) => !was.had.has(own(el)));
    if (was.scrolls.length && !came) {
      [...root.querySelectorAll(zone.scrolls)].forEach((b, i) => {
        if (!was.scrolls[i]) return;
        [b.scrollTop, b.scrollLeft] = was.scrolls[i];
      });
    }
    for (const a of [...mine]) if (!a.effect.target.hasAttribute("data-ghost")) a.cancel();
    // A live list whose top was above the window's: the first of its rows
    // that showed and is still there (else what follows the list) stays where
    // it showed in the window, so what the window shows stays still, however
    // the browser moved it in the swap. Measured with no slide running. Focus
    // the swap moved keeps the scroll that showed it.
    if (was.hold && !refocused) {
      const dy = drift(root, zone, was.hold);
      if (Math.abs(dy) >= 0.5) window.scrollTo({ top: window.scrollY + dy, behavior: "instant" });
    }
    // The control in use. When a part that comes in or goes shows in the
    // window, the window stays and the control moves with its part, which
    // slides with the rest; only if that would take it out of the window, or
    // under the pinned top bar or a bar stuck to the foot (the page's scroll
    // padding), does the page scroll, by just enough to keep it in view.
    // When every part that comes or goes is out of the window (above it, far
    // up the page), nothing the window shows should move: the control keeps
    // its place and the page scrolls by what it moved.
    const use = was.use ? document.getElementById(was.use) : null;
    if (use) {
      const cs = getComputedStyle(document.documentElement);
      const top = parseFloat(cs.scrollPaddingTop) || 0;
      const bottom = innerHeight - (parseFloat(cs.scrollPaddingBottom) || 0);
      const shows = (r) => shown(r) && r.bottom > top && r.top < bottom;
      const fresh = measure(was.target).parts;
      const seen =
        [...fresh].some(([k, v]) => !was.m.parts.has(k) && shows(v.r)) ||
        [...was.m.parts].some(([k, v]) => !fresh.has(k) && shows(v.r));
      const r = use.getBoundingClientRect();
      const dy = !seen ? r.top - was.top : r.top < top ? r.top - top : r.bottom > bottom ? Math.min(r.bottom - bottom, r.top - top) : 0;
      if (Math.abs(dy) >= 0.5) window.scrollTo({ top: window.scrollY + dy, behavior: "instant" });
    } else if (was.live && was.activeShown && !refocused && root.contains(act)) {
      // Focus a live update kept in the list, such as a player's row that
      // moves to the offline players when they leave, stays in view if it
      // showed: the page scrolls by just enough to show its row, and never by
      // more than the row itself moved, so a row that did not move never
      // scrolls the page (DESIGN 8.12).
      const { top, bottom } = viewBand();
      const r = focusRow(act).getBoundingClientRect();
      const moved = r.top - was.activeTop;
      const need = r.top < top ? r.top - top : r.bottom > bottom ? Math.min(r.bottom - bottom, r.top - top) : 0;
      const dy = Math.sign(need) === Math.sign(moved) ? Math.sign(need) * Math.min(Math.abs(need), Math.abs(moved)) : 0;
      if (Math.abs(dy) >= 0.5) window.scrollTo({ top: window.scrollY + dy, behavior: "instant" });
    }
    // What will hold focus: the control in use, else the one the reply
    // names for it (data-focus, modsearch.js), else the one the control
    // asked with names (the pager names the results' heading). Focus may
    // scroll the page to show it, which once the swap settles would jump
    // the page under the slides, so it goes there now, before the parts are
    // measured.
    const said = root.querySelector("[data-said][data-focus]");
    const to = said ? said.dataset.focus : was.focus;
    const next = to ? document.getElementById(to) : null;
    // That scroll is the page's, not the list's: nothing slides for it.
    const scrolled = window.scrollY;
    if (next && next !== document.activeElement) next.focus();
    if (!was.ease) return;
    const shift = window.scrollY - scrolled + focused;
    const then = (r) => ({ left: r.left, top: r.top - shift, width: r.width, height: r.height });
    const now = measure(was.target);
    // Each element once: a list's root may also be what is around another.
    const all = [...now.parts.entries()].map(([k, v]) => ({ k, ...v }));
    const seen = new Set(all.map((p) => p.el));
    for (const n of now.near) if (!seen.has(n.el)) all.push({ k: null, el: n.el, r: n.r, near: true });
    all.sort((a, b) => (a.el === b.el ? 0 : a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
    const oldNear = new Map(was.m.near.map((n) => [n.el, n]));
    // What each moved part was moved by, so a part inside it moves by the rest.
    const moved = new Map();
    const holder = (el) => {
      for (let up = el.parentElement; up; up = up.parentElement) if (moved.has(up)) return moved.get(up);
      return { dx: 0, dy: 0 };
    };
    for (const p of all) {
      const old = p.near ? oldNear.get(p.el) : was.m.parts.get(p.k);
      const up = holder(p.el);
      if (up.entering) {
        moved.set(p.el, up);
        continue;
      }
      if (!old) {
        if (p.near) continue;
        // A part that is new waits, unseen, while the parts around it slide
        // open its room, then fades in and drops 8 px into place, all within
        // the 330 ms: shown sooner, it would be drawn over neighbours not yet
        // out of its way. The wait and the drop are on the eased progress, so
        // the fade starts when the slides are most of the way there. Its
        // transform only undoes a holder's move, all the way through; the
        // drop is its own (translate).
        run(p.el, [
          { offset: 0, opacity: 0, transform: `translate(${-up.dx}px, ${-up.dy}px)`, translate: `0 ${-enterPx}px` },
          { offset: enterAt, opacity: 0, translate: `0 ${-enterPx}px` },
          { offset: 1, opacity: 1, transform: "none", translate: "0 0" },
        ]);
        moved.set(p.el, { dx: 0, dy: 0, entering: true });
        continue;
      }
      // What is around a list leaves the moving to the list's parts in it.
      // The part that holds the control in use lands in a new column at once
      // rather than slide across the page under the hand (DESIGN 8.11).
      const slide = offset(then(old.r), p.r);
      const stay = (p.near && all.some((q) => !q.near && p.el.contains(q.el))) || (use && p.el.contains(use) && Math.abs(slide.dx) >= 0.5);
      const own = stay ? { dx: 0, dy: 0 } : slide;
      moved.set(p.el, own);
      const dx = own.dx - up.dx;
      const dy = own.dy - up.dy;
      if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue;
      run(p.el, [{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }]);
    }
    // What is gone fades out where it was; a part inside one that is gone
    // goes with it.
    const gone = [...was.m.parts.entries()].filter(([k]) => !now.parts.has(k));
    for (const [, v] of gone) {
      if (v.el.isConnected || gone.some(([, w]) => w.el !== v.el && w.el.contains(v.el))) continue;
      ghost(v, then(v.r));
    }
  }
})();
