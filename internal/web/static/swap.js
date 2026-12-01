// Forms marked data-in-place post in the background and swap <main> with the
// same part of the page their post lands on, so the page does not reload and
// no history entry is added. Without script they post as plain forms. A
// button with its own hx-post may carry the mark instead of its form.
// An answer that is not 2xx swaps too: field errors and refusals show in
// place. One that lands on another page loads that page. One that is not a
// page, or none at all, shows an error toast and is never sent again.
// A 200 answer drawn at the post's own address swaps in place as well, so a
// form whose post draws a different page there, such as a confirm or a
// review page, must stay a plain form.
(() => {
  "use strict";
  const marked = "form[data-in-place], button[data-in-place]";
  // htmx fires most events on the swap's target, so the element is the request's.
  const markedOf = (d) => {
    const el = (d.requestConfig && d.requestConfig.elt) || d.elt;
    return el && el.matches && el.matches(marked) ? el : null;
  };
  // The button pressed: a marked button itself, or the form's submitter,
  // which may sit outside the form and name it with form=.
  const pressedOf = (el, d) => {
    if (el.matches("button")) return el;
    const ev = d.requestConfig && d.requestConfig.triggeringEvent;
    return (ev && ev.submitter) || null;
  };

  function failed() {
    const region = document.getElementById("toasts");
    const model = document.getElementById("swap-failed-toast");
    if (!region || !model) return;
    // The same failure again replaces the last one, so it is read out again.
    const shown = region.querySelector('[data-toast-key="swap-failed"]');
    if (shown) shown.remove();
    region.prepend(model.content.cloneNode(true));
  }

  // A post that runs past a second says so once to a screen reader, which
  // cannot see the busy ring; a quicker one says nothing.
  let running = 0;
  let slow = 0;
  document.addEventListener("htmx:beforeRequest", (e) => {
    const el = markedOf(e.detail);
    if (!el) return;
    const button = pressedOf(el, e.detail);
    // Busy draws the ring (buttons.css); the button stays enabled, so it keeps focus.
    if (button) button.setAttribute("aria-busy", "true");
    if (running++ === 0) slow = setTimeout(() => window.foremanSay(window.foremanText("common.swap.working")), 1000);
  });
  document.addEventListener("htmx:afterRequest", (e) => {
    const el = markedOf(e.detail);
    if (!el) return;
    const button = pressedOf(el, e.detail);
    if (button) button.removeAttribute("aria-busy");
    running = Math.max(0, running - 1);
    if (!running) clearTimeout(slow);
  });

  // On document, so it runs before toast.js's hook for error answers on window.
  document.addEventListener("htmx:beforeSwap", (e) => {
    const d = e.detail;
    if (!markedOf(d) || !d.xhr) return;
    const landed = new URL(d.xhr.responseURL || location.href, location.href);
    const asked = new URL(d.requestConfig.path, location.href);
    const answer = new DOMParser().parseFromString(String(d.serverResponse || ""), "text/html");
    if (landed.origin !== location.origin || (landed.pathname !== asked.pathname && landed.pathname !== location.pathname)) {
      d.shouldSwap = false;
      // The page loads again from its address, and a toast it showed only
      // once would be lost, so the answer's toasts go with it.
      if (landed.origin === location.origin && window.foremanCarry) window.foremanCarry(landed.pathname, answer.querySelectorAll("#toasts > [data-toast]"));
      location.assign(landed.href);
      return;
    }
    if (d.xhr.status >= 400) {
      d.shouldSwap = true;
      d.isError = false;
    }
    if (!d.shouldSwap) return;
    if (!answer.getElementById("main")) {
      d.shouldSwap = false;
      failed();
      return;
    }
    // Back on this page: the address takes the answer's own query, as a
    // reload would show it. A refusal is drawn at the post's address, which
    // is not a page to reload, so the address stays.
    if (landed.pathname === location.pathname && d.xhr.status < 400) history.replaceState(history.state, "", landed.pathname + landed.search);
  });
  document.addEventListener("htmx:sendError", (e) => {
    if (markedOf(e.detail)) failed();
  });

  // htmx gives focus back to the element with the same id, then to a new
  // [autofocus] such as the error summary. If neither, focus starts at the
  // heading of an error page, so its name is read, or else at <main>.
  document.addEventListener("htmx:afterSettle", (e) => {
    if (!markedOf(e.detail)) return;
    const at = document.activeElement;
    if (at && at !== document.body) return;
    const main = document.getElementById("main");
    const heading = e.detail.xhr && e.detail.xhr.status >= 400 && main && main.querySelector("h1");
    if (heading && !heading.hasAttribute("tabindex")) heading.setAttribute("tabindex", "-1");
    const to = heading || main;
    if (to) to.focus({ preventScroll: true });
  });
})();
