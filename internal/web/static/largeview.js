// The large view on Generate (SPEC 5.6; DESIGN 8.8): the #large-view dialog
// that opens each preview picture in the page, with Previous, Next, the star
// map, zoom and panning, the viewed planet's own settings beside the map, and
// its own territory and amounts boxes. preview.js calls foremanLargeView once
// its form is in, with one object: "state", the mutable state the two share,
// and the named functions of the preview the view uses. It returns the
// functions the preview calls back. Load it before preview.js.
"use strict";

window.foremanLargeView = (shared) => {
  const {
    state, tr, el, words, formEl, dialog, status, drawn, places, ticked, largeMap,
    pictureLink, planetDownload, askFor, nameOf, planets, firstPlanet,
    announce, largeStatus, draw, drop, endPrep, amounts, clearAmounts, sayAmounts,
    placeLabels, placeAll, loadPictures, terrPlanet, terrBox, terrSlot,
  } = shared;

  // The large view: a picture viewer over a scrolling frame (DESIGN 8.8).
  // Zoom is a factor of the fitted size, from 1 up to the larger of 8 and
  // 8 CSS pixels per tile; scrolling keeps the pin inside the picture.
  // Zoom and pan come from viewer.js; it is attached with the dialog below.
  let viewer = null;
  const zoomTo = (next, x, y) => viewer.zoomTo(next, x, y);
  let tiles = 0; // the shown picture's width in tiles
  const frame = () => el("large-frame");

  // The large view's Try again shows while the page's slot holds the failure.
  function largeRetry() {
    const retry = document.getElementById("large-territories-retry");
    const slot = terrSlot();
    if (retry) retry.hidden = !(slot && slot.querySelector("[data-territory-retry]"));
  }

  // The large view shows the same overlay as the picture it opened. Its copy
  // uses the page's stripe pattern, so no id is there twice.
  function largeOverlay(link) {
    const map = document.querySelector("#large-view .map");
    // The overlay is hidden from screen readers, so the dialog carries the
    // page's sentence about it (SPEC 17.15), a line a sighted person does not need.
    const said = document.getElementById("large-territory-counts");
    if (said) said.textContent = "";
    if (!map) return;
    map.querySelectorAll(".territories").forEach((o) => o.remove());
    const overlay = link && link.querySelector(".territories");
    if (!overlay) return;
    const copy = overlay.cloneNode(true);
    copy.querySelectorAll("defs").forEach((d) => d.remove());
    map.insertBefore(copy, map.querySelector(".pin"));
    const counts = document.querySelector("#territory-result .territory-counts");
    if (said && counts) said.textContent = words(counts);
    placeLabels(places.large);
  }

  // The large view's own box (SPEC 5.6): shown while Vulcanus is the planet viewed, and the same
  // choice as the page's, which is the one the form sends, or the hidden field that carries it
  // while another planet is shown. It waits, unticked or not, while Vulcanus is drawn or the
  // page's box is not there to take the choice.
  function syncTerritoryBox(planet) {
    const wrap = el("large-territories-box");
    const largeBox = el("large-territories");
    if (!wrap || !largeBox) return;
    const here = planet === terrPlanet;
    largeBox.checked = new FormData(formEl()).has("territories");
    largeBox.disabled = !(here && pictureLink(terrPlanet) && terrBox());
    largeRetry();
    // A box going away under the focus hands it to the picture, as the settings do.
    const lost = wrap.contains(document.activeElement) && !here;
    wrap.hidden = !here;
    if (lost) frame().focus();
  }

  // Ticking it ticks the page's box and goes the way that box does, so the territories are
  // asked for or dropped, the downloads follow, and the view shows the result when it lands.
  document.addEventListener("change", (e) => {
    if (e.target.id !== "large-territories") return;
    const box = terrBox();
    if (!box) return;
    box.checked = e.target.checked;
    const slot = terrSlot();
    largeStatus(box.checked && slot ? slot.dataset.finding : "");
    box.dispatchEvent(new Event("change", { bubbles: true }));
  });

  // In the large view a count's note or error lies over the picture's top with a close button,
  // so the header keeps one line and nothing moves (DESIGN 8.8). Returns where the message is.
  function toastMessage(at, slot) {
    const toast = el("large-amounts-toast");
    const message = slot.querySelector(".message");
    if (at !== places.large || !toast || !message) return slot;
    el("large-amounts-toast-body").replaceChildren(message);
    toast.hidden = false;
    return toast;
  }

  // The large view's Try again for the territories: while the view is open,
  // focus goes back to its box, as the button goes with the message.
  function focusTerritoryBox() {
    if (!(dialog && dialog.open)) return false;
    document.getElementById("large-territories").focus();
    const slot = terrSlot();
    largeStatus(slot ? slot.dataset.finding : "");
    return true;
  }

  function hideToast() {
    const toast = el("large-amounts-toast");
    if (!toast) return;
    if (toast.contains(document.activeElement)) el(places.large.box).focus();
    toast.hidden = true;
    el("large-amounts-toast-body").replaceChildren();
  }

  // The large view's steps: the star map first when the page has one (SPEC 5.6), then the planets.
  const STAR = ":starmap";
  // One planet's view keeps the star map in a template, out of the page.
  const starLink = () => document.querySelector("#preview a.picture[data-starmap]") || (el("starmap-step") && el("starmap-step").content.querySelector("a.picture"));
  const steps = () => (starLink() ? [STAR, ...planets()] : planets());
  const stepName = (at) => (at === STAR ? words(starLink().closest("figure").querySelector("figcaption")) : nameOf(at));

  // The planet's own Resources and Terrain fields, moved into the large view
  // while it is open and put back where they were when it closes, so there
  // is one copy of each and the form sends, checks and resets them as ever
  // (DESIGN 8.8). The style sheet shows them only where the view is wide
  // enough; elsewhere they wait unseen until the view closes.
  let moved = []; // each field group moved, and the mark where it goes back
  let panelPlanet = "";
  function putBack() {
    moved.forEach(({ node, mark }) => mark.replaceWith(node));
    moved = [];
    panelPlanet = "";
    const panel = el("large-settings");
    if (panel) panel.hidden = true;
  }

  // A tab's fields for one planet: its row's body, or on a world of one
  // planet, the tab's groups. A tab that holds one planet's groups without a
  // row on a world of several gives none, as they may be another planet's.
  function fieldsOf(tab, planet) {
    const fieldset = el("panel-" + tab);
    if (!fieldset) return [];
    const rows = [...fieldset.querySelectorAll(":scope > details[data-planet]")];
    if (!rows.length) return planets().length <= 1 ? [...fieldset.children].filter((n) => n.tagName !== "LEGEND") : [];
    const row = rows.find((d) => d.dataset.planet === planet);
    const body = row && row.querySelector(":scope > .mapgen-body");
    return body ? [body] : [];
  }

  function fillPanel(planet) {
    const panel = el("large-settings");
    // A settings redraw on its way would replace the rows moved; its end fills the view.
    if (!panel || !dialog.open || planet === panelPlanet || state.refreshing > 0) return;
    putBack();
    for (const tab of ["resources", "terrain"]) {
      const part = el("large-" + tab);
      const nodes = fieldsOf(tab, planet);
      part.hidden = nodes.length === 0;
      nodes.forEach((node) => {
        const mark = document.createComment("");
        node.before(mark);
        part.append(node);
        moved.push({ node, mark });
      });
    }
    // Shown for a planet without settings too, so the map and its arrows keep their place.
    panel.hidden = false;
    panelPlanet = planet;
  }

  // Another planet viewed is told to the page, so its settings row can follow.
  function view(planet) {
    const was = state.viewing || firstPlanet();
    state.viewing = planet;
    if (planet !== was) document.dispatchEvent(new CustomEvent("preview:planet", { detail: { planet } }));
  }

  // Measured from the picture itself, as the frame's own size is rounded.
  function maxZoom(zoom) {
    const fit = frame().querySelector(".map").getBoundingClientRect().width / zoom || 1;
    return Math.max(8, (8 * (tiles || fit)) / fit);
  }

  // The arrows are named after the planets they lead to.
  function nameArrows() {
    const list = steps();
    const many = list.length > 1;
    el("large-prev").hidden = !many;
    el("large-next").hidden = !many;
    if (!many) return;
    const at = Math.max(0, list.indexOf(state.starShown ? STAR : state.viewing || firstPlanet()));
    const near = (by) => stepName(list[(at + by + list.length) % list.length]);
    el("large-prev-name").textContent = tr("js.preview.previous", { planet: near(-1) });
    el("large-next-name").textContent = tr("js.preview.next", { planet: near(1) });
  }

  // The star map (SPEC 5.6) is the view's first step, zoomed and panned the
  // same way; it has no planet to count or set, so the style sheet hides
  // those controls while the dialog is marked. Its picture is a copy of the
  // page's, which has no ids to repeat.
  function showStarMap(link) {
    if (state.prep && state.prep.inView) endPrep(tr("js.preview.prepare_canceled"));
    clearAmounts(places.large);
    largeOverlay(null);
    putBack();
    pictured = "";
    // The settings column keeps its place, unseen, so the map and its controls do not move (DESIGN 8.8).
    if (el("large-settings")) el("large-settings").hidden = false;
    state.starShown = true;
    dialog.setAttribute("data-starmap", "");
    tiles = 0;
    const map = largeMap();
    map.querySelectorAll(".starmap").forEach((s) => s.remove());
    const svg = link.querySelector(".starmap").cloneNode(true);
    // Its planets are controls here, which a picture's role would hide (SPEC 17.20).
    svg.setAttribute("role", "group");
    const list = planets();
    svg.querySelectorAll("g[data-location]").forEach((g) => {
      const planet = g.dataset.location;
      if (!list.includes(planet)) return;
      g.dataset.step = planet;
      g.setAttribute("role", "button");
      g.setAttribute("tabindex", "0");
      g.setAttribute("aria-label", nameOf(planet));
    });
    // Each label sits in a layer above every body, apart from its group; a click on it steps
    // the same way, while the group stays the one control a keyboard reaches (DESIGN 8.23).
    svg.querySelectorAll("text[data-label]").forEach((t) => {
      if (list.includes(t.dataset.label)) t.dataset.step = t.dataset.label;
    });
    map.prepend(svg);
    loadPictures(svg);
    el("large-frame").removeAttribute("data-missing");
    el("large-title").textContent = words(link.closest("figure").querySelector("figcaption"));
    const download = link.closest("li").querySelector("a.download");
    el("large-download").setAttribute("href", download.getAttribute("href"));
    el("large-download-name").textContent = words(download);
    el("large-download").hidden = false;
    nameArrows();
  }
  // The header's "Star map" goes there in one click from a planet; it shows
  // only while the preview has a star map (DESIGN 8.8).
  function offerStarMap() {
    const button = el("large-starmap");
    if (button) button.hidden = state.starShown || !starLink();
  }
  // Each picture's zoom and the spot at the frame's middle, kept in memory while
  // the page lives, so going back to a picture finds it as it was left; one not
  // seen yet opens fitted (DESIGN 8.8). A picture of another size (a new
  // preview size) finds every kept view dropped.
  const starKey = "#starmap";
  const views = new Map();
  let pictured = ""; // the planet whose picture the view shows
  const shownKey = () => (state.starShown ? starKey : state.viewing || firstPlanet());
  function middle() {
    const f = frame();
    const box = f.getBoundingClientRect();
    return { x: box.left + f.clientLeft + f.clientWidth / 2, y: box.top + f.clientTop + f.clientHeight / 2 };
  }
  function keepView() {
    if (!dialog.open || frame().hasAttribute("data-missing")) return;
    const r = frame().querySelector(".map").getBoundingClientRect();
    const m = middle();
    views.set(shownKey(), { zoom: viewer.zoom(), tiles, u: (m.x - r.left) / (r.width || 1), v: (m.y - r.top) / (r.height || 1) });
  }
  function restoreView(key) {
    let kept = views.get(key);
    if (kept && kept.tiles !== tiles) {
      views.clear();
      kept = null;
    }
    zoomTo(kept ? kept.zoom : 1);
    if (!kept) return;
    const r = frame().querySelector(".map").getBoundingClientRect();
    const m = middle();
    frame().scrollLeft += r.left + kept.u * r.width - m.x;
    frame().scrollTop += r.top + kept.v * r.height - m.y;
    keepView();
  }

  // The dialog's way to the star map, open or opening; the page's picture
  // opens it and the header's button moves to it, both as one.
  function toStarMap(link) {
    showStarMap(link);
    offerStarMap();
    largeStatus("");
    restoreView(starKey);
  }
  function endStarMap() {
    if (!state.starShown) return;
    state.starShown = false;
    dialog.removeAttribute("data-starmap");
    largeMap().querySelectorAll(".starmap").forEach((s) => s.remove());
  }

  // Shows a planet's picture, or draws it first when it has not been drawn.
  // While the star map is shown, a redraw of the page leaves it there.
  function show(planet) {
    if (state.starShown) return false;
    const link = pictureLink(planet);
    // The view's download being prepared is of the planet shown; another planet ends it.
    if (state.prep && state.prep.inView && state.prep.planet !== planet) endPrep(tr("js.preview.prepare_canceled"));
    // A redraw of the picture shown keeps its view; another picture has its own.
    const same = pictured === planet;
    view(planet);
    nameArrows();
    offerStarMap();
    fillPanel(planet);
    syncTerritoryBox(planet);
    if (!link) {
      // The dialog names the planet at once and shows no other planet's picture meanwhile.
      const name = nameOf(planet);
      el("large-title").textContent = name;
      el("large-frame").dataset.missing = "true";
      el("large-download").hidden = true;
      largeOverlay(null);
      largeStatus(tr("js.preview.drawing", { planet: name }));
      pictured = "";
      draw(true);
      return false;
    }
    // A draw on its way for another planet is dropped, or its reply would
    // replace this picture and its link.
    if (drawn.pending && state.drawing !== "*" && state.drawing !== planet) drop();
    const img = link.querySelector("img");
    const figure = link.closest("figure");
    const name = figure.querySelector("figcaption").textContent.trim();
    tiles = Number(img.getAttribute("width")) || img.naturalWidth;
    el("large-title").textContent = name;
    el("large-frame").removeAttribute("data-missing");
    el("large-img").src = img.src;
    el("large-img").alt = img.alt;
    largeDownload(planet);
    largeOverlay(link);
    el("large-download").hidden = false;
    pictured = planet;
    // A bigger picture may allow more zoom, or a smaller one less.
    if (dialog.open && same) zoomTo(viewer.zoom());
    else if (dialog.open) restoreView(planet);
    amounts();
    return true;
  }

  // The view's download is the page's, asking for the amounts while the
  // view's own box is ticked; they are counted first when none are held.
  function largeDownload(planet) {
    const link = pictureLink(planet);
    if (!link) return;
    const download = planetDownload(planet);
    const href = askFor(download ? download.href : link.href, "amounts", ticked(places.large));
    const q = new URL(href, location.href).searchParams;
    const key = q.has("territories") ? (q.has("amounts") ? "js.preview.download_both" : "js.preview.download_territories") : q.has("amounts") ? "js.preview.download_amounts" : "js.preview.download";
    el("large-download").setAttribute("href", href);
    el("large-download-name").textContent = tr(key, { planet: nameOf(planet) });
  }

  function step(by) {
    const list = steps();
    if (list.length < 2) return;
    const at = Math.max(0, list.indexOf(state.starShown ? STAR : state.viewing || firstPlanet()));
    goTo(list[(at + by + list.length) % list.length]);
  }

  function goTo(to) {
    if (to === STAR) {
      toStarMap(starLink());
      announce(el("large-title").textContent);
      return;
    }
    // Each picture keeps its own zoom; show restores the planet's.
    endStarMap();
    if (!show(to)) return;
    announce(el("large-title").textContent);
  }

  if (dialog) {
    viewer = window.ForemanViewer.attach(frame(), {
      map: () => frame().querySelector(".map"),
      most: maxZoom,
      buttons: { in: el("large-in"), out: el("large-out") },
      say: largeStatus,
      // The labels are placed for the new size now, not a frame later, so no
      // label is ever seen where it meets another at the size shown.
      zoomed: () => {
        placeAll();
        keepView();
      },
    });
    frame().addEventListener("scroll", keepView, { passive: true });
    document.addEventListener("click", (e) => {
      const link = e.target.closest("#preview a.picture");
      // A click with a modifier still opens the picture as the browser would.
      if (!link || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      redrawn = false;
      if (link.hasAttribute("data-starmap")) {
        dialog.showModal();
        toStarMap(link);
        return;
      }
      show(link.dataset.planet);
      largeStatus("");
      dialog.showModal();
      // Before the zoom is set, as the settings narrow the picture's frame.
      fillPanel(link.dataset.planet);
      restoreView(link.dataset.planet);
      amounts();
    });
    el("large-prev").addEventListener("click", () => step(-1));
    el("large-next").addEventListener("click", () => step(1));
    el("large-close").addEventListener("click", () => dialog.close());
    // A planet on the star map steps to it (SPEC 5.6). A pan is no click: the
    // same 6 px the viewer allows a tap. The frame captures the pointer, and a
    // tap on a zoomed map centres its spot before the click comes, so the
    // planet is the one under the pointer when it went down.
    let down = null;
    const stepAt = (at) => {
      const g = at && at.closest && at.closest(".starmap [data-step]");
      return g && frame().contains(g) ? g.dataset.step : null;
    };
    frame().addEventListener("pointerdown", (e) => {
      down = { x: e.clientX, y: e.clientY, planet: stepAt(document.elementFromPoint(e.clientX, e.clientY)) };
    }, true);
    const planetAt = (e) => {
      if (!state.starShown) return null;
      return e.detail && down ? down.planet : stepAt(e.target);
    };
    frame().addEventListener("click", (e) => {
      if (e.detail && down && Math.hypot(e.clientX - down.x, e.clientY - down.y) >= 6) return;
      const planet = planetAt(e);
      if (!planet) return;
      goTo(planet);
      frame().focus();
    });
    frame().addEventListener("keydown", (e) => {
      if (e.key !== "Enter" && e.key !== " ") return;
      const planet = planetAt(e);
      if (!planet) return;
      e.preventDefault();
      goTo(planet);
      frame().focus();
    });
    // The header's button is the star map's step, as Previous from the first
    // planet; it goes as the star map comes, so focus goes to the map.
    el("large-starmap").addEventListener("click", () => {
      if (!starLink()) return;
      goTo(STAR);
      frame().focus();
    });
    // A settings field the view hides as it narrows gives the focus to the map,
    // whether the browser has already dropped it or not.
    new ResizeObserver(() => {
      const panel = el("large-settings");
      if (!dialog.open || !panel || panel.checkVisibility()) return;
      const at = document.activeElement;
      if (panel.contains(at) || at === document.body || at === dialog) frame().focus();
    }).observe(dialog);
    // A picture the server no longer has (kept 15 minutes) is drawn again,
    // once; the frame shows nothing meanwhile rather than a broken image.
    let redrawn = false;
    el("large-img").addEventListener("load", () => { redrawn = false; });
    el("large-img").addEventListener("error", () => {
      if (!dialog.open || el("large-img").getAttribute("src") === "data:,") return;
      el("large-frame").dataset.missing = "true";
      if (redrawn) {
        const message = document.getElementById("preview-failed");
        const text = message ? message.content.querySelector(".message").textContent : "";
        largeStatus(text.replace(/\s+/g, " ").trim());
        return;
      }
      redrawn = true;
      largeStatus(status ? status.dataset.text : "");
      draw(true);
    });

    // The arrows step between planets; a zoomed picture with focus scrolls
    // with them instead. The browser's own zoom keys are left alone, and a
    // settings field keeps every key of its own (Escape still closes).
    const arrows = { ArrowLeft: -1, ArrowRight: 1 };
    // Tab goes round the view's controls and never out of it to the browser:
    // the last one leads back to the first, and Shift+Tab the other way.
    const stops = () => [...dialog.querySelectorAll("a[href],button,input,select,textarea,[tabindex]")]
      .filter((n) => !n.disabled && n.tabIndex >= 0 && n.checkVisibility({ visibilityProperty: true }));
    dialog.addEventListener("keydown", (e) => {
      if (e.key !== "Tab" || e.ctrlKey || e.metaKey || e.altKey) return;
      const all = stops();
      const to = e.shiftKey ? (e.target === all[0] ? all.at(-1) : null) : (e.target === all.at(-1) ? all[0] : null);
      if (!to) return;
      to.focus();
      e.preventDefault();
    });
    dialog.addEventListener("keydown", (e) => {
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      // The settings keep their keys; the amounts list at their foot is not a setting, so the map keeps its keys there.
      if (e.target.closest && e.target.closest("#large-settings") && !e.target.closest("#large-amounts-text")) return;
      const panning = e.target === frame() && viewer.zoom() > 1;
      // Stepping would end a download being prepared here, so the arrows wait (SPEC 17.1).
      if (arrows[e.key] && !panning && state.prep && state.prep.inView) {
        e.preventDefault();
        // Said once per preparation; later presses stay quiet.
        if (!state.prep.waitSaid) largeStatus(tr("js.preview.prepare_planets_wait"));
        state.prep.waitSaid = true;
      }
      else if (arrows[e.key] && !panning) step(arrows[e.key]);
      else if (!viewer.zoomKey(e)) return;
      e.preventDefault();
    });
    // Focus goes back to the picture shown, which is the one that opened it
    // or, after Next, its neighbour.
    // A planet still being drawn when the dialog closes is dropped: its reply
    // would swap the picture that has the focus away.
    el("large-amounts").addEventListener("change", (e) => {
      if (e.target.checked) amounts(places.large);
      else clearAmounts(places.large);
      largeDownload(state.viewing || firstPlanet());
    });
    // Closed, the message stays gone for this picture's count; the next count brings its own.
    el("large-amounts-toast-close").addEventListener("click", hideToast);
    dialog.addEventListener("close", () => {
      // The view's amounts go with it; the page's stay as they are.
      clearAmounts(places.large);
      if (state.prep && state.prep.inView) endPrep(tr("js.preview.prepare_canceled"));
      putBack();
      if (state.starShown) {
        endStarMap();
        // From a template the star map has no picture on the page, so focus goes to the planet's.
        const star = starLink();
        const seen = star && star.isConnected ? star : document.querySelector("#preview a.picture[data-planet]");
        if (seen) seen.focus();
        amounts(places.page);
        if (places.page.unsaid) sayAmounts(places.page, el(places.page.slot));
        return;
      }
      let link = pictureLink(state.viewing);
      if (!link) {
        // The close event comes a moment after the dialog shuts, so a planet
        // picked on the page meanwhile is already being drawn; it is kept.
        if (drawn.pending && !state.pendingInView) return;
        if (drawn.pending) drop();
        link = document.querySelector("#preview a.picture[data-planet]");
        if (link) show(link.dataset.planet);
      }
      if (link) link.focus();
      // Counted only now when the page's picture changed while the view was open;
      // a count that landed meanwhile is said now, once.
      amounts(places.page);
      if (places.page.unsaid) sayAmounts(places.page, el(places.page.slot));
    });
  }

  return { show, fillPanel, putBack, offerStarMap, largeDownload, largeRetry, focusTerritoryBox, toastMessage, hideToast };
};
