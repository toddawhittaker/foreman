// The factory map page (SPEC 5.16): a zoomable, pannable picture of one
// surface with a layer per category of building, and a poll of the page's
// state region while a drawing runs. Zoom and pan come from viewer.js.
"use strict";

(() => {
  const pollMs = 3000;
  function viewer(region) {
    const figure = region.querySelector(".factorymap__view");
    if (!figure) return;
    region.setAttribute("data-viewer", "");
    const frame = figure.querySelector(".factorymap__frame");
    const map = figure.querySelector(".factorymap__map");
    const status = figure.querySelector(".factorymap__status");
    const zoomBar = figure.querySelector(".factorymap__zoom");
    const width = Number(figure.dataset.width) || 1;
    const height = Number(figure.dataset.height) || 1;
    frame.style.setProperty("--ratio", String(width / height));
    zoomBar.hidden = false;
    // From the fitted size up to the larger of 8 times and 8 CSS pixels a
    // picture pixel, as the Generate page's large view (SPEC 5.6).
    const view = window.ForemanViewer.attach(frame, {
      map: () => map,
      most: (zoom) => Math.max(8, (8 * width) / (map.getBoundingClientRect().width / zoom || 1)),
      buttons: {
        in: zoomBar.querySelector('[data-zoom="in"]'),
        out: zoomBar.querySelector('[data-zoom="out"]'),
        fit: zoomBar.querySelector('[data-zoom="fit"]'),
      },
      say: (text) => { status.textContent = text; },
      keys: true,
    });

    // A ticked category lays its picture over the base; it is fetched the
    // first time it is ticked. The same boxes choose what the download
    // combines on the server.
    const form = region.querySelector(".factorymap__layers");
    const download = region.querySelector("#map-download");
    const sync = () => {
      const q = new URLSearchParams();
      for (const box of form.querySelectorAll('input[name="layer"]')) {
        if (box.checked) q.append("layer", box.value);
        const img = map.querySelector(`img[data-layer="${CSS.escape(box.value)}"]`);
        if (!img) continue;
        if (box.checked && !img.getAttribute("src")) img.src = img.dataset.src;
        img.hidden = !box.checked;
      }
      if (download) download.href = download.dataset.base + (q.size ? `?${q}` : "");
    };
    form.addEventListener("change", sync);
    sync();

    // The picture is watched while it is on the page; once its region is
    // replaced (by the poll below or a form swapped in place) it lets go.
    const observer = new ResizeObserver(() => {
      if (!frame.isConnected) observer.disconnect();
      else view.zoomTo(view.zoom());
    });
    observer.observe(frame);
    view.zoomTo(1);
  }

  // While a drawing runs, the region is fetched alone every 3 seconds and
  // swapped in; the first other state ends the poll and is said politely.
  function poll(region) {
    if (region.dataset.state !== "drawing") return;
    setTimeout(async () => {
      // A region taken off the page (a form swapped <main> in place) stops.
      if (!region.isConnected) return;
      let next = null;
      try {
        const res = await fetch(region.dataset.fragment, { headers: { Accept: "text/html" }, credentials: "same-origin" });
        if (res.ok) {
          const t = document.createElement("template");
          t.innerHTML = await res.text();
          next = t.content.querySelector("#factorymap-state");
        }
      } catch {
        next = null;
      }
      if (!next || !region.isConnected) {
        if (region.isConnected) poll(region);
        return;
      }
      // Still drawing: swap only the parts a drawing changes, and only when
      // they changed, so focus, zoom, ticked layers and a screen reader's
      // place in a kept picture survive each poll.
      if (next.dataset.state === "drawing") {
        for (const sel of [".factorymap__summary", ".factorymap__draw"]) {
          const old = region.querySelector(sel);
          const now = next.querySelector(sel);
          if (old && now) {
            if (old.innerHTML !== now.innerHTML) old.replaceWith(now);
          } else if (old) {
            old.remove();
          } else if (now) {
            region.querySelector(".factorymap__summary").after(now);
          }
        }
        poll(region);
        return;
      }
      // The drawing ended: the whole region is swapped once, and focus goes
      // back to the control that had it, matched by id, or by name and value.
      const at = region.contains(document.activeElement) ? document.activeElement : null;
      region.replaceWith(next);
      // The Draw form in it posts in place, which htmx sets up.
      if (window.htmx) window.htmx.process(next);
      const news = document.getElementById("factorymap-news");
      const summary = next.querySelector("[data-news]");
      if (news && summary) {
        // The left-out surfaces' names and kinds are read in the list, not run
        // together in the live status: it ends at the count sentence.
        const spoken = summary.cloneNode(true);
        spoken.querySelectorAll("ul").forEach((ul) => ul.remove());
        news.textContent = spoken.textContent.replace(/\s+/g, " ").trim();
      }
      // Focus moves after start, which unhides the zoom buttons.
      start(next);
      if (at) {
        const match = (at.id && next.querySelector(`#${CSS.escape(at.id)}`)) ||
          (at.name && next.querySelector(`[name="${CSS.escape(at.name)}"][value="${CSS.escape(at.value || "")}"]`)) ||
          (at.dataset.zoom && next.querySelector(`[data-zoom="${CSS.escape(at.dataset.zoom)}"]`)) ||
          next.querySelector(".factorymap__frame,button,a");
        if (match) match.focus();
      }
    }, pollMs);
  }

  // Each region is set up once: the page's own, one the poll swaps in, and
  // one a form brings when it swaps <main> in place. foremanEach guards the
  // ones it finds; the poll starts its region itself (htmx.process fires no
  // htmx:load), so this set keeps a later htmx:load over it from starting it
  // twice.
  const started = new WeakSet();
  function start(region) {
    if (started.has(region)) return;
    started.add(region);
    viewer(region);
    poll(region);
  }

  window.foremanEach("#factorymap-state", start);
})();
