// The map preview on Generate (SPEC 5.6; DESIGN 8.8). It draws on page load
// and about 0.8 s after the last change to the map's settings, for the planet
// whose settings are open, or for every planet once "All planets" or Preview
// map is chosen; the newest request wins and older ones are dropped.
// It never moves focus. The large view (largeview.js) opens each picture in
// the page, with Previous, Next, zoom and panning; without script the picture
// link opens the file. Another planet viewed is told as a "preview:planet" event.
// Vulcanus's demolisher territories, when their box is ticked, are asked
// for after its picture arrives and drawn over it and in the large view.
// On a wide screen the large view holds the viewed planet's own Resources and
// Terrain fields beside the map, so a change there redraws it in place.
// While a "Show resource amounts" box is ticked, the large view's or the One
// planet picture's, the amounts of the planet shown in that place are asked
// for once the picture is there, and its patches labelled (previewamounts.js).
// A download that asks for amounts or territories is prepared first
// (previewprep.js), and one planet can be drawn from a real game
// (previewchart.js); both load before this file.
// It starts once the form is in (generateshared.js).
window.foremanGenerate.whenForm(() => {
  const { setBusy, isBusy, isRefresh } = window.foremanGenerate;
  const tr = window.foremanText;
  const formEl = () => document.getElementById("generate-form");
  const button = () => document.getElementById("preview-button");
  if (!formEl() || !button()) return;
  const path = button().getAttribute("formaction");
  const pause = 800;
  const el = (id) => document.getElementById(id);

  // One kind of request on its way at a time, the newest winning: a start
  // or a drop aborts the one on its way, and its reply, come late, is
  // ignored (stale). Each draw, territory read, count and chart has its own.
  function newest() {
    let n = 0;
    let ctrl = null;
    const tracker = {
      // Whether a request is on its way.
      get pending() { return ctrl !== null; },
      drop() {
        n++;
        if (ctrl) ctrl.abort();
        ctrl = null;
      },
      start() {
        tracker.drop();
        const mine = n;
        const own = new AbortController();
        ctrl = own;
        return {
          signal: own.signal,
          stale: () => mine !== n,
          // The reply is in; the tracker is free again.
          done: () => { if (mine === n) ctrl = null; },
        };
      },
    };
    return tracker;
  }

  let timer = 0;
  // A settings change waits out the pause before its draw; the picture shown meanwhile is of older settings.
  let waiting = false;
  const drawn = newest(); // the draw on its way
  const open = document.getElementById("open-planet");
  // What the page and the large view (largeview.js) both read and change.
  const state = {
    pendingInView: false, // whether the draw on its way was asked for by the large view
    drawing: "", // the planet the draw on its way is for, or "*" for every planet
    refreshing: 0, // htmx redraws of the settings still on their way
    // The planet shown, blank for the first; the settings may say which planet is open.
    viewing: open && open.value ? open.value : "",
    prep: null, // the download being prepared
    starShown: false, // the large view shows the star map
  };
  // Whether every planet is shown, small, rather than the viewed one, large.
  let showAll = false;

  const dialog = document.getElementById("large-view");
  const status = document.getElementById("preview-status");

  // A star map planet's picture is shown only once it has loaded, so a slow or
  // failed one leaves the plain circle, never the browser's broken picture; a
  // failure is asked again 1, 2 and 4 s later, then left (DESIGN 8.23). Each
  // copy loads on its own: the large view's clone, a fresh preview.
  const pictureTries = new WeakSet();
  function loadPictures(root) {
    root.querySelectorAll(".starmap image[data-href]:not([data-loaded])").forEach((img) => {
      if (pictureTries.has(img)) return;
      pictureTries.add(img);
      const url = img.dataset.href;
      let failures = 0;
      img.addEventListener("load", () => img.setAttribute("data-loaded", ""));
      img.addEventListener("error", () => {
        failures += 1;
        if (failures > 3) return;
        setTimeout(() => {
          img.removeAttribute("href");
          img.setAttribute("href", url);
        }, 1000 * 2 ** (failures - 1));
      });
      img.setAttribute("href", url);
    });
  }
  loadPictures(document);
  document.body.addEventListener("htmx:afterSettle", () => loadPictures(document));

  // What the announcer is saying, shared with the amounts and the downloads.
  const voice = {
    // Only the newest words are said: a later announcement or status text
    // cancels one still waiting, so older news never overwrites newer.
    saying: 0,
    // News a count's start owes the newer words said in the same moment: a
    // planet's name or "Map preview ready." must not hide that a count began.
    alsoSaid: "",
    // News owed until it is said: a download's end that newer words would hide.
    owed: "",
    // The words announce() is about to say, so a count that ends first can withdraw them.
    waitingSaid: "",
  };
  // Unseen news repeats words already shown elsewhere in the open view, so its
  // length cannot move the stage below the status line (SPEC 5.6).
  function announce(said, unseen) {
    if (voice.alsoSaid) said += (/[.…!?]$/.test(said) ? " " : ". ") + voice.alsoSaid;
    if (voice.owed && !said.includes(voice.owed)) said += (/[.…!?]$/.test(said) ? " " : ". ") + voice.owed;
    // Outside an open modal dialog the page is inert, so the dialog says it itself.
    const target = dialog && dialog.open ? document.getElementById(unseen ? "large-prep-news" : "large-status") : document.getElementById("announcer");
    clearTimeout(voice.saying);
    if (!target) return;
    target.textContent = "";
    voice.waitingSaid = said;
    voice.saying = setTimeout(() => { target.textContent = said; voice.owed = ""; voice.waitingSaid = ""; }, 50);
  }
  function largeStatus(text) {
    clearTimeout(voice.saying);
    // Owed news is said with it, as this line replaces what was waiting.
    document.getElementById("large-status").textContent = voice.owed && !text.includes(voice.owed) ? `${text} ${voice.owed}` : text;
    voice.owed = "";
  }

  // A working bar's spot under its box or on its held line: idle, it keeps its room unseen (DESIGN 8.8).
  function working(id, on) {
    const spot = document.getElementById(id);
    if (spot) spot.toggleAttribute("data-idle", !on);
  }

  function setStatus(on) {
    // The working bar shows while any redraw runs, on the page and in the large view.
    working("preview-status", on);
    working("large-drawing-wait", on);
    // A redraw makes "Map preview ready." stale, so the large view's status line drops it, said or waiting.
    const ready = tr("js.generate.preview_ready");
    const said = document.getElementById("large-status");
    if (on && said && said.textContent.startsWith(ready)) said.textContent = "";
    if (on && voice.waitingSaid.startsWith(ready)) {
      clearTimeout(voice.saying);
      voice.waitingSaid = "";
    }
    const slot = document.getElementById("preview");
    if (slot) slot.setAttribute("aria-busy", on ? "true" : "false");
    // The large view fades its picture the same way while the next one is drawn.
    const big = document.getElementById("large-frame");
    if (big) big.setAttribute("aria-busy", on && dialog && dialog.open ? "true" : "false");
  }

  function drop() {
    clearTimeout(timer);
    drawn.drop();
    // The pause's draw is dropped with it; soon() sets this again after its own drop().
    waiting = false;
    setStatus(false);
    endPrep(tr("js.preview.prepare_canceled"));
    dropTerritories();
    endChart();
    clearAmounts(places.page);
    clearAmounts(places.large);
  }

  // Vulcanus's demolisher territories (SPEC 5.6; DESIGN 8.8) are asked for
  // once its picture has arrived, so the picture never waits. The newest
  // request wins; a new draw, a change of settings or another planet viewed
  // drops the one on its way.
  const terrPath = path + "/territories";
  const terrAsked = newest();

  // The server runs one preview game at a time and refuses one that waits too
  // long (14.3), so the page sends its counts and territory reads one after
  // another: the page's and the large view's counts and a download's steps
  // each wait for the run on its way, whichever planet it is for. A second
  // ask for a planet just counted is answered from what the server holds.
  let turn = Promise.resolve();
  function inTurn(to, body, signal) {
    const run = turn.then(async () => {
      if (signal.aborted) throw new Error("dropped");
      const res = await fetch(to, { method: "POST", body, signal, headers: { "HX-Request": "true" }, credentials: "same-origin" });
      if (!res.ok || res.redirected) throw new Error(String(res.status));
      return res.text();
    });
    turn = run.catch(() => {});
    return run;
  }
  const terrPlanet = "vulcanus";
  const terrBox = () => document.getElementById("preview-territories");
  const terrSlot = () => document.getElementById("territory-result");

  function dropTerritories() {
    terrAsked.drop();
    terrWorking(false);
  }

  // The territories' working bar, under the box on the page and in the large view.
  function terrWorking(on) {
    working("preview-territories-work", on);
    working("large-territories-work", on);
  }

  // While the box is ticked the downloads ask for the territories, held yet
  // or not: a download never leaves out what the box asks for (SPEC 5.6).
  function territoryDownloads() {
    const on = new FormData(formEl()).has("territories");
    const one = planetDownload(terrPlanet);
    const zip = zipLink();
    for (const a of [one, zip]) {
      if (!a) continue;
      const url = new URL(a.href);
      if (on && (a === one || zipPlanets(a).includes(terrPlanet))) url.searchParams.set("territories", "1");
      else url.searchParams.delete("territories");
      a.setAttribute("href", url.pathname + url.search);
    }
    if (one) nameDownload(one);
    // Only a picture already there is refreshed: show() on a missing one would draw again.
    if (pictureLink(terrPlanet) && dialog && dialog.open && (state.viewing || firstPlanet()) === terrPlanet) large.show(terrPlanet);
  }

  // A download says what it draws in, as its link asks for it.
  function nameDownload(a) {
    const q = new URL(a.href).searchParams;
    const terr = q.has("territories");
    const amt = q.has("amounts");
    const text = terr && amt ? a.dataset.both : terr ? a.dataset.territories : amt ? a.dataset.amounts : a.dataset.plain;
    // A link that holds its box for its longest words keeps them in their own span.
    if (text) (a.querySelector("[data-label]") || a).textContent = text;
  }
  function askFor(href, name, on) {
    const url = new URL(href, location.href);
    if (on) url.searchParams.set(name, "1");
    else url.searchParams.delete(name);
    return url.pathname + url.search;
  }

  // What the server holds, as it marked it on the section and as counts made since add to it.
  const zipLink = () => document.querySelector('#preview a.download[href*="/all.zip"]');
  const listOf = (text) => (text || "").split(" ").filter(Boolean);
  const zipPlanets = (zip) => listOf(zip.dataset.planets);
  const counted = () => { const slot = el("preview"); return slot ? listOf(slot.dataset.countedPlanets) : []; };
  const heldAmounts = (planet) => counted().includes(planet);
  function markCounted(planet) {
    const slot = el("preview");
    if (slot && !heldAmounts(planet)) slot.dataset.countedPlanets = [...counted(), planet].join(" ");
  }
  function markTerritories() {
    const zip = zipLink();
    if (zip) zip.toggleAttribute("data-territories-held", true);
  }
  function heldTerritories() {
    const zip = zipLink();
    const link = pictureLink(terrPlanet);
    return Boolean((zip && zip.hasAttribute("data-territories-held")) || (link && link.querySelector(".territories")));
  }

  function clearTerritories() {
    dropTerritories();
    const link = pictureLink(terrPlanet);
    if (link) link.querySelectorAll(".territories").forEach((o) => o.remove());
    const slot = terrSlot();
    if (slot) slot.replaceChildren();
    large.largeRetry();
    territoryDownloads();
  }

  function showTerritoryResult(slot, from) {
    slot.replaceChildren(...[...from.childNodes].map((n) => document.importNode(n, true)));
  }

  async function territories(say) {
    dropTerritories();
    const box = terrBox();
    const link = pictureLink(terrPlanet);
    const slot = terrSlot();
    if (!box || !box.checked || !link || !slot) return;
    // The server already showed the ones it holds for these settings.
    if (link.querySelector(".territories")) return;
    const req = terrAsked.start();
    // The working bar under the box says it is finding them; the slot under the picture waits empty.
    slot.replaceChildren();
    terrWorking(true);
    large.largeRetry();
    // The bar is hidden from screen readers, so the start is said.
    if (say) announce(slot.dataset.finding);
    const body = new URLSearchParams(new FormData(formEl()));
    let html;
    try {
      html = await inTurn(terrPath, body, req.signal);
    } catch {
      if (req.stale() || req.signal.aborted) return;
      req.done();
      terrWorking(false);
      const failed = document.getElementById("territory-failed");
      if (failed) showTerritoryResult(slot, failed.content);
      large.largeRetry();
      // The sentence only, not the Try again button's label.
      const why = slot.querySelector(".message p");
      if (say && why) announce(words(why));
      return;
    }
    if (req.stale()) return;
    req.done();
    terrWorking(false);
    const reply = new DOMParser().parseFromString(html, "text/html").getElementById("territory-reply");
    const result = reply && reply.querySelector(".territory-result");
    if (!result) return;
    const overlay = reply.querySelector(".territories");
    if (overlay) link.querySelector(".map").insertBefore(document.importNode(overlay, true), link.querySelector(".pin"));
    placeLabels(places.page);
    showTerritoryResult(slot, result);
    if (overlay) markTerritories();
    territoryDownloads();
    if (say) announce(words(slot));
  }

  document.addEventListener("click", (e) => {
    if (!e.target.closest("[data-territory-retry]")) return;
    // The button goes with the message, so focus goes back to the box, the view's while it is open.
    if (!large.focusTerritoryBox()) {
      const box = terrBox();
      if (box) box.focus();
    }
    territories(true);
  });

  // A draw after a settings change (change true) made in the large view
  // shows a drawing line there, as the page does, not read out, and says
  // when the new map is ready.
  async function draw(say, change) {
    if (state.refreshing > 0) return; // the redraw's end asks again, with the settings it brings
    drop();
    dropAsked();
    waiting = false;
    // Sent as htmx sends a form, URL-encoded.
    const body = new URLSearchParams(new FormData(formEl()));
    body.set("auto", "1");
    body.set("preview_view", showAll ? "all" : "one");
    if (state.viewing && !showAll) body.set("planet", state.viewing);
    const seed = formEl().querySelector("#generate-seed");
    const seedSent = seed ? seed.value : "";
    const req = drawn.start();
    state.pendingInView = Boolean(dialog && dialog.open);
    state.drawing = showAll ? "*" : state.viewing || firstPlanet();
    setStatus(true);
    let html;
    try {
      const res = await fetch(path, { method: "POST", body, signal: req.signal, headers: { "HX-Request": "true" }, credentials: "same-origin" });
      if (!res.ok || res.redirected) throw new Error(String(res.status));
      html = await res.text();
    } catch {
      if (req.stale() || req.signal.aborted) return;
      setStatus(false);
      req.done();
      failed(say);
      return;
    }
    if (req.stale()) return;
    req.done();
    setStatus(false);
    const fresh = new DOMParser().parseFromString(html, "text/html").getElementById("preview");
    if (!fresh) return;
    // A tick or untick made while the picture was drawn is newer than the reply.
    const before = terrBox();
    const ticked = before ? before.checked : null;
    // The section and its links go, so a download being prepared from them ends.
    endPrep(tr("js.preview.prepare_canceled"));
    swap(fresh);
    keepPageAmounts();
    territoryDownloads();
    large.offerStarMap();
    const after = terrBox();
    if (ticked !== null && after && after.checked !== ticked) {
      after.checked = ticked;
      if (!ticked) clearTerritories();
    }
    // The seed used is kept, so the world made is the one previewed (SPEC 5.6).
    // It is the page's own choice, not the person's, so leaving does not warn about it.
    // A box with focus is left alone, as writing moves the caret and typing would be appended; it is filled when focus leaves.
    if (seed && seed.value === seedSent && seedSent.trim() === "" && fresh.dataset.seed) {
      if (document.activeElement === seed) seedToFill = fresh.dataset.seed;
      else fillSeed(seed, fresh.dataset.seed);
    }
    const filled = formEl().querySelector("#filled-seed");
    if (filled && fresh.dataset.filledSeed) filled.value = fresh.dataset.filledSeed;
    markInvalid(fresh);
    territories(false);
    amounts();
    const error = fresh.querySelector(".message");
    // Problems are said, but focus stays where it is (DESIGN 8.8).
    if (fresh.dataset.preview === "invalid") {
      if (say && error) announce(words(error));
      return;
    }
    if (dialog && dialog.open) {
      // Only a reply with the viewed planet's picture is shown; anything else
      // is said and ends here, so a failing preview is never asked for again.
      const planet = state.viewing || firstPlanet();
      if (!error && pictureLink(planet)) {
        large.show(planet);
        announce(change ? tr("js.generate.preview_ready") : el("large-title").textContent);
      } else if (error) announce(words(error));
      return;
    }
    if (say) announce(error ? words(error) : tr("js.generate.preview_ready"));
  }

  // The newest previewed seed, for a seed box that had focus when it came.
  let seedToFill = "";
  function fillSeed(seed, value) {
    seed.value = value;
    seed.defaultValue = value;
  }
  document.addEventListener("input", (e) => { if (e.target.id === "generate-seed") seedToFill = ""; });
  document.addEventListener("focusout", (e) => {
    const seed = e.target;
    const value = seedToFill;
    if (seed.id !== "generate-seed") return;
    seedToFill = "";
    if (value && seed.value.trim() === "") fillSeed(seed, value);
  });

  const words = (node) => node.textContent.replace(/\s+/g, " ").trim();
  const pictureLink = (planet) => document.querySelector(`#preview a.picture[data-planet="${CSS.escape(planet)}"]`);
  // The planet's own download link on the page, under its picture.
  const planetDownload = (planet) => { const link = pictureLink(planet); return link && link.closest("li").querySelector("a.download"); };

  // The fields an automatic preview found problems in are marked, until a
  // later reply has none; a mark the server put there is left alone.
  let marked = [];
  function markInvalid(fresh) {
    marked.forEach((f) => f.removeAttribute("aria-invalid"));
    marked = [];
    if (fresh.dataset.preview !== "invalid") return;
    fresh.querySelectorAll("a[href^='#']").forEach((a) => {
      const field = document.getElementById(a.getAttribute("href").slice(1));
      if (!field || field.getAttribute("aria-invalid") === "true") return;
      field.setAttribute("aria-invalid", "true");
      marked.push(field);
    });
  }

  // How to find the focused control again in the new section: by its id,
  // or, for a picture or download link, by the planet it belongs to.
  function focusKey(node) {
    if (node.id) return "#" + CSS.escape(node.id);
    if (!node.matches("a")) return "";
    const pic = node.closest("li") && node.closest("li").querySelector("a.picture");
    if (!pic) return node.matches("a.download") ? "#preview p a.download" : "";
    if (pic.hasAttribute("data-starmap")) return node.matches("a.picture") ? "#preview a.picture[data-starmap]" : "#preview a.download[data-starmap]";
    const planet = `a.picture[data-planet="${CSS.escape(pic.dataset.planet)}"]`;
    return node.matches("a.picture") ? "#preview " + planet : `#preview li:has(${planet}) a.download`;
  }

  // Preview size and the redraw's line sit above the boxes and the picture when one is
  // drawn, each in its slot in the section, and otherwise after the section, where the page
  // puts them (DESIGN 8.6, 8.8). Each is one node moved, never redrawn, so a drag and its
  // value survive each reply, and a redraw's line is where it was when the reply lands.
  const inSlots = [["preview-size-field", "preview-size-slot"], ["preview-status", "preview-status-slot"]];
  // Each goes in right after the section, so the last one placed comes first: the page's order, the line then the field.
  function placeSize(section) {
    if (!section) return;
    for (const [id, slotId] of inSlots) {
      const field = document.getElementById(id);
      if (!field) continue;
      const slot = section.querySelector("#" + slotId);
      const parent = slot || section.parentNode;
      const before = slot ? null : section.nextSibling;
      if (field.parentNode === parent && (slot || field.previousSibling === section)) continue;
      const had = field.contains(document.activeElement) ? document.activeElement : null;
      if (parent.moveBefore) parent.moveBefore(field, before);
      else parent.insertBefore(field, before);
      if (had && document.activeElement !== had) had.focus({ preventScroll: true });
    }
  }
  placeSize(document.getElementById("preview"));
  // Preview map's own htmx swap replaces the section whole, so they step out first and back after.
  document.addEventListener("htmx:beforeSwap", (e) => {
    const section = document.getElementById("preview");
    if (!section || e.detail.target !== section) return;
    for (const [id] of inSlots) {
      const field = document.getElementById(id);
      if (field && section.contains(field)) section.after(field);
    }
  });
  document.addEventListener("htmx:afterSettle", () => placeSize(document.getElementById("preview")));

  // Puts the new section in place; a control that had focus there keeps it.
  function swap(fresh) {
    const slot = document.getElementById("preview");
    if (!slot) return;
    const key = slot.contains(document.activeElement) ? focusKey(document.activeElement) : "";
    const node = document.importNode(fresh, true);
    // In beside the old one first, so Preview size moves between two live places and keeps its focus.
    slot.after(node);
    loadPictures(node);
    placeSize(node);
    slot.remove();
    if (key) {
      const again = document.querySelector(key);
      if (again) again.focus({ preventScroll: true });
    }
  }

  // A failed request swaps nothing, so the page's own sentence is shown, and said.
  function failed(say) {
    const slot = document.getElementById("preview");
    const message = document.getElementById("preview-failed");
    if (!slot || !message) return;
    slot.replaceChildren(message.content.cloneNode(true));
    if (say) announce(words(slot.querySelector(".message")));
  }

  // A Preview map still running is older than this change or draw, so it goes
  // too: its reply would otherwise put in its own pictures and seed over the newer one's.
  function dropAsked() {
    if (isBusy(button())) htmx.trigger(button(), "htmx:abort");
  }

  function soon() {
    drop();
    waiting = true;
    dropAsked();
    timer = setTimeout(() => draw(true, true), pause);
  }

  // Which changes redraw: anything in the form that changes the map. The
  // name, the tabs, the download box and the preview's own controls do not;
  // version and Space Age redraw the settings first, and that redraw asks.
  // The settings shown in the large view count as where they came from.
  function counts(t) {
    if (!t.closest || !t.closest("#generate-form")) return false;
    if (t.closest("#preview, .version-fields, .tabset") && !t.closest("#preview-size-field")) return false;
    if (t.closest("#large-view") && !t.closest("#large-settings")) return false;
    return !["generate-name", "generate-download"].includes(t.id);
  }
  document.addEventListener("input", (e) => { if (counts(e.target)) soon(); });
  document.addEventListener("change", (e) => {
    if (e.target.id === "preview-amounts") {
      pageTicked(e.target.checked);
      return;
    }
    if (e.target.id === "preview-territories") {
      if (e.target.checked) territories(true);
      else clearTerritories();
      territoryDownloads();
      return;
    }
    if (e.target.name === "preview_view") {
      showAll = e.target.value === "all";
      draw(true);
      return;
    }
    if (counts(e.target)) soon();
  });

  // Opening a planet's settings shows that planet; with every planet shown,
  // it is the one "One planet" will show (DESIGN 8.8).
  document.addEventListener("settings:planet", (e) => {
    const planet = e.detail.planet;
    if (planet === (state.viewing || firstPlanet())) return;
    state.viewing = planet;
    if (showAll) return;
    e.preventDefault();
    draw(true);
  });

  // Redrawn settings may have other planets (Space Age, the game line), so the
  // planet viewed is the one they hold open, or the first when they lost it.
  function followSettings() {
    const held = document.getElementById("open-planet");
    const rows = [...document.querySelectorAll("#map-settings [data-planet]")].map((d) => d.dataset.planet);
    if (held && held.value) state.viewing = held.value;
    else if (rows.length && !rows.includes(state.viewing)) state.viewing = "";
    known = [];
  }

  document.body.addEventListener("htmx:beforeRequest", (e) => {
    if (isRefresh(e)) {
      state.refreshing++;
      drop();
      // The redraw replaces the settings' rows, so the fields go home first. This
      // covers only a redraw started while the view is open; one already on its
      // way when the view opens keeps fillPanel waiting until it lands.
      large.putBack();
    }
    // Preview map asks for every planet; later automatic draws keep showing
    // them all, and a newer one cancels it.
    if (e.detail.elt === button()) {
      drop();
      showAll = true;
    }
  });
  // Preview map's pictures are in place; the territories come after them.
  document.body.addEventListener("htmx:afterSwap", (e) => {
    if (e.target.id !== "preview") return;
    // The section and its links are new, so a download being prepared from the old ones ends.
    endPrep(tr("js.preview.prepare_canceled"));
    const all = el("preview-view-all");
    if (all) showAll = all.checked;
    keepPageAmounts();
    territoryDownloads();
    territories(false);
    amounts();
    // As a draw's reply does: the open view shows the new picture, never the old section's.
    const planet = state.viewing || firstPlanet();
    if (dialog && dialog.open && !document.querySelector("#preview .message") && pictureLink(planet)) large.show(planet);
  });
  document.body.addEventListener("htmx:afterRequest", (e) => {
    if (!isRefresh(e)) return;
    state.refreshing = Math.max(0, state.refreshing - 1);
    if (state.refreshing === 0) followSettings();
    if (state.refreshing === 0 && dialog && dialog.open) large.fillPanel(state.viewing || firstPlanet());
    // A redraw that ends while Preview map runs leaves that preview to finish.
    if (state.refreshing === 0 && !isBusy(button())) soon();
  });

  // The list from the last section that had one: a section holding only an
  // error has none, and Previous and Next must still move then.
  let known = [];
  function planets() {
    const pick = el("preview-planets");
    const found = pick ? [...pick.options].map((o) => o.value) : [...document.querySelectorAll("#preview a.picture[data-planet]")].map((a) => a.dataset.planet);
    if (found.length) known = found;
    return known;
  }
  const firstPlanet = () => planets()[0] || "";

  function nameOf(planet) {
    const pick = el("preview-planets");
    const option = pick && [...pick.options].find((o) => o.value === planet);
    if (option) return option.text;
    const link = pictureLink(planet);
    const caption = link && link.closest("figure").querySelector("figcaption");
    return caption ? caption.textContent.trim() : planet;
  }

  // The amounts, the downloads' preparation and the real-game picture, each
  // with what it shares with the page.
  const amountsPath = path + "/resources";
  const {
    places, ticked, largeMap, amounts, clearAmounts, sayAmounts, placeLabels, placeAll,
    keepPageAmounts, pageTicked,
  } = window.foremanPreviewAmounts({
    state, voice, el, words, formEl, dialog, announce, working, inTurn, newest,
    waiting: () => waiting, large: () => large,
    pictureLink, firstPlanet, zipLink, nameDownload, askFor, markCounted, amountsPath,
  });
  // A count asked for now would be of the form's settings, newer than the
  // pictures shown, so a preparation waits until they are drawn.
  const redrawing = () => Boolean(drawn.pending || waiting || state.refreshing > 0 || isBusy(button()));
  const { endPrep } = window.foremanPreviewPrep({
    state, voice, tr, el, words, formEl, dialog, announce, inTurn, turn: () => turn, redrawing,
    zipLink, zipPlanets, pictureLink, nameOf, terrPlanet, terrPath, amountsPath,
    heldTerritories, markTerritories, territories, heldAmounts, markCounted,
  });
  const { endChart } = window.foremanPreviewChart({ el, formEl, setBusy, newest, inTurn, announce, words });

  // The large view, with what it shares with the page; it calls back through these names.
  const large = window.foremanLargeView({
    state, tr, el, words, formEl, dialog, status, drawn, places, ticked, largeMap,
    pictureLink, planetDownload, askFor, nameOf, planets, firstPlanet,
    announce, largeStatus, draw, drop, endPrep, amounts, clearAmounts, sayAmounts,
    placeLabels, placeAll, loadPictures, terrPlanet, terrBox, terrSlot,
  });

  // A page restored from the back-forward cache draws from its fields again.
  window.addEventListener("pageshow", (e) => { if (e.persisted) draw(false); });

  draw(false);
});
