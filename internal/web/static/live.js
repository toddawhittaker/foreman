// Live pages (SPEC 16.3). Says so when live updates stop, and keeps keyboard
// focus when the Server page swaps in a region. Without this script the
// pages still work; they just do not follow the game.
(() => {
  "use strict";
  // Every signed-in page loads this script, and a live page loads it again.
  if (window.foremanLive) return;

  // A stream that ends by design is back within a few seconds, before this.
  const graceMs = 5000;
  let timer = null;
  // Each stream that is down, by name: the page's own and the Console's log
  // can drop apart, and the note stays while either is down.
  const down = new Set();

  // Text and speech come from text.js.
  const t = window.foremanText;
  const announce = window.foremanSay;

  // Called when a live connection drops; shows the note once it has
  // stayed down for the grace period, and reads it out once.
  function lost(stream = "page") {
    down.add(stream);
    if (timer !== null || document.getElementById("live-lost")) return;
    timer = setTimeout(() => {
      timer = null;
      // The note is the message partial the layout sent in a <template>
      // (DESIGN 7.3), so it reads and looks as every other note does.
      const note = document.getElementById("live-lost-note")?.content.firstElementChild?.cloneNode(true);
      if (note) document.querySelector("main h1")?.after(note);
      announce(t("js.live.stopped"));
    }, graceMs);
  }

  // Called when a live connection is open again.
  function back(stream = "page") {
    down.delete(stream);
    if (down.size > 0) return;
    clearTimeout(timer);
    timer = null;
    document.getElementById("live-lost")?.remove();
  }

  window.foremanLive = { lost, back };

  document.addEventListener("htmx:sseError", () => lost());
  document.addEventListener("htmx:sseOpen", () => back());

  // Each event of a page's stream names the state it sent as its id, then
  // the failure it sent after a space, and the browser sends the last one
  // back when it reconnects, so the stream reads out only a change the page
  // has not shown (DESIGN 7.5). A stream refused on a reconnect, as during a
  // restart, is closed for good, and htmx opens a new one from sse-connect
  // with no id, and so is one Back brings back from htmx's history; so that
  // address's "shown" and "failed" follow what the page shows now, and so
  // does "online", who its players panel lists online (SPEC 16.3), which the
  // panel carries in data-listed-online, or leaves out when it does not know.
  // A message the page drops (the announcement) is still one it has had, so
  // this listens before the drop, and again after it, when a swapped panel
  // lists who the stream sent; one that only triggers a load (the mods
  // notice) has no "before".
  function follow(e) {
    const id = e.detail?.lastEventId;
    const stream = e.target.closest?.("[sse-connect]");
    const address = stream?.getAttribute("sse-connect");
    if (!id || !address) return;
    const space = id.indexOf(" ");
    const state = space < 0 ? id : id.slice(0, space);
    const failed = space < 0 ? "" : id.slice(space + 1);
    const next = new URL(address, location.href);
    if (!next.searchParams.has("shown")) return;
    const before = next.search;
    next.searchParams.set("shown", state);
    if (next.searchParams.has("failed")) next.searchParams.set("failed", failed);
    const panel = stream.querySelector("#server-players");
    if (panel) {
      const listed = panel.querySelector("[data-listed-online]");
      if (listed) next.searchParams.set("online", listed.getAttribute("data-listed-online"));
      else next.searchParams.delete("online");
    }
    if (next.search === before) return;
    stream.setAttribute("sse-connect", next.pathname + next.search);
  }
  document.addEventListener("htmx:sseBeforeMessage", follow);
  document.addEventListener("htmx:sseMessage", follow);

  // The active world changed in a switch, so this page's world is no longer
  // the one the Server page shows: load the page again to show the new one.
  // The reload would drop the announcement, so the sentence is kept for the
  // next page to read out (SPEC 16.3). The server's sentence is kept as it
  // came; when there was none, the stored value is empty and the next page
  // says the standard sentence in its own language.
  const movedKey = "foreman-moved";
  // The load a page after a switch goes on from ("moved") counts once, on
  // the server's answer, so it leaves the address at once.
  {
    const here = new URL(location.href);
    if (here.searchParams.has("moved")) {
      here.searchParams.delete("moved");
      history.replaceState(history.state, "", here.pathname + here.search + here.hash);
    }
  }
  document.addEventListener("htmx:sseMessage", (e) => {
    if (e.target.getAttribute("sse-swap") !== "moved") return;
    try {
      sessionStorage.setItem(movedKey, e.target.textContent);
    } catch (_) {
      // Without storage the page still reloads, only silently.
    }
    // The reload drops this page's toasts, and another open page, reloaded
    // first, may have shown the switch's Done toast. The reload names this
    // page's load, the stream's "toasted", so it shows the toasts this page
    // had not, once; they then drop the parameter (DESIGN 6, "Toasts").
    const next = new URL(location.href);
    const stream = document.getElementById("main")?.getAttribute("sse-connect");
    const seq = stream ? new URL(stream, location.href).searchParams.get("toasted") : null;
    next.search = seq ? `?moved=${seq}` : "";
    if (next.href === location.href) location.reload();
    else location.replace(next.href);
  });

  // After a reload that followed a switch, focus goes to the page's heading,
  // the world's name and state, and the sentence is read out. The pause lets a screen reader settle on
  // the new page first.
  try {
    const said = sessionStorage.getItem(movedKey);
    if (said !== null) {
      sessionStorage.removeItem(movedKey);
      document.getElementById("control-heading")?.focus();
      setTimeout(() => announce(said || t("js.live.moved")), 500);
    }
  } catch (_) {
    // Storage is blocked, so there is nothing to read out.
  }

  // A region swap removes the element that had focus. htmx gives focus back
  // to the new element with the same id; when there is none, focus goes to
  // the page's heading, which names the world and its state, instead of the
  // top of the page (DESIGN 5).
  //
  // A player's actions are a details element in the players region. Its
  // open state and the button inside it that had focus are copied to the
  // new row with the same id, so an update to the list does not close the
  // row in the admin's hands. A player who leaves keeps their row, now with
  // the actions an offline player has: focus stays on the same control when
  // it is still there, such as Ban, else on the row's summary. Only a row
  // that is gone sends focus to the players heading (DESIGN 8.12).
  // The keys of the result toasts this page has shown, from its load on.
  const shownToasts = new Set(Array.from(document.querySelectorAll("[data-toast-key]"), (t) => t.getAttribute("data-toast-key")));
  // Whether the stream's next sentence carries a result's words: an update
  // sends a toast it reads in its own sentence (data-said) just before that
  // sentence.
  let resultSaid = false;
  let held = null;
  let heldFocus = "";
  let heldRow = "";
  let openRows = [];
  document.addEventListener("htmx:sseBeforeMessage", (e) => {
    // The server's sentence is read out here rather than swapped in, so it
    // can be emptied first. One that carries a result's words is kept, so
    // the state it leads to, which can come in the next update a few
    // milliseconds later, as when a stop ends a start, is read after it
    // rather than in its place (DESIGN 6, "Toasts").
    if (e.target.getAttribute("sse-swap") === "announce") {
      e.preventDefault();
      const doc = new DOMParser().parseFromString(e.detail.data, "text/html");
      announce(doc.body.textContent.trim(), "announcer", resultSaid);
      resultSaid = false;
      return;
    }
    // A result's toasts go first in #toasts, as htmx's out-of-band swap
    // puts them, and toast.js reads each out (DESIGN 6, "Toasts"). A toast
    // this page has shown, closed or not, never comes back.
    if (e.target.getAttribute("sse-swap") === "toast") {
      e.preventDefault();
      const region = document.getElementById("toasts");
      const answer = document.createElement("template");
      answer.innerHTML = e.detail.data;
      resultSaid = Boolean(answer.content.querySelector("[hx-swap-oob] > [data-toast][data-said]"));
      if (!region) return;
      for (const t of answer.content.querySelectorAll("[hx-swap-oob] > [data-toast]")) {
        const key = t.getAttribute("data-toast-key");
        if (key && shownToasts.has(key)) continue;
        if (key) shownToasts.add(key);
        region.prepend(document.importNode(t, true));
      }
      return;
    }
    // The strip's update swaps only out of band; nothing on the page moves.
    if (e.target.getAttribute("sse-swap") === "strip") return;
    held = e.target.contains(document.activeElement) ? e.target : null;
    heldFocus = held ? document.activeElement.id : "";
    heldRow = held ? (document.activeElement.closest("details[id]")?.id ?? "") : "";
    openRows = Array.from(e.target.querySelectorAll("details[open][id]"), (d) => d.id);
  });
  document.addEventListener("htmx:sseMessage", (e) => {
    for (const id of openRows) {
      const row = document.getElementById(id);
      if (row && e.target.contains(row)) row.open = true;
    }
    openRows = [];
    if (held !== e.target) return;
    held = null;
    const again = heldFocus && document.getElementById(heldFocus);
    if (again && e.target.contains(again)) again.focus({ preventScroll: true });
    if (e.target.contains(document.activeElement)) return;
    const row = heldRow && document.getElementById(heldRow);
    if (row && e.target.contains(row)) row.querySelector(":scope > summary")?.focus({ preventScroll: true });
    if (e.target.contains(document.activeElement)) return;
    const heading = e.target.getAttribute("sse-swap") === "players" ? "players-heading" : "control-heading";
    document.getElementById(heading)?.focus();
  });

  // A live update can hide the control that has focus without replacing it:
  // on Chat, the form goes while the game is not running. Focus then goes to
  // the page's heading, which says the game stopped, not to the top of the
  // page (DESIGN 5, 8.14).
  let focusBefore = null;
  document.addEventListener("htmx:sseBeforeMessage", () => {
    focusBefore = document.activeElement;
  });
  document.addEventListener("htmx:sseMessage", () => {
    const was = focusBefore;
    focusBefore = null;
    if (!was || was === document.body || !was.isConnected || was.checkVisibility()) return;
    document.getElementById("control-heading")?.focus();
  });

  // Closing the Undo row posts without a reload (the form works without
  // script). The server answers with no body, so the row is removed here, and
  // focus goes to the first control of the plate, not to the top of the page
  // (DESIGN 7.3, SPEC 17.9). The next live update brings the page in line.
  // That update can come first: it redraws the plate, the form that sent the
  // close is gone, and its answer never reaches this page. So the close is
  // remembered when it is sent, and whichever comes first, the answer or the
  // update, moves focus.
  let closing = false;
  function focusFirstControl() {
    closing = false;
    const first = document.querySelector(".server-actions :is(a, button)");
    (first ?? document.getElementById("control-heading"))?.focus();
  }
  document.addEventListener("htmx:beforeRequest", (e) => {
    if (e.target.hasAttribute?.("data-dismiss-result")) closing = true;
  });
  document.addEventListener("htmx:afterRequest", (e) => {
    const form = e.target;
    if (!form.hasAttribute?.("data-dismiss-result")) return;
    if (!e.detail.successful) {
      closing = false;
      return;
    }
    form.closest(".result-undo")?.remove();
    document.getElementById("result-map-note")?.remove();
    if (closing) focusFirstControl();
  });
  document.addEventListener("htmx:sseMessage", (e) => {
    if (closing && !document.getElementById("result-undo") && e.target.querySelector(".server-actions")) focusFirstControl();
  });

  // Chat (SPEC 8.5): the field empties as a message goes, so the next can be
  // typed while it is sent. The answer swaps the whole panel, field
  // included; what was typed meanwhile is put back with its caret, and a
  // refused message comes back only into a field left empty. A send that
  // gets no answer puts its words back into an empty field.
  let chatSent = null;
  let chatTyped = null;
  const chatField = () => document.getElementById("chat-message");
  document.addEventListener("htmx:beforeRequest", (e) => {
    const f = chatField();
    if (!f || !e.detail.elt?.closest?.("#chat-panel")) return;
    chatSent = f.value;
    f.value = "";
  });
  document.addEventListener("htmx:beforeSwap", (e) => {
    if (e.detail.target?.id !== "chat-panel") return;
    const f = chatField();
    chatTyped = f && f.value !== "" ? { value: f.value, start: f.selectionStart, end: f.selectionEnd, focused: document.activeElement === f } : null;
  });
  // Only the chat panel's own answer ends a send; a live swap of another
  // region meanwhile must not drop the words a failed send puts back.
  document.addEventListener("htmx:afterSwap", (e) => {
    if (e.detail.target?.id !== "chat-panel") return;
    const typed = chatTyped;
    chatTyped = null;
    chatSent = null;
    const f = chatField();
    if (!typed || !f) return;
    f.value = typed.value;
    if (typed.focused) f.focus({ preventScroll: true });
    f.setSelectionRange(typed.start, typed.end);
  });
  document.addEventListener("htmx:afterRequest", (e) => {
    if (e.detail.successful || chatSent === null || !e.detail.elt?.closest?.("#chat-panel")) return;
    const f = chatField();
    if (f && f.value === "") f.value = chatSent;
    chatSent = null;
  });

  // The mods notice is a status region and loads again after each operation
  // (SPEC 9.3). Swapping in the same content would have a screen reader read
  // it again, so an unchanged answer is dropped. Both sides go through the
  // same parser, so they compare alike.
  document.addEventListener("htmx:beforeSwap", (e) => {
    const target = e.detail.target;
    if (target?.id !== "mods-notice") return;
    const next = document.createElement("template");
    next.innerHTML = e.detail.serverResponse;
    if (next.innerHTML === target.innerHTML) {
      e.detail.shouldSwap = false;
      return;
    }
    // The notice drops its button when the refusal on the page carries the
    // same fix; focus that had the button goes to the refusal's.
    target.dataset.hadFocus = target.contains(document.activeElement) ? "1" : "";
  });
  document.addEventListener("htmx:afterSwap", (e) => {
    const target = e.detail.target;
    if (target?.id !== "mods-notice" || !target.dataset.hadFocus) return;
    delete target.dataset.hadFocus;
    if (!target.contains(document.activeElement)) document.getElementById("act-fix")?.focus();
  });

  // The Overview page's "Read again" posts and the answer swaps the players
  // panel, which drops the button for the reading note. Focus the button had
  // goes to the panel's heading, as on the Server page (DESIGN 8.12). Only
  // the post's answer moves focus: a poll's swap never does.
  document.addEventListener("htmx:beforeSwap", (e) => {
    const target = e.detail.target;
    if (target?.id !== "save-players") return;
    target.dataset.hadFocus = e.detail.requestConfig?.verb === "post" && target.contains(document.activeElement) ? "1" : "";
  });
  document.addEventListener("htmx:afterSwap", (e) => {
    const target = e.detail.target;
    if (target?.id !== "save-players" || !target.dataset.hadFocus) return;
    delete target.dataset.hadFocus;
    if (!target.contains(document.activeElement)) document.getElementById("save-players-heading")?.focus();
  });
})();
