// The mod plan's redraw after a version is chosen (DESIGN 8.11, Motion).
// Another release can bring a dependency offer in or take one out, which
// moves the rows, steps and buttons after it. They ease to their new place
// rather than jump (FLIP, as toast.js does): each part of the plan is
// measured where it shows, htmx swaps the new plan in, and each part starts
// from where it was and eases to its new place with a transform only. A part
// that is new fades and slides in; one that is gone goes at once and those
// after it slide into its place. The chosen list keeps its place in the
// window, so the page scrolls by what it moved and focus never leaves view;
// the part that holds it never slides, even when the columns flip.
// A tick moves nothing (its offers are judged against the fixed plan), so
// only a version list's redraw is eased. Under reduced motion it all lands
// at once.
(() => {
  "use strict";
  const slideMs = 150;
  const enterPx = 8;
  const still = window.matchMedia("(prefers-reduced-motion: reduce)");
  // The parts that move as one. None holds another, so no transform adds to
  // its parent's.
  const parts = [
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
  ].join(", ");

  // A part is known across the swap by its data-flip key or its id, never
  // its words, which a redraw may change (a group's title, the kept count).
  // The template keys every part; one it missed is left to land at once.
  function keyed(plan) {
    const out = new Map();
    for (const el of plan.querySelectorAll(parts)) {
      const k = el.dataset.flip || el.id;
      const r = el.getBoundingClientRect();
      if (k && (r.width || r.height)) out.set(k, { el, r });
    }
    return out;
  }

  // What is around the plan, up to the body: it moves when the page scrolls.
  function around(plan) {
    const out = [];
    for (let el = plan; el && el !== document.body; el = el.parentElement) {
      for (const sib of el.parentElement ? el.parentElement.children : []) {
        if (sib !== el && sib.tagName !== "SCRIPT") out.push(sib);
      }
    }
    return out;
  }

  // A part that changed width, such as the button when its words do, eases
  // by its middle.
  function slide(el, from, to) {
    const dx = from.left + from.width / 2 - (to.left + to.width / 2);
    const dy = from.top - to.top;
    if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) return;
    el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }], { duration: slideMs, easing: "ease-out" });
  }

  let before = null;
  document.addEventListener("htmx:beforeSwap", (e) => {
    before = null;
    const plan = document.getElementById("mod-plan");
    const elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    if (!plan || e.detail.target !== plan || !(elt instanceof HTMLSelectElement) || !plan.contains(elt)) return;
    before = {
      id: elt.id,
      top: elt.getBoundingClientRect().top,
      parts: still.matches ? null : keyed(plan),
      around: still.matches ? null : around(plan).map((el) => ({ el, r: el.getBoundingClientRect() })),
    };
  });

  // On the window, so it runs after time.js has put a time in local words.
  window.addEventListener("htmx:afterSwap", () => {
    const was = before;
    before = null;
    const plan = document.getElementById("mod-plan");
    if (!was || !plan) return;
    // The chosen list stays where it showed in the window.
    const select = document.getElementById(was.id);
    if (select) {
      const dy = select.getBoundingClientRect().top - was.top;
      if (Math.abs(dy) >= 0.5) window.scrollTo({ top: window.scrollY + dy, behavior: "instant" });
    }
    if (!was.parts) return;
    for (const { el } of was.around) for (const a of el.getAnimations()) a.cancel();
    for (const { el, r } of was.around) if (el.isConnected) slide(el, r, el.getBoundingClientRect());
    for (const [k, { el, r }] of keyed(plan)) {
      // The control in use never moves under the hand: the scroll above
      // holds it in the window, and a sideways jump when the columns flip
      // lands at once rather than slide.
      if ((select && el.contains(select)) || el.contains(document.activeElement)) continue;
      const old = was.parts.get(k);
      if (old) slide(el, old.r, r);
      else
        el.animate(
          [
            { opacity: 0, transform: `translateY(-${enterPx}px)` },
            { opacity: 1, transform: "none" },
          ],
          { duration: slideMs, easing: "ease-out" },
        );
    }
  });
})();
