// The resource amounts on Generate (SPEC 5.6; DESIGN 8.8), in the large view
// and on the One planet picture, with their labels. preview.js calls
// foremanPreviewAmounts once its form is in, with "state", the mutable state
// shared with the page, "voice", the announcer's own, and the functions of
// the preview it uses; "large" and "waiting" are read when called, as they
// change or come later. It returns what the page and the large view call.
// Load it before preview.js.
"use strict";

window.foremanPreviewAmounts = (shared) => {
  const {
    state, voice, el, words, formEl, dialog, announce, working, inTurn, newest, waiting, large,
    pictureLink, firstPlanet, zipLink, nameDownload, askFor, markCounted, amountsPath, territoryDownloads,
  } = shared;
  // The page's language, for the labels' numbers.
  const lang = document.documentElement.lang || undefined;

  // One planet's resource amounts (SPEC 5.6), in two places, each with its
  // own box, off on load and kept while the page lives: the large view, and
  // the One planet picture on the page. Ticked, the planet shown there is
  // counted once its picture is there, so the picture never waits. A draw or
  // a change of settings clears both places; another planet, unticking or
  // closing the view clears only the place it happens in. Each place speaks
  // only while it is shown: the page is hidden behind the open view, so a
  // page count that lands meanwhile is shown, not said. The server keeps
  // what it counted, so going back is quick.
  let pageAmounts = false; // the page's box, which each new section brings unticked
  const largeMap = () => document.querySelector("#large-view .map");
  const viewOpen = () => Boolean(dialog && dialog.open);
  // Each place's elements, and its count: the request on its way, the planet
  // shown, failed or on its way, and the labels placed on its map. "unsaid" is
  // read only for the page: it is the one place the open view can hide, so its
  // count is said when the view closes.
  const newCount = () => ({ counted: newest(), asked: "", labelled: null, sizes: new Map(), saying: 0, unsaid: false });
  const places = {
    large: {
      box: "large-amounts", bar: "large-amounts-bar", counting: "large-amounts-work", text: "large-counting-text",
      slot: "large-amounts-result", news: "large-amounts-news", status: "large-status", overlays: "#large-view .resources",
      shown: viewOpen,
      // The star map has no planet to count.
      planet: () => (state.starShown ? "" : state.viewing || firstPlanet()),
      map: () => largeMap(),
      ...newCount(),
    },
    page: {
      box: "preview-amounts", bar: "preview-amounts-bar", counting: "preview-amounts-work", text: "preview-counting-text",
      slot: "preview-amounts-result", news: "preview-amounts-news", status: "announcer", overlays: "#preview .resources",
      shown: () => !viewOpen(),
      // The box is there only while one planet is shown.
      planet: () => { const one = document.querySelector("#preview a.picture[data-planet]"); return one ? one.dataset.planet : ""; },
      map: (planet) => { const link = pictureLink(planet); return link && link.querySelector(".map"); },
      ...newCount(),
    },
  };
  const place = () => (viewOpen() ? places.large : places.page);
  const ticked = (at) => { const box = el(at.box); return Boolean(box && box.checked); };

  function counting(at, on) {
    working(at.counting, on);
  }

  // Clears one place; the other keeps its own count, labels and list.
  function clearAmounts(at) {
    const slot = el(at.slot);
    // The Try again button or the list's summary goes with the slot, so focus goes back to the box.
    if (slot && slot.contains(document.activeElement)) el(at.box).focus();
    if (slot) slot.replaceChildren();
    if (at === places.large) {
      large().hideToast();
      const text = el("large-amounts-text");
      if (text && text.contains(document.activeElement)) el(at.box).focus();
      if (text) text.replaceChildren();
    }
    counting(at, false);
    const news = el(at.news);
    if (news) news.textContent = "";
    // Its status line, still about this count, says nothing now.
    const said = el(at.status);
    const bar = el(at.bar);
    const line = el(at.text);
    if (said && bar && line && [bar.dataset.ready, words(line)].includes(said.textContent)) {
      if (at.shown()) clearTimeout(voice.saying);
      said.textContent = "";
    }
    clearTimeout(at.saying);
    at.unsaid = false;
    at.counted.drop();
    at.asked = "";
    document.querySelectorAll(at.overlays).forEach((o) => o.remove());
    if (at.labelled && at.labelled !== largeMap()) resized.unobserve(at.labelled);
    at.labelled = null;
    at.sizes = new Map();
  }

  async function amounts(at = place()) {
    const planet = at.planet();
    const slot = el(at.slot);
    if (!ticked(at) || waiting() || !slot || !planet || !pictureLink(planet)) return;
    // The page does not count behind the open view; the view's close asks again.
    if (!at.shown()) return;
    if (at.asked === planet) return; // shown, failed, or on its way
    clearAmounts(at);
    at.asked = planet;
    const req = at.counted.start();
    counting(at, true);
    // Said once as it starts (SPEC 17.15); the bar beside it is only seen.
    const startSaid = words(el(at.text));
    announce(startSaid);
    // A draw or a step that follows in this moment says it as well (SPEC 17.15).
    voice.alsoSaid = startSaid;
    queueMicrotask(() => { voice.alsoSaid = ""; });
    const body = new URLSearchParams(new FormData(formEl()));
    body.set("planet", planet);
    // It counts no longer and its message says why, so its start sentence, shown
    // or on its way, goes; said late, it would grow the status line and move the
    // stage (SPEC 5.6). News said with it stays, and is said now, before the message.
    const unsayStart = () => {
      const said = el(at.status);
      const without = (text) => text.replace(startSaid, "").replace(/\s+/g, " ").trim();
      if (said && at.shown() && voice.waitingSaid.includes(startSaid)) {
        clearTimeout(voice.saying);
        said.textContent = without(voice.waitingSaid);
        voice.waitingSaid = "";
        voice.owed = "";
      } else if (said && said.textContent.includes(startSaid)) said.textContent = without(said.textContent);
    };
    let html;
    try {
      html = await inTurn(amountsPath, body, req.signal);
    } catch {
      if (req.stale() || req.signal.aborted) return;
      req.done();
      counting(at, false);
      unsayStart();
      const failed = el("resource-failed");
      if (failed) slot.replaceChildren(failed.content.cloneNode(true));
      sayAmounts(at, large().toastMessage(at, slot));
      return;
    }
    if (req.stale()) return;
    req.done();
    counting(at, false);
    const reply = new DOMParser().parseFromString(html, "text/html").getElementById("resource-reply");
    const result = reply && reply.querySelector(".resource-result");
    if (!result) return;
    slot.replaceChildren(...[...result.childNodes].map((node) => document.importNode(node, true)));
    // The server holds this count now, so the planet's download can draw it.
    if (result.hasAttribute("data-kept")) markCounted(planet);
    amountDownloads();
    if (at === places.large) {
      large().largeDownload(planet);
      // Beside the map's settings, the list goes last in their column, out of the header (DESIGN 8.8).
      const panel = el("large-settings");
      const list = slot.querySelector(".resource-text");
      // The note on spots left out belongs to the list, so it goes with it.
      const cut = slot.querySelector(".resources-cut");
      if (list && panel && !panel.hidden && panel.offsetParent) el("large-amounts-text").replaceChildren(...[list, cut].filter(Boolean));
    }
    const overlay = reply.querySelector(".resources");
    const map = at.map(planet);
    if (overlay && map) writeLabels(at, map, map.insertBefore(document.importNode(overlay, true), map.querySelector(".pin")));
    // An error or a count of no patches is said by its message, not "ready".
    if (slot.querySelector(".message")) unsayStart();
    sayAmounts(at, large().toastMessage(at, slot));
  }

  // While the page's box is ticked, every download asks for the amounts, and
  // a planet with none held yet is counted when it is clicked (SPEC 5.6).
  function amountDownloads() {
    const on = Boolean(el("preview-amounts") && pageAmounts);
    const zip = zipLink();
    // The star map has no amounts to ask for.
    document.querySelectorAll("#preview li a.download:not([data-starmap])").forEach((a) => {
      a.setAttribute("href", askFor(a.href, "amounts", on));
      nameDownload(a);
    });
    if (!zip) return;
    zip.setAttribute("href", askFor(zip.href, "amounts", on));
    (zip.querySelector("[data-label]") || zip).textContent = on ? zip.dataset.amounts : zip.dataset.plain;
  }

  // A new section brings the page's amounts box unticked; it shows the choice made.
  function keepPageAmounts() {
    const box = el("preview-amounts");
    if (box) box.checked = pageAmounts;
    amountDownloads();
    territoryDownloads();
  }

  // The page's box ticked or unticked.
  function pageTicked(on) {
    pageAmounts = on;
    if (pageAmounts) amounts(places.page);
    else clearAmounts(places.page);
    amountDownloads();
  }

  // The status line says the amounts are ready. A failure is shown beside the
  // box, so it is said unseen: the sentence only, not Try again's label. A
  // place hidden behind the open view shows it and says it once it is seen.
  function sayAmounts(at, slot) {
    at.unsaid = !at.shown();
    if (at.unsaid) return;
    const why = slot.querySelector(".message p");
    const news = el(at.news);
    if (!why) {
      const bar = el(at.bar);
      if (bar) announce(bar.dataset.ready);
      return;
    }
    if (!news) return;
    news.textContent = "";
    clearTimeout(at.saying);
    at.saying = setTimeout(() => { news.textContent = words(why); }, 50);
  }

  // Each label is the amount, short in the page's language ("1.2M"), a
  // well field's yield as a percentage, or a fluid spot's tiles as the server
  // words them; measured once, as its size is fixed.
  function writeLabels(at, map, overlay) {
    const amount = new Intl.NumberFormat(lang, { notation: "compact", maximumFractionDigits: 1 });
    const yieldOf = new Intl.NumberFormat(lang, { style: "percent", maximumFractionDigits: 0 });
    const labels = [...overlay.querySelectorAll(".resources__label")];
    labels.forEach((l) => {
      l.textContent = l.dataset.kind === "tiles" ? l.dataset.text : (l.dataset.kind === "yield" ? yieldOf : amount).format(Number(l.dataset.amount));
    });
    at.sizes = new Map(labels.map((l) => [l, [l.offsetWidth, l.offsetHeight]]));
    at.labelled = map;
    resized.observe(map);
    placeLabels(at);
  }

  // Labels never overlap: in the server's order, largest patch first, each is
  // shown only where it meets no label already placed, no demolisher label
  // and not the pin, which are always kept. Zooming in makes room for more.
  // The boxes are kept in a grid of cells, so each label checks only its own.
  const cell = 64;
  const gap = 2;
  function placeLabels(at) {
    const map = at.labelled;
    if (!map || !map.isConnected || !at.sizes.size) return;
    const w = map.clientWidth;
    const h = map.clientHeight;
    const origin = map.getBoundingClientRect();
    const grid = new Map();
    const cells = (b, each) => {
      for (let cx = Math.floor(b.x0 / cell); cx <= Math.floor(b.x1 / cell); cx++) {
        for (let cy = Math.floor(b.y0 / cell); cy <= Math.floor(b.y1 / cell); cy++) {
          if (each(cx + "," + cy)) return true;
        }
      }
      return false;
    };
    const meets = (b) => cells(b, (k) => (grid.get(k) || []).some((o) => b.x0 < o.x1 && o.x0 < b.x1 && b.y0 < o.y1 && o.y0 < b.y1));
    const take = (b) => cells(b, (k) => { if (!grid.has(k)) grid.set(k, []); grid.get(k).push(b); });
    map.querySelectorAll(".territories__label, .pin").forEach((kept) => {
      const r = kept.getBoundingClientRect();
      take({ x0: r.left - origin.left - gap, y0: r.top - origin.top - gap, x1: r.right - origin.left + gap, y1: r.bottom - origin.top + gap });
    });
    for (const [label, [lw, lh]] of at.sizes) {
      // Pulled in by as much of its size as its spot is across the map, as the style sheet does, so it stays inside.
      const u = Number(label.style.getPropertyValue("--x")) / 100;
      const v = Number(label.style.getPropertyValue("--y")) / 100;
      const x0 = Math.min(Math.max(0, u * (w - lw)), Math.max(0, w - lw));
      const y0 = Math.min(Math.max(0, v * (h - lh)), Math.max(0, h - lh));
      const b = { x0: x0 - gap, y0: y0 - gap, x1: x0 + lw + gap, y1: y0 + lh + gap };
      const free = !meets(b);
      label.hidden = !free;
      if (free) take(b);
    }
  }
  const placeAll = () => Object.values(places).forEach(placeLabels);

  document.addEventListener("click", (e) => {
    if (!e.target.closest("[data-resource-retry]")) return;
    const at = e.target.closest("#large-view") ? places.large : places.page;
    // The button goes with the message, so focus goes back to the box.
    const box = el(at.box);
    if (box) box.focus();
    clearAmounts(at);
    amounts(at);
  });

  // After each zoom and resize, once a frame: the map's own size changes with both.
  let placing = 0;
  const resized = new ResizeObserver(() => {
    if (placing) return;
    placing = requestAnimationFrame(() => { placing = 0; placeAll(); });
  });
  if (largeMap()) resized.observe(largeMap());

  return {
    places, ticked, largeMap, amounts, clearAmounts, sayAmounts, placeLabels, placeAll,
    keepPageAmounts, pageTicked,
  };
};
