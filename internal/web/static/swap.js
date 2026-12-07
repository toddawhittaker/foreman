// Forms marked data-in-place post in the background and swap <main> with the
// same part of the page their post lands on, so the page does not reload and
// no history entry is added. Without script they post as plain forms. A
// button with its own hx-post may carry the mark instead of its form.
// An answer that is not 2xx swaps too: field errors and refusals show in
// place. One that lands on another page loads that page. One that is not a
// page, or none at all, shows an error toast and is never sent again.
// A 200 answer drawn at the post's own address swaps in place as well, so a
// form whose post draws a different page there, such as a confirm or a
// review page, must stay a plain form; the mods plan, which over plain HTTP
// needs htmx's request (SPEC 14.10, 17.24), is the exception.
// A link into the plan (data-plan-link) draws it as the whole page, as a
// load would (SPEC 16.3), and waits as a button does.
(() => {
  "use strict";
  const marked = "form[data-in-place], button[data-in-place]";
  const planLink = "a[data-plan-link]";
  // The element of the request htmx fires an event for, when it matches
  // sel. htmx fires most events on the swap's target, so the element is the
  // request's.
  const eltOf = (d, sel) => {
    const el = (d.requestConfig && d.requestConfig.elt) || d.elt;
    return el && el.matches && el.matches(sel) ? el : null;
  };
  const markedOf = (d) => eltOf(d, marked);
  const planLinkOf = (d) => eltOf(d, planLink);
  // The button that shows a press of button: the button itself, unless it
  // is not drawn, as a form's hidden first button that a field's Enter
  // presses so that Enter saves (newmap.html, settings.html). Then the wait
  // shows on the form's drawn submit that sends the same way, one with no
  // name of its own and no formaction, its primary one first, so the
  // button a person sees is the one that is busy.
  const submits = 'button:not([type]), button[type="submit"]';
  const drawn = (el) => el.getClientRects().length > 0;
  function shownFor(button) {
    const form = button && button.form;
    if (!form || drawn(button)) return button;
    const same = Array.from(form.elements).filter((b) => b.matches(submits) && drawn(b) && !b.name && !b.hasAttribute("formaction"));
    return same.find((b) => b.matches(".button--primary")) || same[0] || button;
  }
  // The button pressed: a marked button itself, or the form's submitter,
  // which may sit outside the form and name it with form=.
  const pressedOf = (el, d) => {
    if (el.matches("button")) return el;
    const ev = d.requestConfig && d.requestConfig.triggeringEvent;
    return shownFor((ev && ev.submitter) || null);
  };

  // Shows the toast drawn in layout.html's <template id="swap-NAME-toast">,
  // whose key is swap-NAME. The same again replaces the last one, so it is
  // read out again.
  function toast(name) {
    const region = document.getElementById("toasts");
    const model = document.getElementById(`swap-${name}-toast`);
    if (!region || !model) return null;
    const shown = region.querySelector(`[data-toast-key="swap-${name}"]`);
    if (shown) shown.remove();
    region.prepend(model.content.cloneNode(true));
    return region.querySelector(`[data-toast-key="swap-${name}"]`);
  }
  const failed = () => toast("failed");

  // One busy shape for every button that waits on a request (DESIGN 7.1),
  // kept here because every page loads this script: aria-busy draws the ring
  // before the words (buttons.css) and aria-disabled says the button does
  // nothing now. It is never disabled, so it keeps focus, and a press on it
  // while busy is dropped below. A button with an icon shows the ring in the
  // icon's place; one without takes the ring's room from its own padding,
  // which only the page knows, so its size never changes. A plain link, in
  // a line of text or a row of actions, has no padding to give, so it draws
  // no ring (data-busy-bare): its underline turns dotted and the pointer
  // shows progress, and nothing beside it moves (DESIGN 7.1). Other
  // scripts call window.foremanBusy(button, on).
  const busyProps = ["--busy-pad-start", "--busy-pad-end", "--busy-gap"];
  function busy(button) {
    if (button.getAttribute("aria-busy") === "true") return;
    const icon = getComputedStyle(button, "::before").content;
    const s = getComputedStyle(button);
    const noIcon = icon === "none" || icon === "normal";
    if (noIcon && !parseFloat(s.paddingInlineStart) && !parseFloat(s.paddingInlineEnd)) {
      button.setAttribute("data-busy-bare", "");
    } else if (noIcon) {
      button.style.setProperty("--busy-pad-start", s.paddingInlineStart);
      button.style.setProperty("--busy-pad-end", s.paddingInlineEnd);
      button.style.setProperty("--busy-gap", `${parseFloat(s.columnGap) || 0}px`);
      button.setAttribute("data-busy-room", "");
    }
    button.setAttribute("aria-busy", "true");
    button.setAttribute("aria-disabled", "true");
  }
  // It takes aria-disabled off outright, so a caller never uses it on a
  // button that was aria-disabled for another reason.
  function idle(button) {
    button.removeAttribute("aria-busy");
    button.removeAttribute("aria-disabled");
    button.removeAttribute("data-busy-room");
    button.removeAttribute("data-busy-bare");
    for (const p of busyProps) button.style.removeProperty(p);
    if (!button.style.length) button.removeAttribute("style");
  }
  window.foremanBusy = (button, on) => {
    if (button) (on ? busy : idle)(button);
  };
  // A second press of a busy button, or of a link into the plan while it
  // loads, by pointer, key or a field's Enter (the implicit submit is a
  // click on the form's first button, which may be a hidden one whose wait
  // shows on another, shownFor), does nothing: it is stopped here, before
  // htmx or a page's script sees it. It says nothing new either: the busy
  // look, and "Working" after a second, already say that this button's
  // change runs. The busy toast is for a press on another control while a
  // change runs (DESIGN 7.1).
  document.addEventListener("click", (e) => {
    const el = e.target.closest && e.target.closest("button, a[data-plan-link]");
    if (!el) return;
    const shown = el.matches("button") ? shownFor(el) : el;
    if (shown.getAttribute("aria-busy") !== "true") return;
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);
  // A wait that runs past a second says "Working" once to a screen reader,
  // which cannot see the busy ring; a quicker one says nothing. The function
  // it returns ends the wait, and empties the announcer if it was said.
  function working() {
    let spoke = false;
    const slow = setTimeout(() => {
      spoke = true;
      window.foremanSay(window.foremanText("common.swap.working"));
    }, 1000);
    return () => {
      clearTimeout(slow);
      if (spoke) window.foremanSay("");
      spoke = false;
    };
  }

  // A plain post, one that loads the page its answer is, keeps its pressed
  // button busy until that page comes, and says "Working" as an in-place
  // post does. It is marked just after the submit, so the press itself
  // still sends, and only when no script stopped the submit. A page the
  // browser brings back from its back-forward cache is idle again, and so
  // is one whose load was stopped (Esc, the Stop button), which the
  // Navigation API reports as a navigateerror; with that API nothing else
  // ends the wait, however long the answer takes, so a slow post such as
  // Generate step 3's save, which runs the game (SPEC 17.19), is never
  // sent twice. Without it a stopped load cannot be told from a slow
  // answer, so the wait ends after plainMs, longer than any plain post
  // takes, and says that the change may still be running (its own toast,
  // not the busy one, which speaks of another change), so the button can
  // be pressed again but not unknowingly. plainMs is
  // four times the 30 seconds step 3's save, the slowest, waits on its
  // change, which leaves its upload and the next page's load room too
  // (DESIGN 7.1). A get, such as a search, a form htmx
  // sends, a post whose answer is a file (data-download), which leaves the
  // page as it is, and sign-out (data-never-busy), which must always work,
  // as on a shared machine, are left alone.
  const plainMs = 120000;
  const plainBusy = new Set();
  let plainQuiet = null;
  let plainTimer = 0;
  document.addEventListener("submit", (e) => {
    const form = e.target;
    if (e.defaultPrevented || !(form instanceof HTMLFormElement)) return;
    const submitter = e.submitter;
    const method = ((submitter && submitter.getAttribute("formmethod")) || form.getAttribute("method") || "get").toLowerCase();
    const target = (submitter && submitter.getAttribute("formtarget")) || form.getAttribute("target") || "";
    if (method !== "post" || (target && target !== "_self") || form.matches("[hx-post], [hx-get], [data-download], [data-never-busy]")) return;
    const button = shownFor(submitter || form.querySelector(submits));
    if (!button || button.form !== form) return;
    setTimeout(() => {
      if (e.defaultPrevented) return;
      busy(button);
      plainBusy.add(button);
      if (!plainQuiet) plainQuiet = working();
      if (window.navigation) return;
      clearTimeout(plainTimer);
      plainTimer = setTimeout(() => {
        plainIdle();
        toast("waited");
      }, plainMs);
    });
  });
  function plainIdle() {
    for (const b of plainBusy) idle(b);
    plainBusy.clear();
    clearTimeout(plainTimer);
    if (plainQuiet) plainQuiet();
    plainQuiet = null;
  }
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) plainIdle();
  });
  if (window.navigation) window.navigation.addEventListener("navigateerror", plainIdle);
  // A form that redraws one part of its page and is marked data-busy, such
  // as the Plan panel's, keeps its pressed button busy until the answer is
  // in. A form sent by script has no submitter, so its first button is the
  // one that waits.
  document.addEventListener("htmx:beforeSend", (e) => {
    const el = e.detail.elt;
    const xhr = e.detail.xhr;
    if (!xhr || !el || !el.matches || !el.matches("form[data-busy]")) return;
    const button = pressedOf(el, e.detail) || el.querySelector("button");
    if (!button) return;
    busy(button);
    const ended = () => {
      if (xhr.readyState !== 4) return;
      xhr.removeEventListener("readystatechange", ended);
      idle(button);
    };
    xhr.addEventListener("readystatechange", ended);
  });

  // One in-place post at a time: a second form's answer would land in the
  // <main> the first one's swap has already replaced, saved but never shown.
  // A post that runs past a second says so once to a screen reader, which
  // cannot see the busy ring; a quicker one says nothing, and an upload,
  // whose drop zone reads its own progress, never does. The bookkeeping is
  // tied to the request itself, as the live stream can redraw the form during
  // it and htmx's later events then fire on an element no longer in the page.
  // It ends when the request does, before htmx swaps the answer in, so a
  // "Working" still waiting is dropped, or one said is emptied from the
  // announcer, before the answer's toast is read; a request that fails shows
  // the error toast. A press dropped because another post runs says so in a
  // toast, so it is neither silent nor unseen.
  // An answer that loads another page leaves this one live until that page
  // comes, so the post stays running till then: its button stays busy, its
  // form is marked data-leaving, which keeps a drop zone's bar (dropzone.js),
  // no in-place form is sent again, and a post that is not an upload says
  // "Working" again after a second. A page the browser brings back from its
  // back-forward cache is idle again, and so is one whose load was stopped
  // (Esc, the Stop button), which the Navigation API reports as a
  // navigateerror; without that API a stopped load leaves the page busy.
  // Presses dropped during one post show the busy toast once: while it
  // shows, a repeat, as a held Enter sends every few milliseconds, is
  // neither drawn nor read again.
  let running = false;
  let leaving = null;
  let busyShown = null;
  // A repeat within this time of the busy toast is a held key, not a new
  // press: it is neither drawn nor read again.
  const busyQuietMs = 2000;
  const dropBusy = () => {
    const shown = document.querySelector('#toasts > [data-toast-key="swap-busy"]');
    if (shown) shown.remove();
  };
  // The id of the open row the pressed button sits in, which the answer
  // draws closed; it is opened again after the swap, and its summary takes
  // focus if the button is gone.
  let keptRow = "";
  function sayBusy() {
    const shown = busyShown && Date.now() - busyShown.at < busyQuietMs ? busyShown.toast : null;
    if (shown && shown.isConnected && !shown.hasAttribute("data-closing")) return;
    busyShown = { at: Date.now(), toast: toast("busy") };
  }
  // A press that reaches htmx from the busy button itself, as a script's
  // requestSubmit does, is dropped too and says nothing new.
  document.addEventListener("htmx:beforeRequest", (e) => {
    const el = markedOf(e.detail) || planLinkOf(e.detail);
    if (!running || !el) return;
    e.preventDefault();
    const pressed = el.matches("a") ? el : pressedOf(el, e.detail);
    if (pressed && pressed.getAttribute("aria-busy") === "true") return;
    sayBusy();
  });

  // A link into the plan waits as an in-place post does: busy, "Working"
  // after a second, and one at a time with the posts. So does a post whose
  // answer sends htmx on to the plan with HX-Location: its button stays
  // busy through htmx's request for the plan (handOver), which htmx makes
  // at once from <body>. The page is drawn anew when the plan comes; a
  // request that fails leaves this page as it was, idle again, with the
  // error toast.
  let handOver = null;
  // What was pressed to leave each page for the plan, by the page's
  // address: its id, or a link's href, as a row's links have no id. Back
  // gives it focus again (htmx:historyRestore below).
  const leftFrom = new Map();
  const here = () => location.pathname + location.search;
  function leaveFrom(el) {
    if (el) leftFrom.set(here(), { id: el.id, href: el.matches("a") ? el.getAttribute("href") : "" });
  }
  function waitOn(xhr, button, quiet) {
    running = true;
    if (button) busy(button);
    const ended = () => {
      if (xhr.readyState !== 4) return;
      xhr.removeEventListener("readystatechange", ended);
      running = false;
      if (button) idle(button);
      quiet();
      dropBusy();
      // A plan that never came leaves this page here, so nothing was left.
      if (!xhr.status || xhr.status >= 400) leftFrom.delete(here());
    };
    xhr.addEventListener("readystatechange", ended);
    xhr.addEventListener("error", failed, { once: true });
    xhr.addEventListener("timeout", failed, { once: true });
  }
  document.addEventListener("htmx:beforeSend", (e) => {
    const xhr = e.detail.xhr;
    if (!xhr) return;
    const link = planLinkOf(e.detail);
    if (link) {
      leaveFrom(link);
      waitOn(xhr, link, working());
      return;
    }
    if (handOver && e.detail.elt === document.body) {
      const { button, quiet } = handOver;
      handOver = null;
      waitOn(xhr, button, quiet);
    }
  });
  // Sent: htmx fires this right after beforeRequest, once no listener has
  // cancelled the request.
  document.addEventListener("htmx:beforeSend", (e) => {
    const el = markedOf(e.detail);
    const xhr = e.detail.xhr;
    if (!el || !xhr) return;
    running = true;
    const button = pressedOf(el, e.detail);
    // A file field may sit outside its form and name it with form=.
    const form = el.closest("form") || el.form;
    const upload = form && Array.from(form.elements).some((f) => f.type === "file" && f.files && f.files.length);
    let quietNow = () => {};
    const say = () => {
      if (!upload) quietNow = working();
    };
    const quiet = () => quietNow();
    xhr.foremanLeave = () => {
      running = true;
      if (button) busy(button);
      if (form) form.setAttribute("data-leaving", "");
      say();
      leaving = { button, form, quiet };
    };
    if (button) busy(button);
    const row = (button || el).closest("details[data-keep-open][id]");
    keptRow = row ? row.id : "";
    say();
    const ended = () => {
      if (xhr.readyState !== 4) return;
      xhr.removeEventListener("readystatechange", ended);
      // Sent on to the plan: the wait goes on through htmx's request for
      // it, which htmx makes as soon as this answer is read; one it never
      // makes ends the wait then.
      if (xhr.status < 300 && xhr.getResponseHeader("HX-Location")) {
        leaveFrom(button);
        const h = { button, quiet };
        handOver = h;
        setTimeout(() => {
          if (handOver !== h) return;
          handOver = null;
          running = false;
          if (button) idle(button);
          quiet();
        });
        return;
      }
      running = false;
      if (button) idle(button);
      quiet();
      // Nothing runs any more, so the busy toast is no longer true.
      dropBusy();
    };
    xhr.addEventListener("readystatechange", ended);
    xhr.addEventListener("error", failed, { once: true });
    xhr.addEventListener("timeout", failed, { once: true });
  });

  // Every way out of the wait for another page: the button idle, the form
  // unmarked, which ends a drop zone's bar, "Working" dropped, and the busy
  // toast gone, as no change runs any more.
  // A stopped load also shows the answer's toasts here, since the change
  // was made and the next page that would have said so never came.
  function clearLeaving(stopped) {
    if (!leaving) return;
    const { button, form, quiet } = leaving;
    leaving = null;
    running = false;
    if (button) idle(button);
    if (form) form.removeAttribute("data-leaving");
    quiet();
    dropBusy();
    if (stopped && window.foremanShowCarried) window.foremanShowCarried();
  }
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) clearLeaving(false);
  });
  if (window.navigation) window.navigation.addEventListener("navigateerror", () => clearLeaving(true));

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
      // After the assign: one that cancels a load already under way fires
      // navigateerror for it at once, which must not clear this leave.
      if (d.xhr.foremanLeave) d.xhr.foremanLeave();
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
    // The page stays where it was. The browser's scroll anchoring would
    // otherwise move it, as the old <main> it anchors to leaves while the
    // new one comes in. A refusal's error takes focus and is brought into
    // view instead.
    keptScroll = d.xhr.status < 400 ? { x: window.scrollX, y: window.scrollY } : null;
    const notice = document.getElementById("release-notice");
    keptNotice = notice ? { from: notice.getAttribute("hx-get"), html: notice.innerHTML } : null;
    topBar(answer);
  });
  let keptScroll = null;
  // The world page's release notice loads after the page is drawn, so the
  // answer holds only its short "checking" line. The notice already shown
  // takes its place until the load answers, so the page around it keeps its
  // height and the kept scroll still shows the same part of the page.
  let keptNotice = null;
  const keepScroll = () => {
    if (keptNotice) {
      const notice = document.getElementById("release-notice");
      if (notice && notice.getAttribute("hx-get") === keptNotice.from) notice.innerHTML = keptNotice.html;
      keptNotice = null;
    }
    if (keptScroll) window.scrollTo(keptScroll.x, keptScroll.y);
  };

  // The top bar's world name sits outside <main>, so it is copied from the
  // answer, which a rename of the active world changes. An answer with no
  // top bar, such as a bare error page, leaves it as it is.
  function topBar(answer) {
    const strip = document.querySelector("body > header.site .site-strip");
    const drawn = answer.querySelector("body > header.site .site-strip");
    if (!strip || !drawn) return;
    const now = strip.querySelector(".site-world");
    const next = drawn.querySelector(".site-world");
    if (now && next && now.textContent === next.textContent) return;
    if (now) now.remove();
    if (next) strip.prepend(document.importNode(next, true));
  }

  document.addEventListener("htmx:afterSwap", (e) => {
    if (!markedOf(e.detail)) return;
    keepScroll();
    if (!keptRow) return;
    const row = document.getElementById(keptRow);
    if (row && row.matches("details")) row.open = true;
  });
  // htmx gives focus back to the element with the same id, then to a new
  // [autofocus] such as the error summary. If neither, as when the pressed
  // button is now disabled or gone, focus starts at the summary of the row
  // kept open, at the Server page's heading, as after a live update
  // (live.js), or at the page's own heading, so its name is read, or else at
  // <main>. The page does not jump for it, but a heading or summary out of
  // view, or under the pinned top bar, which the scroll padding keeps clear,
  // is brought just into view, so what is read is also what shows
  // (WCAG 2.4.11).
  document.addEventListener("htmx:afterSettle", (e) => {
    if (!markedOf(e.detail)) return;
    keepScroll();
    keptScroll = null;
    const row = keptRow && document.getElementById(keptRow);
    keptRow = "";
    const at = document.activeElement;
    if (at && at !== document.body) {
      // A message the answer drew to take focus may lie outside the kept
      // scroll; it is brought just into view, so what is read is also what
      // shows (WCAG 2.4.11).
      if (at.matches("[autofocus]")) at.scrollIntoView({ block: "nearest" });
      return;
    }
    const main = document.getElementById("main");
    const summary = row && row.open ? row.querySelector(":scope > summary") : null;
    const heading = summary || document.getElementById("control-heading") || (main && main.querySelector("h1"));
    if (heading && heading.matches("h1") && !heading.hasAttribute("tabindex")) heading.setAttribute("tabindex", "-1");
    const to = heading || main;
    if (!to) return;
    to.focus({ preventScroll: true });
    if (heading) heading.scrollIntoView({ block: "nearest" });
  });

  // Back or Forward to a page htmx drew, or left for the plan: htmx brings
  // the whole page back from its history, where it was scrolled, and focus
  // would be lost with the page it replaced. A row's menu left open comes
  // back closed, so the page neither reads out an expanded menu nor has it
  // cover the next row. Focus goes back to what was pressed to leave, so a
  // keyboard user far down a long list keeps their place: the link or
  // button itself, or, for one in a row's menu, that menu's button. If it
  // is not on the page, or cannot take focus, focus starts at the page's
  // heading, so its name is read, as after a swap, or else at <main>.
  document.addEventListener("htmx:historyRestore", (e) => {
    for (const menu of document.querySelectorAll("details.row-menu[open]")) menu.open = false;
    let to = pressedBefore((e.detail && e.detail.path) || here());
    if (to) {
      to.focus({ preventScroll: true });
      if (document.activeElement === to) {
        to.scrollIntoView({ block: "nearest" });
        return;
      }
    }
    const main = document.getElementById("main");
    const heading = document.getElementById("control-heading") || (main && main.querySelector("h1"));
    if (heading && heading.matches("h1") && !heading.hasAttribute("tabindex")) heading.setAttribute("tabindex", "-1");
    to = heading || main;
    if (to) to.focus({ preventScroll: true });
  });
  // The element pressed to leave the page at path, as it is drawn now, or
  // null. It is given focus once: the entry goes as it is read, so a later
  // Back to the page, after Forward or after leaving it some other way,
  // starts at its heading, not at a control pressed long before.
  function pressedBefore(path) {
    const was = leftFrom.get(path);
    leftFrom.delete(path);
    if (!was) return null;
    let el = was.id ? document.getElementById(was.id) : null;
    if (!el && was.href) el = Array.from(document.querySelectorAll("a[href]")).find((a) => a.getAttribute("href") === was.href) || null;
    if (!el) return null;
    const menu = el.closest("details.row-menu");
    return menu ? menu.querySelector(":scope > summary") : el;
  }
})();
