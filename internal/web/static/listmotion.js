// A list that changes in place moves what it shifts rather than jump
// (DESIGN 6, Motion; decision 2026-11-29). When htmx swaps in one of the
// lists below (the mod plan's review, the Plan panel, the search results),
// each part on the page is measured where it shows, htmx swaps the new list
// in, and each part starts from where it was and eases to its new place
// with a transform only (FLIP, as toast.js does). A part that is new fades
// and slides in; one that is gone fades out where it was while those after
// it slide into its place. All of it takes 330 ms, ease-out. The control in
// use keeps its place in the window, so the page scrolls by what it moved
// and focus never leaves view, and the part that holds it never slides.
// Under reduced motion it all lands at once. A page load is not eased.
(() => {
  "use strict";
  const slideMs = 330;
  const enterPx = 8;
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
    },
    results: {
      parts: ["#results > :not(.mod-found__list)", ".mod-found__list > :not(ul)", ".hit"],
    },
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

  // A part is known across the swap by its data-flip key or its id, never
  // its words, which a redraw may change (a group's title, the kept count),
  // and by the keys of the parts that hold it. The templates key every part;
  // one they missed lands at once.
  function keyed(root, zone, look) {
    const out = new Map();
    const els = [...root.querySelectorAll(zone.parts.join(", "))];
    const set = new Set(els);
    const path = new Map();
    for (const el of els) {
      if (el.matches(".visually-hidden")) continue;
      let up = el.parentElement;
      while (up && up !== root && !set.has(up)) up = up.parentElement;
      const base = up && up !== root ? path.get(up) : "";
      if (base === undefined || !own(el)) continue;
      const k = (base ? base + "/" : "") + own(el);
      path.set(el, k);
      const r = el.getBoundingClientRect();
      if (!shown(r)) continue;
      const v = { el, r };
      if (look) {
        const cs = getComputedStyle(el);
        v.look = Object.fromEntries(kept.map((p) => [p, cs[p]]));
      }
      out.set(k, v);
    }
    return out;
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
      for (const [k, v] of keyed(root, zone, look)) parts.set(id + ":" + k, v);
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

  // The part that is gone fades out where it showed, drawn over the page
  // and out of its flow, so nothing else waits for it.
  function ghost(el, r, look) {
    const g = el.cloneNode(true);
    for (const n of [g, ...g.querySelectorAll("[id], [name], [data-flip], [data-row], [hx-post], [hx-get]")]) {
      for (const a of ["id", "name", "data-flip", "data-row", "hx-post", "hx-get", "autofocus"]) n.removeAttribute(a);
    }
    Object.assign(g.style, look, {
      position: "absolute",
      margin: "0",
      left: `${r.left + window.scrollX}px`,
      top: `${r.top + window.scrollY}px`,
      width: `${r.width}px`,
      height: `${r.height}px`,
      pointerEvents: "none",
      zIndex: "1",
    });
    g.setAttribute("data-ghost", "");
    g.setAttribute("aria-hidden", "true");
    g.inert = true;
    document.body.append(g);
    run(g, [{ opacity: 1 }, { opacity: 0 }]).finished.then(
      () => g.remove(),
      () => g.remove(),
    );
  }

  // htmx gives a swapped-in element with an id its old classes until the
  // swap settles (20 ms on), which would move it after the slides were
  // planned. So the new classes are read from the reply and put on at the
  // swap, the same ones htmx then puts on.
  function classes(target, reply) {
    const out = new Map();
    if (typeof reply !== "string") return out;
    const doc = new DOMParser().parseFromString(reply, "text/html");
    const root = doc.getElementById(target);
    for (const el of [root, ...(root ? root.querySelectorAll("[id]") : []), ...doc.querySelectorAll("[hx-swap-oob][id], [hx-swap-oob] [id]")]) {
      if (el && el.id) out.set(el.id, el.getAttribute("class"));
    }
    return out;
  }

  let before = null;
  document.addEventListener("htmx:beforeSwap", (e) => {
    before = null;
    const target = e.detail.target;
    if (!target || !(target.id in zones) || !e.detail.xhr) return;
    const elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    // The control in use in the list: the one asked with, or the first with
    // an id in it. One outside the list, such as a result's "+" for the
    // Plan panel, is left where its own row puts it.
    const asked = elt instanceof Element && target.contains(elt) ? elt : null;
    const use = asked && (asked.id ? asked : asked.querySelector("[id]"));
    const zone = zones[target.id];
    const open = zone.keepOpen ? [...target.querySelectorAll(zone.keepOpen)].filter((d) => d.open).map((d) => d.id) : [];
    const m = still.matches ? null : measure(target.id, true);
    const cls = m ? classes(target.id, e.detail.serverResponse) : new Map();
    before = { xhr: e.detail.xhr, target: target.id, use: use && use.id, top: use ? use.getBoundingClientRect().top : 0, open, m, cls };
  });

  // On the window, so it runs after the page's own scripts have seen the
  // swap (subnav.js opens a list).
  window.addEventListener("htmx:afterSwap", (e) => {
    const was = before;
    if (!was || e.detail.xhr !== was.xhr) return;
    before = null;
    const root = document.getElementById(was.target);
    if (!root) return;
    for (const [id, c] of was.cls) {
      const el = document.getElementById(id);
      if (el && el.getAttribute("class") !== c) {
        if (c === null) el.removeAttribute("class");
        else el.setAttribute("class", c);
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
    for (const a of [...mine]) if (!a.effect.target.hasAttribute("data-ghost")) a.cancel();
    // The control in use stays where it showed in the window.
    const use = was.use ? document.getElementById(was.use) : null;
    if (use) {
      const dy = use.getBoundingClientRect().top - was.top;
      if (Math.abs(dy) >= 0.5) window.scrollTo({ top: window.scrollY + dy, behavior: "instant" });
    }
    // What will hold focus: the control in use, else the one the reply
    // names for it (data-focus, modsearch.js). Focus may scroll the page to
    // show it, which once the swap settles would jump the page under the
    // slides, so it goes there now, before the parts are measured.
    const said = root.querySelector("[data-said][data-focus]");
    const next = said && document.getElementById(said.dataset.focus);
    // That scroll is the page's, not the list's: nothing slides for it.
    const scrolled = window.scrollY;
    if (next && next !== document.activeElement) next.focus();
    if (!was.m) return;
    const shift = window.scrollY - scrolled;
    const then = (r) => ({ left: r.left, top: r.top - shift, width: r.width, height: r.height });
    const held = [use, next || document.activeElement].filter(
      (el) => el && el !== document.body && el.isConnected,
    );
    const now = measure(was.target);
    const all = [...now.parts.entries()].map(([k, v]) => ({ k, ...v }));
    for (const n of now.near) all.push({ k: null, el: n.el, r: n.r, near: true });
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
        // A part that is new fades and slides in; what it holds comes with it.
        run(p.el, [
          { opacity: 0, transform: `translate(${-up.dx}px, ${-up.dy - enterPx}px)` },
          { opacity: 1, transform: "none" },
        ]);
        moved.set(p.el, { dx: 0, dy: 0, entering: true });
        continue;
      }
      // The part that holds the control in use never moves under the hand,
      // and what is around a list leaves the moving to the list's parts in it.
      const stay = held.some((h) => p.el.contains(h)) || (p.near && all.some((q) => !q.near && p.el.contains(q.el)));
      const own = stay ? { dx: 0, dy: 0 } : offset(then(old.r), p.r);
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
      ghost(v.el, then(v.r), v.look);
    }
  });
})();
