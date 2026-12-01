// Forms marked data-in-place post in the background and swap <main> with the
// same part of the page their post lands on, so the page does not reload and
// no history entry is added. Without script they post as plain forms.
// An answer that is not 2xx swaps too: field errors and refusals show in
// place. One that lands on another page loads that page. One that is not a
// page, or none at all, shows an error toast and is never sent again.
(() => {
  "use strict";
  const marked = "form[data-in-place]";
  // htmx fires most events on the swap's target, so the form is the request's.
  const formOf = (d) => {
    const f = (d.requestConfig && d.requestConfig.elt) || d.elt;
    return f && f.matches && f.matches(marked) ? f : null;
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

  // The pressed button, for a submit whose event does not name it.
  const pressed = new WeakMap();
  document.addEventListener("click", (e) => {
    const b = e.target.closest && e.target.closest("button, input[type=submit]");
    if (b && b.form && b.form.matches(marked) && b.type === "submit") pressed.set(b.form, b);
  });

  const busy = new WeakMap();
  document.addEventListener("htmx:beforeRequest", (e) => {
    const form = formOf(e.detail);
    if (!form) return;
    const ev = e.detail.requestConfig && e.detail.requestConfig.triggeringEvent;
    const button = (ev && ev.submitter) || pressed.get(form) || form.querySelector("button[type=submit], button:not([type])");
    if (!button) return;
    // Busy draws the ring (buttons.css); the button stays enabled, so it keeps focus.
    button.setAttribute("aria-busy", "true");
    busy.set(form, button);
  });
  document.addEventListener("htmx:afterRequest", (e) => {
    const form = formOf(e.detail);
    const button = form && busy.get(form);
    if (button) button.removeAttribute("aria-busy");
  });

  // On document, so it runs before toast.js's hook for error answers on window.
  document.addEventListener("htmx:beforeSwap", (e) => {
    const d = e.detail;
    if (!formOf(d) || !d.xhr) return;
    const landed = new URL(d.xhr.responseURL || location.href, location.href);
    const asked = new URL(d.requestConfig.path, location.href);
    if (landed.pathname !== asked.pathname && landed.pathname !== location.pathname) {
      d.shouldSwap = false;
      location.assign(landed.href);
      return;
    }
    if (d.xhr.status >= 400) {
      d.shouldSwap = true;
      d.isError = false;
    }
    if (!d.shouldSwap) return;
    const answer = new DOMParser().parseFromString(String(d.serverResponse || ""), "text/html");
    if (!answer.getElementById("main")) {
      d.shouldSwap = false;
      failed();
    }
  });
  document.addEventListener("htmx:sendError", (e) => {
    if (formOf(e.detail)) failed();
  });

  // htmx gives focus back to the element with the same id, then to a new
  // [autofocus] such as the error summary; if neither, focus starts at <main>.
  document.addEventListener("htmx:afterSettle", (e) => {
    if (!formOf(e.detail)) return;
    queueMicrotask(() => {
      const at = document.activeElement;
      if (at && at !== document.body) return;
      const main = document.getElementById("main");
      if (main) main.focus({ preventScroll: true });
    });
  });
})();
