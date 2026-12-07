// Toasts (DESIGN 6, "Toasts"): result messages over the page. A success is
// read out through #announcer and closes itself after a while, waiting while
// the pointer or focus is on it; an error is read out through #alerts and
// stays until closed. A success whose words hold a link stays until closed
// too, since a keyboard user reaches it only after the page's own controls.
// No toast ever takes focus. A new toast slides in at the foot of the stack
// (shell.css); when one closes, it fades out and those under it slide up
// together into its place. A
// toast that comes after the page is the "toast-oob" partial in an htmx
// answer, newest first in #toasts;
// one in an error answer, which htmx does not swap, is taken from it here.
// A toast still showing when the page goes comes back on the next load of
// the same page, such as a form's redirect back to it, with its time left,
// and stays when a form swaps <main> in place.
(() => {
  "use strict";
  const inRegion = "#toasts > [data-toast]:not([data-closing])";
  // 15 s, counted again each time the pointer or focus leaves it.
  const successMs = 15000;
  const slideMs = 330;
  const still = window.matchMedia("(prefers-reduced-motion: reduce)");
  // Where a mouse pointer last was. The browser says a pointer came over a
  // toast only once it moves, so a toast whose time runs out under a pointer
  // that has rested since it landed waits as a hovered one does (SPEC 17.21).
  let pointer = null;
  document.addEventListener("pointermove", (e) => {
    pointer = e.pointerType === "mouse" ? { x: e.clientX, y: e.clientY } : null;
  }, { capture: true, passive: true });
  document.documentElement.addEventListener("mouseleave", () => {
    pointer = null;
  });
  const under = (el) => {
    if (!pointer) return false;
    const r = el.getBoundingClientRect();
    return pointer.x >= r.left && pointer.x < r.right && pointer.y >= r.top && pointer.y < r.bottom;
  };

  // Where focus goes back to when the toast that held it closes.
  let lastOutside = null;
  document.addEventListener("focusin", (e) => {
    if (!e.target.closest("#toasts")) lastOutside = e.target;
  });

  // A toast that closes fades out where it shows, then its room folds shut,
  // so the toasts under it slide up together as one block. The fold is a
  // margin that grows more negative until it takes back the toast's height
  // and the gap after it, so the stack's own box shrinks with it and clips
  // nothing; the toast leaves the page once the fold is done. Several
  // closing at once each fold their own room. Under reduced motion it goes
  // at once. The page never moves.
  const fadeMs = 200;
  function leave(toast) {
    if (still.matches || !toast.parentElement) {
      toast.remove();
      return Promise.resolve();
    }
    const room = toast.getBoundingClientRect().height + (parseFloat(getComputedStyle(toast.parentElement).rowGap) || 0);
    for (const a of toast.getAnimations()) a.cancel();
    const fade = toast.animate([{ opacity: 1 }, { opacity: 0 }], { duration: fadeMs, easing: "ease-in", fill: "forwards" });
    return fade.finished
      .then(() => toast.animate([{ marginBlockEnd: "0px" }, { marginBlockEnd: `${-room}px` }], { duration: slideMs, easing: "ease-in-out", fill: "forwards" }).finished)
      .catch(() => {})
      .then(() => toast.remove());
  }

  // After a toast that held focus closes, focus has gone back to a control
  // that may have been scrolled out of sight, or may sit under the top bar or
  // the stack that is left. Only then is it scrolled to; one in plain view
  // never moves the page.
  function showControl(back) {
    requestAnimationFrame(() => {
      if (!back.isConnected || back.id === "main") return;
      const r = back.getBoundingClientRect();
      let top = bar ? Math.max(0, bar.getBoundingClientRect().bottom) : 0;
      const region = document.getElementById("toasts");
      if (region && region.children.length) {
        const s = region.getBoundingClientRect();
        if (r.right > s.left && r.left < s.right) top = Math.max(top, s.bottom);
      }
      if (r.top < top || r.bottom > window.innerHeight) back.scrollIntoView({ block: "nearest" });
    });
  }

  function close(toast) {
    if (toast.hasAttribute("data-closing")) return;
    const held = toast.contains(document.activeElement);
    // Out of every count of the stack (Escape's newest, the carry) while it
    // fades and folds.
    toast.setAttribute("data-closing", "");
    const gone = leave(toast);
    if (!held) return;
    const back = lastOutside && lastOutside.isConnected ? lastOutside : document.getElementById("main");
    // The page stays where it is: its top scroll padding holds the stack's
    // room, which focus would otherwise scroll to clear.
    if (!back) return;
    back.focus({ preventScroll: true });
    // Once the toast has folded away, so the stack measured is the one left.
    gone.then(() => showControl(back));
  }

  // Read out through foremanSay (text.js), as every page script reads, so
  // one sentence never overwrites another's timing (DESIGN 7.5); kept, so a
  // sentence said just after is read after the toast's words, not instead. Toasts that
  // arrive together are read together, as one sentence. One a live update
  // already read in its own sentence is marked data-said and not read again.
  const pending = new Map();
  function announce(id, text) {
    if (pending.has(id)) {
      pending.get(id).push(text);
      return;
    }
    pending.set(id, [text]);
    queueMicrotask(() => {
      const all = pending.get(id);
      pending.delete(id);
      window.foremanSay(all.join(" "), id, true);
    });
  }

  // A toast built from a result parameter in the address names it in
  // data-drop; once shown, the parameter leaves the address, keeping every
  // other one and the hash, so a reload or Back does not show it again.
  function drop(toast) {
    const names = (toast.getAttribute("data-drop") || "").split(/\s+/).filter(Boolean);
    if (!names.length) return;
    const url = new URL(window.location.href);
    let changed = false;
    for (const n of names) {
      if (!url.searchParams.has(n)) continue;
      url.searchParams.delete(n);
      changed = true;
    }
    if (changed) history.replaceState(history.state, "", url.pathname + url.search + url.hash);
  }

  // A carried toast was read out on the page it came from; carried holds
  // the time it has left, null when it stays until closed. timeLeft gives a
  // timed toast's time left while it shows.
  const carried = new WeakMap();
  const timeLeft = new WeakMap();

  function arm(toast) {
    if (toast.hasAttribute("data-armed")) return;
    toast.setAttribute("data-armed", "");
    drop(toast);
    const button = toast.querySelector("[data-toast-close]");
    if (button) button.addEventListener("click", () => close(toast));
    const words = toast.querySelector(".toast__text");
    const text = words ? words.textContent.replace(/\s+/g, " ").trim() : "";
    const again = carried.has(toast);
    const read = again || toast.hasAttribute("data-said");
    if (toast.classList.contains("toast--error")) {
      if (text && !read) announce("alerts", text);
      return;
    }
    if (text && !read) announce("announcer", text);
    if (words && words.querySelector("a[href]")) return;
    let timer = 0;
    let due = 0;
    let hovered = false;
    let focused = false;
    // The first count is a carried toast's time left; each later one is whole.
    let first = again ? carried.get(toast) : successMs;
    timeLeft.set(toast, () => (timer ? Math.max(0, due - Date.now()) : first));
    const wait = () => {
      clearTimeout(timer);
      timer = 0;
      first = successMs;
    };
    // Under a pointer that has not moved since, it waits until the pointer
    // moves off it.
    const off = () => {
      if (under(toast)) return;
      document.removeEventListener("pointermove", off, true);
      run();
    };
    const end = () => {
      timer = 0;
      if (!under(toast)) {
        close(toast);
        return;
      }
      first = successMs;
      document.addEventListener("pointermove", off, true);
    };
    const run = () => {
      if (timer || hovered || focused) return;
      due = Date.now() + first;
      timer = setTimeout(end, first);
    };
    toast.addEventListener("mouseenter", () => {
      hovered = true;
      wait();
    });
    toast.addEventListener("mouseleave", () => {
      hovered = false;
      run();
    });
    toast.addEventListener("focusin", () => {
      focused = true;
      wait();
    });
    toast.addEventListener("focusout", (e) => {
      if (toast.contains(e.relatedTarget)) return;
      focused = false;
      run();
    });
    run();
  }

  // The stack's height and the top bar's, so the stack sits just under the
  // bar and a control scrolled into view clears both (WCAG 2.4.11). A swap
  // may replace the region, so the newest one is measured.
  const root = document.documentElement.style;
  let measured = null;
  function barIs(h) {
    root.setProperty("--site-room", `${Math.ceil(h)}px`);
    // A bar taller than one row (one is 3.5rem) is not pinned (shell.css).
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
    document.documentElement.toggleAttribute("data-bar-tall", h > 5 * rem);
  }
  const sizes = new ResizeObserver((entries) => {
    for (const entry of entries) {
      const h = entry.borderBoxSize[0].blockSize;
      if (entry.target.id === "toasts") root.setProperty("--toast-room", `${Math.ceil(h)}px`);
      else barIs(h);
    }
  });
  // The bar is measured at once too, so the stack's first frame is already
  // in its place under a bar taller than the 3.5rem guess, as on a phone. A
  // page htmx draws whole, such as the mods plan from a link, brings a new
  // bar, which is measured in its turn.
  let bar = null;
  function watch() {
    const nextBar = document.querySelector("body > header.site");
    if (nextBar !== bar) {
      if (bar) sizes.unobserve(bar);
      bar = nextBar;
      if (bar) {
        barIs(bar.getBoundingClientRect().height);
        sizes.observe(bar);
      }
    }
    const region = document.getElementById("toasts");
    if (region === measured) return;
    if (measured) sizes.unobserve(measured);
    measured = region;
    if (region) sizes.observe(region);
  }

  function armAll(root) {
    if (root.matches && root.matches(inRegion)) arm(root);
    if (root.querySelectorAll) for (const t of root.querySelectorAll(inRegion)) arm(t);
  }
  // Carrying (DESIGN 6, "Toasts"): when the page goes, every toast still
  // showing is kept in this tab's storage with the page's path and the time
  // each has left. The next load of the same path, such as a form's
  // redirect back to the page, shows them again, under
  // the page's own new ones in the region's order, so they draw above them.
  // They land before the page's own finish sliding in, and in place, with no
  // slide of their own, so the toasts already shown never move; any other path, another language or an
  // entry over 10 s old drops them. Read once and removed, so a toast closed or
  // run out after it came back is gone, and a reload or Back, which shows
  // no toast again (Shown once), drops them too. One the new page drew itself, the
  // same key or the same words, which open with the kind's label, is not shown twice. The page works
  // without storage.
  const carryKey = "foreman.toasts";
  const maxCarryMs = 10000;
  // A form swapped in place whose answer is another page (swap.js) loads that
  // page again; the answer's toasts are kept for it instead of the toasts
  // showing here, which belong to this page, so one shown only once is not
  // lost. Nobody has read them yet, so they come as new toasts there. A load
  // that never went, such as one a leave prompt cancelled, leaves them
  // behind; once they are more than 2 s old, the page that does go later
  // keeps its own showing toasts instead.
  const nextMaxMs = 2000;
  let next = null;
  window.foremanCarry = (path, toasts) => {
    next = { path, at: Date.now(), kept: Array.from(toasts, (t) => ({ html: t.outerHTML, ms: null, unread: true })) };
  };
  // A load that was stopped (swap.js) leaves this page up, so the answer's
  // toasts show here instead, as new ones: the change was made, and the
  // page must say so.
  window.foremanShowCarried = () => {
    const held = next;
    next = null;
    const region = document.getElementById("toasts");
    if (!held || !region) return;
    const fresh = unseen(region);
    for (const k of held.kept.slice().reverse()) {
      const box = document.createElement("template");
      box.innerHTML = String(k.html || "");
      const t = box.content.firstElementChild;
      if (t && t.matches(".toast[data-toast]") && fresh(t)) region.prepend(t);
    }
  };
  window.addEventListener("pagehide", () => {
    const fresh = next && Date.now() - next.at <= nextMaxMs ? next : null;
    const { path, kept } = fresh || { path: location.pathname, kept: showing() };
    next = null;
    try {
      if (kept.length) sessionStorage.setItem(carryKey, JSON.stringify({ path, lang: document.documentElement.lang, at: Date.now(), kept }));
      else sessionStorage.removeItem(carryKey);
    } catch (_) {
      // Without storage the toasts go with the page.
    }
  });
  function showing() {
    const kept = [];
    for (const t of document.querySelectorAll(inRegion)) {
      const left = timeLeft.get(t);
      const ms = left ? left() : null;
      if (ms !== null && ms <= 0) continue;
      const copy = t.cloneNode(true);
      copy.removeAttribute("data-armed");
      kept.push({ html: copy.outerHTML, ms });
    }
    return kept;
  }
  // A page shown again from the back-forward cache still has its toasts.
  window.addEventListener("pageshow", (e) => {
    if (!e.persisted) return;
    try {
      sessionStorage.removeItem(carryKey);
    } catch (_) {
      // Nothing was kept.
    }
  });
  const said = (t) => t.textContent.replace(/\s+/g, " ").trim();
  // Two toasts are the same result when they share a key.
  const sameKey = (a, b) => {
    const key = a.getAttribute("data-toast-key");
    return Boolean(key) && key === b.getAttribute("data-toast-key");
  };
  // Two toasts are the same by key, or by words, which open with the kind's label.
  const same = (a, b) => sameKey(a, b) || said(a) === said(b);
  // unseen(region) gives a test of whether a toast is one the region does not
  // show yet; once it says yes, the same again is no.
  function unseen(region) {
    const drawn = Array.from(region.querySelectorAll("[data-toast]"));
    return (t) => {
      if (drawn.some((d) => same(d, t))) return false;
      drawn.push(t);
      return true;
    };
  }
  (() => {
    let saved = null;
    try {
      saved = JSON.parse(sessionStorage.getItem(carryKey) || "null");
      sessionStorage.removeItem(carryKey);
    } catch (_) {
      return;
    }
    const how = performance.getEntriesByType("navigation")[0];
    if (how && (how.type === "reload" || how.type === "back_forward")) return;
    const region = document.getElementById("toasts");
    if (!region || !saved || saved.path !== location.pathname || !Array.isArray(saved.kept)) return;
    // Words in another language are not carried, and an entry that has waited
    // more than 10 s is not a toast "still showing": one that stays until
    // closed must not come back on a later visit.
    if (saved.lang !== document.documentElement.lang) return;
    const gone = Math.max(0, Date.now() - (Number(saved.at) || 0));
    if (gone > maxCarryMs) return;
    const fresh = unseen(region);
    for (const k of saved.kept) {
      const ms = typeof k.ms === "number" ? k.ms - gone : null;
      if (ms !== null && ms <= 0) continue;
      const box = document.createElement("template");
      box.innerHTML = String(k.html || "");
      const t = box.content.firstElementChild;
      if (!t || !t.matches(".toast[data-toast]")) continue;
      if (!fresh(t)) continue;
      if (!k.unread) {
        carried.set(t, ms);
        // Marked before it lands, so it shows in place and does not slide in.
        t.setAttribute("data-carried", "");
      }
      region.append(t);
    }
  })();

  new MutationObserver((changes) => {
    for (const c of changes) for (const n of c.addedNodes) if (n.nodeType === 1) armAll(n);
    watch();
  }).observe(document.body, { childList: true, subtree: true });
  armAll(document);
  watch();

  // A form that swaps <main> in place (swap.js) replaces #toasts with the
  // answer's. The toasts still showing move into it, under the answer's own,
  // as the same elements, so their timers and listeners carry on; they are
  // marked so they do not slide in again. One the answer draws again with
  // the same key, such as a result the live stream showed while the post ran,
  // keeps its place in the answer but stays the toast already showing, so it
  // is not read out or slid in twice; the answer's copy goes before it is
  // armed, dropping its address parameter all the same. An answer's toast
  // with no key is a new result even in the same words, such as the same
  // save made twice, so it is read out, and the old one with its words goes.
  // A swap that does not replace the region leaves them where they are.
  let leaving = null;
  document.addEventListener("htmx:beforeSwap", (e) => {
    const target = e.detail.target;
    const region = document.getElementById("toasts");
    leaving = region && target && target.contains(region) ? { region, toasts: Array.from(document.querySelectorAll(inRegion)) } : null;
  });
  document.addEventListener("htmx:afterSwap", () => {
    const was = leaving;
    leaving = null;
    const region = document.getElementById("toasts");
    if (!was || !region || was.region.isConnected) return;
    const answer = Array.from(region.querySelectorAll("[data-toast]"));
    const fresh = unseen(region);
    for (const t of was.toasts) {
      // Shown before the swap gave the address the answer's query, so its
      // parameters may have come back.
      drop(t);
      if (t.hasAttribute("data-closing")) continue;
      const twin = answer.find((a) => a.isConnected && sameKey(a, t));
      t.setAttribute("data-carried", "");
      if (twin) {
        drop(twin);
        twin.replaceWith(t);
      } else if (fresh(t)) region.append(t);
    }
  });

  // htmx swaps nothing from a 4xx or 5xx answer, out of band included, so its
  // toasts are added here; everything else stays as htmx and the page left
  // it. On window, this runs after every page's own say on the swap.
  window.addEventListener("htmx:beforeSwap", (e) => {
    const d = e.detail;
    if (d.shouldSwap || !d.xhr || d.xhr.status < 400) return;
    const region = document.getElementById("toasts");
    if (!region) return;
    const answer = document.createElement("template");
    answer.innerHTML = d.serverResponse || "";
    for (const t of answer.content.querySelectorAll("[hx-swap-oob] > [data-toast]")) region.prepend(document.importNode(t, true));
  });

  // Escape closes the newest toast, unless something else owns the key: an
  // open menu or dialog, or a field that uses it.
  const owners = ["details[open]", "dialog", "[role=dialog]", "[role=menu]", "[role=listbox]", "[aria-expanded=true]", "textarea", "select", "[contenteditable]"].join();
  const keyedInput = "input:not([type=button], [type=submit], [type=reset], [type=checkbox], [type=radio], [type=range], [type=color], [type=file], [type=image])";
  document.addEventListener(
    "keydown",
    (e) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      const at = document.activeElement;
      if (at && at.closest && (at.closest(owners) || at.matches(keyedInput))) return;
      if (document.querySelector("details.menu[open], details:is(.row-menu, .emergency)[open], dialog[open]")) return;
      const newest = document.querySelector(inRegion);
      if (newest) close(newest);
    },
    true,
  );
})();
