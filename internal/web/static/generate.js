// Keeps the Generate form in step with what the browser redraws (SPEC 5.6,
// 17.3; DESIGN 8.6 to 8.8). Choosing a version from the list clears the typed
// one, which would win. The map settings show one tab at a time, sliders on a
// wide panel, "[modified]" once a setting leaves the preset, and a warning as
// soon as a setting turns achievements off; the server gives the same answers
// when the form is sent. After the settings are redrawn for a new game line,
// or a preview is made, the change is read out. A form shown again with
// errors gets focus on its error summary; an old summary is removed when a
// redraw leaves the form in place. While a preview runs Preview map is busy
// and the other actions held, never disabled, so the button the person
// pressed keeps focus (generateshared.js). Leaving with unsaved settings asks
// first.
// It starts once the form is in (generateshared.js).
window.foremanGenerate.whenForm(() => {
  const { setBusy: markBusy, isBusy, refreshPath, requestPath, isRefresh } = window.foremanGenerate;
  // The whole form is swapped when it comes back with errors, so it is looked up each time.
  const formEl = () => document.getElementById("generate-form");
  if (!formEl()) return;
  formEl().classList.add("js-on");

  // The page's listeners on document, body and window end once its form is
  // gone for good: a link into the mods plan, such as step 3's Remove,
  // draws the plan in place of the whole page (SPEC 17.24), and nothing
  // here may run there. Back brings this page back from htmx's history,
  // where this script cannot set it up again, so it loads anew.
  const ended = new AbortController();
  const onPage = { signal: ended.signal };
  document.body.addEventListener("htmx:afterSwap", () => {
    if (!formEl()) ended.abort();
  }, onPage);
  document.body.addEventListener("htmx:historyRestore", () => {
    if (ended.signal.aborted && formEl()) location.reload();
  });

  // The settings the large view holds are its own (DESIGN 8.8), and outside
  // an open modal dialog the page is inert, so the dialog says the news then.
  const settingsIn = "#map-settings, #large-settings";
  function announce(said) {
    const view = document.getElementById("large-view");
    window.foremanSay(said, view && view.open ? "large-status" : "announcer");
  }

  // Tabs: the checked radio names the panel the style sheet shows.
  function showTab(name) {
    const radio = document.getElementById("tab-" + name);
    if (radio) radio.checked = true;
    formEl().dataset.tab = name;
  }

  // A link or focus that lands in another tab, or a closed planet, opens it
  // first. A row's own summary is left to its click, which would otherwise
  // toggle shut the row its focus just opened.
  function reveal(el) {
    const panel = el.closest(".tab-panel");
    if (panel) showTab(panel.id.replace("panel-", ""));
    for (let d = el.closest("details"); d; d = d.parentElement.closest("details")) {
      if (d.querySelector(":scope > summary") !== el) d.open = true;
    }
  }

  // Planet rows (DESIGN 8.7): each tab's rows are one exclusive group, so
  // the browser closes the other row. One planet is open in every tab, kept
  // in #open-planet for the server, and the preview shows it.
  const openPlanet = () => document.getElementById("open-planet");
  // Rows the script opened. Their toggle event comes a moment later, when a
  // tab without the next planet's row may still hold this one open; it must
  // not be taken for the person choosing it.
  const byScript = new WeakSet();
  function openRow(planet) {
    const field = openPlanet();
    if (field) field.value = planet;
    document.querySelectorAll("#generate-form details[data-planet]").forEach((d) => {
      if (d.dataset.planet !== planet) {
        if (!d.open) byScript.delete(d);
      } else if (!d.open) {
        byScript.add(d);
        d.open = true;
      }
    });
  }
  document.addEventListener("toggle", (e) => {
    const d = e.target;
    if (!(d instanceof HTMLDetailsElement) || !d.dataset.planet || !d.closest("#generate-form")) return;
    if (byScript.delete(d) || !d.open) return;
    const field = openPlanet();
    if (!field) return;
    // A row opened to follow the choice already made says and sends nothing, but
    // still opens in every tab, as on a phone the rows start closed (DESIGN 8.7).
    if (field.value === d.dataset.planet) {
      openRow(d.dataset.planet);
      return;
    }
    openRow(d.dataset.planet);
    // The preview shows the planet whose settings are open; it cancels the event when it switches, which is said.
    const told = new CustomEvent("settings:planet", { detail: { planet: d.dataset.planet }, cancelable: true });
    if (!document.dispatchEvent(told)) announce(d.dataset.said);
  }, { capture: true, signal: onPage.signal });
  // On a phone the planets' rows start closed, so the preview sits near the top; closing one changes nothing else.
  // A form back with its errors keeps the open planet, as it is the one with the first error or the one being changed (SPEC 5.6).
  if (window.matchMedia("(max-width: 30rem)").matches && !document.getElementById("error-summary")) {
    for (const d of document.querySelectorAll("#generate-form details[data-planet][open]")) d.open = false;
  }
  // A planet shown in the large view opens its row, and focus stays where it is.
  document.addEventListener("preview:planet", (e) => {
    if (e.detail && e.detail.planet) openRow(e.detail.planet);
  }, onPage);

  // Sliders: the select is the field that is sent; the slider moves it.
  // The default step ("100", or "0" for bias) sits at the track's middle: the
  // steps below it and above it each take half of the track, whatever their
  // number. With no default, or one at an end, the track is the plain index.
  const gcd = (a, b) => (b ? gcd(b, a % b) : a);
  // The steps of a select. The All row's "Mixed" entry is a word, not a step.
  const stepsOf = (select) => [...select.options].filter((o) => !o.hasAttribute("data-mixed"));
  // The step a select stands on; while it says "Mixed" the slider stands at the default step.
  function stepIndex(select) {
    const steps = stepsOf(select);
    const at = steps.indexOf(select.options[select.selectedIndex]);
    return at >= 0 ? at : Math.max(steps.findIndex((o) => o.value === "100"), 0);
  }
  function track(select) {
    const values = stepsOf(select).map((o) => o.value);
    const last = values.length - 1;
    let d = values.indexOf("100");
    if (d < 0) d = values.indexOf("0");
    if (d <= 0 || d >= last) return { last, max: last, at: (i) => i };
    const below = d;
    const above = last - d;
    const half = (below * above) / gcd(below, above);
    return {
      last,
      max: 2 * half,
      at: (i) => (i <= d ? i * (half / below) : half + (i - d) * (half / above)),
    };
  }

  // The step whose place on the track is nearest to a value.
  function nearestStep(t, value) {
    let best = 0;
    for (let i = 1; i <= t.last; i++) {
      if (Math.abs(t.at(i) - value) < Math.abs(t.at(best) - value)) best = i;
    }
    return best;
  }

  function syncSlider(select) {
    const range = document.getElementById(select.id + "-range");
    const value = document.getElementById(select.id + "-value");
    const text = select.selectedIndex >= 0 ? select.options[select.selectedIndex].text : "";
    if (range) {
      range.value = String(track(select).at(stepIndex(select)));
      range.setAttribute("aria-valuetext", text);
      const span = Number(range.max) - Number(range.min);
      range.style.setProperty("--fill", (span > 0 ? ((Number(range.value) - Number(range.min)) / span) * 100 : 0) + "%");
    }
    if (value) value.textContent = text;
  }

  // The step a slider's new value stands for. Under a pointer, the nearest.
  // From the keys or a screen reader's increment, which move one unit of the
  // track, the next step the way it went, so a small step never sticks.
  let pointerOnRange = false;
  document.addEventListener("pointerdown", (e) => {
    pointerOnRange = e.button === 0 && e.target.classList.contains("step__range");
  }, { capture: true, signal: onPage.signal });
  // A release can be lost (a menu, a drag out of the window), so a key press also ends the pointer's turn.
  for (const type of ["pointerup", "pointercancel", "keydown"]) {
    window.addEventListener(type, () => { pointerOnRange = false; }, { capture: true, signal: onPage.signal });
  }
  function stepOfSlider(range, select) {
    const t = track(select);
    const value = Number(range.value);
    const now = stepIndex(select);
    const near = nearestStep(t, value);
    if (pointerOnRange || near !== now) return near;
    const way = Math.sign(value - t.at(now));
    return Math.min(Math.max(now + way, 0), t.last);
  }

  // Each select of steps gets a slider over the same steps and an output
  // with the step's words; the style sheet shows them on a wide panel.
  function addSliders(root) {
    root.querySelectorAll(".step select").forEach((select) => {
      if (document.getElementById(select.id + "-range")) return;
      const label = document.getElementById(select.id + "-label");
      const value = document.createElement("output");
      value.className = "step__value";
      // An output is a live region; the slider's aria-valuetext already speaks the step.
      value.setAttribute("aria-hidden", "true");
      value.id = select.id + "-value";
      value.htmlFor = select.id + "-range";
      // The style sheet keeps room for the longest step's words, so the
      // name beside them keeps one width while the slider moves (DESIGN 8.7).
      value.dataset.longest = [...select.options].reduce((a, o) => (o.text.length > a.length ? o.text : a), "");
      if (label) label.after(value);
      const range = document.createElement("input");
      range.type = "range";
      range.className = "step__range";
      range.id = select.id + "-range";
      range.min = "0";
      range.max = String(track(select).max);
      range.step = "1";
      range.dataset.for = select.id;
      range.setAttribute("aria-labelledby", select.id + "-label");
      // A step off its preset says so to a screen reader too, through
      // visually hidden words in its description, filled while it differs.
      // A referenced element is read even when hidden, so it is emptied.
      const changed = document.createElement("span");
      changed.className = "visually-hidden";
      changed.id = select.id + "-changed";
      const described = [select.getAttribute("aria-describedby"), changed.id].filter(Boolean).join(" ");
      select.setAttribute("aria-describedby", described);
      range.setAttribute("aria-describedby", described);
      select.after(range);
      range.after(changed);
      syncSlider(select);
    });
  }
  addSliders(document);

  // A box with data-disables turns the element it names on and off, so a
  // resource that is off sends none of its settings (SPEC 5.6).
  function applyDisables() {
    document.querySelectorAll("#generate-form input[type=checkbox][data-disables]").forEach((box) => {
      const target = document.getElementById(box.dataset.disables);
      if (target) target.disabled = !box.checked;
    });
  }
  applyDisables();
  document.addEventListener("change", (e) => {
    if (e.target.matches && e.target.matches("#generate-form input[type=checkbox][data-disables]")) applyDisables();
  }, onPage);
  document.body.addEventListener("htmx:afterSwap", applyDisables, onPage);

  // A planet's "All resources" row (DESIGN 8.7) sets one setting on every
  // resource of the planet that is on. It goes through each resource's own
  // select and the events a person's change fires, so sliders, warnings,
  // "[modified]" and the preview follow; the row's selects have no name and
  // send nothing. Its own selects show the value the resources share, or "Mixed".
  let applyingAll = false;
  // The resources of the row that are on (or have no box).
  function groupsOn(row) {
    return row.dataset.allGroups.split(" ").flatMap((id) => {
      const group = document.getElementById(id);
      const box = group && group.querySelector(":scope > legend input[type=checkbox]");
      return group && (!box || box.checked) ? [group] : [];
    });
  }
  // The select of one setting in each of those.
  function allTargets(row, key) {
    return groupsOn(row).flatMap((group) => {
      const select = group.querySelector(`select[name$=".${key}"]`);
      return select ? [select] : [];
    });
  }
  function applyAll(all) {
    const row = all.closest("[data-all-groups]");
    if (!row) return;
    const targets = allTargets(row, all.dataset.allKey);
    applyingAll = true;
    for (const select of targets) {
      if (select.value === all.value || ![...select.options].some((o) => o.value === all.value)) continue;
      select.value = all.value;
      select.dispatchEvent(new Event("input", { bubbles: true }));
      select.dispatchEvent(new Event("change", { bubbles: true }));
    }
    applyingAll = false;
    if (!targets.length) return;
    // One sentence for the whole change, after any achievement news it caused.
    const said = window.foremanText("js.generate.all_set", {
      count: targets.length,
      setting: labelOf(all),
      value: all.options[all.selectedIndex].text,
    });
    announce(saidNow ? saidNow + " " + said : said);
  }
  function syncAll() {
    document.querySelectorAll("#generate-form [data-all-groups]").forEach((row) => {
      row.querySelectorAll("select[data-all-key]").forEach((all) => {
        const values = new Set(allTargets(row, all.dataset.allKey).map((s) => s.value));
        // No resource on: the default step. Resources that differ, or hold a step the row lacks: Mixed.
        const common = values.size === 0 ? "100" : values.size === 1 ? [...values][0] : null;
        const option = [...all.options].find((o) => o.value === common);
        all.selectedIndex = option ? option.index : [...all.options].find((o) => o.hasAttribute("data-mixed")).index;
        syncSlider(all);
      });
      // With every resource off there is nothing to set; the hint says so.
      const none = groupsOn(row).length === 0;
      row.disabled = none;
      const hint = row.querySelector(".hint");
      if (hint) hint.textContent = none ? hint.dataset.hintOff : hint.dataset.hint;
    });
  }
  function onAllEvent(e) {
    const t = e.target;
    if (applyingAll || !t.closest || !t.closest("#generate-form")) return;
    const range = t.classList.contains("step__range");
    if (e.type === "input" && !range) return;
    const select = range ? document.getElementById(t.dataset.for) : t;
    if (select && select.matches && select.matches("select[data-all-key]")) {
      // The row applies a committed choice: a drag is many inputs but one change, so one request and one sentence.
      if (e.type === "change") applyAll(select);
      else return;
    }
    syncAll();
  }

  // The achievement line of one field, in the units it shows.
  function crosses(el) {
    const test = el.dataset.ach;
    if (!test) return false;
    if (el.type === "checkbox") return test === "true" ? el.checked : !el.checked;
    const v = parseFloat(el.value);
    const limit = parseFloat(el.dataset.achLimit);
    if (Number.isNaN(v) || Number.isNaN(limit)) return false;
    const tol = 1e-6 * Math.abs(limit);
    return test === "below" ? v < limit - tol : v > limit + tol;
  }

  function differs(el) {
    if (el.type === "checkbox") return el.checked !== (el.dataset.preset === "on");
    if (el.tagName === "SELECT") return el.value !== el.dataset.preset;
    const a = parseFloat(el.value);
    const b = parseFloat(el.dataset.preset);
    if (Number.isNaN(a) || Number.isNaN(b)) return el.value.trim() !== el.dataset.preset.trim();
    return Math.abs(a - b) > 1e-9 * Math.max(1, Math.abs(b));
  }

  // The needed resources that are off, as last drawn.
  let needsOff = new Set();
  // Redraws "[modified]", the reset button, each warning and the summary.
  function refresh() {
    if (!document.getElementById("map-settings")) return;
    const word = formEl().dataset.achWord || "";
    let modified = false;
    const active = new Set();
    document.querySelectorAll(`:is(${settingsIn}) [data-preset]`).forEach((el) => {
      const changed = differs(el);
      if (changed) modified = true;
      // A step setting off its preset is marked beside its value, so edits stand out in a long list.
      const step = el.tagName === "SELECT" ? el.closest(".step") : null;
      if (step) {
        step.toggleAttribute("data-changed", changed);
        const said = document.getElementById(el.id + "-changed");
        const words = changed ? window.foremanText("js.generate.changed") : "";
        if (said && said.textContent !== words) said.textContent = words;
      }
      if (!el.dataset.ach) return;
      const blocked = crosses(el);
      if (blocked) active.add(el.dataset.achReason);
      const note = document.getElementById(el.id + "-ach");
      if (note && note.textContent !== (blocked ? word : "")) note.textContent = blocked ? word : "";
    });
    const raw = document.getElementById("mg-raw");
    if (raw && (raw.dataset.modified === "true" || raw.value !== raw.defaultValue)) modified = true;
    const mark = document.getElementById("preset-modified");
    if (mark) mark.textContent = modified ? mark.dataset.word : "";
    const reset = document.getElementById("preset-reset");
    // Reset to defaults has something to do while a setting differs or another preset is chosen; "default" is the game's own preset name.
    const preset = document.getElementById("generate-preset");
    if (reset) reset.hidden = !modified && (!preset || preset.value === "default");
    const summary = document.getElementById("ach-summary");
    if (summary) {
      summary.querySelectorAll("li[data-reason]").forEach((li) => { li.hidden = !active.has(li.dataset.reason); });
      summary.hidden = active.size === 0;
    }
    // A resource the game needs warns while off; a warning, not a block (SPEC 5.6).
    const off = new Set();
    needsOff = off;
    document.querySelectorAll(`:is(${settingsIn}) input[data-need]`).forEach((box) => {
      if (!box.checked) off.add(box.dataset.needKey);
      const note = document.getElementById(box.id + "-need");
      const text = box.checked ? "" : box.dataset.need;
      if (note && note.textContent !== text) note.textContent = text;
    });
    const needs = document.getElementById("need-summary");
    if (needs) {
      needs.querySelectorAll("li[data-need-key]").forEach((li) => { li.hidden = !off.has(li.dataset.needKey); });
      needs.hidden = off.size === 0;
    }
    return active.size;
  }

  // The words a field is known by: its label, or for a box the label around it.
  function labelOf(el) {
    const label = document.getElementById(el.id + "-label") || el.closest("label") || document.querySelector(`label[for="${CSS.escape(el.id)}"]`);
    return label ? label.textContent.replace(/\s+/g, " ").trim() : "";
  }

  let blockedBefore = refresh();
  // What the achievement announcements said in this task (a number box's input
  // and change come together), so a live-fit announcement can say it too.
  let saidNow = "";
  function changed(t) {
    const offBefore = needsOff;
    const blocked = refresh();
    // A setting that newly turns achievements off is said once, not on every
    // keystroke, by name; so is the last warning going away.
    let said = "";
    if (blocked > blockedBefore) {
      const field = t && t.dataset && t.dataset.ach ? t : t && document.getElementById(t.dataset.for || "");
      const name = field ? labelOf(field) : "";
      said = name ? window.foremanText("js.generate.ach_setting", { setting: name }) : formEl().dataset.achWord || "";
    } else if (blocked === 0 && blockedBefore > 0) {
      said = window.foremanText("js.generate.ach_clear");
    }
    // A needed resource's box is said once each way.
    const key = t && t.dataset ? t.dataset.needKey : "";
    if (key && offBefore.has(key) !== needsOff.has(key)) {
      const need = t.checked ? t.dataset.needClear : t.dataset.need;
      said = said ? said + " " + need : need;
    }
    if (said) {
      announce(said);
      saidNow = saidNow ? saidNow + " " + said : said;
      setTimeout(() => { saidNow = ""; }, 0);
    }
    blockedBefore = blocked;
  }

  document.addEventListener("input", (e) => {
    const t = e.target;
    if (!t.closest("#generate-form")) return;
    if (t.classList.contains("step__range")) {
      const select = document.getElementById(t.dataset.for);
      if (select) {
        select.value = stepsOf(select)[stepOfSlider(t, select)].value;
        syncSlider(select);
      }
    }
    if (t.closest(settingsIn)) changed(t);
  }, onPage);

  // A version list that could not be fetched says to type a version, so the
  // typed field beside it is opened rather than left folded away.
  document.body.addEventListener("htmx:afterSettle", (e) => {
    const list = e.detail.target;
    if (!list?.matches?.("select") || !list.querySelector("option[data-unreachable]")) return;
    const other = list.closest("form")?.querySelector("details.disclosure:has(input[name=game_version_typed])");
    if (other) other.open = true;
  }, onPage);

  document.addEventListener("change", (e) => {
    const t = e.target;
    if (!t.closest("#generate-form")) return;
    if (t.name === "tab") {
      showTab(t.value);
      return;
    }
    if (t.tagName === "SELECT" && t.closest(".step")) syncSlider(t);
    if (t.id === "generate-version-select") {
      const typed = document.getElementById("generate-version");
      if (typed) typed.value = "";
    }
    if (t.closest(settingsIn)) changed(t);
  }, onPage);

  // After the handlers above have moved a slider or synced a select to its slider.
  document.addEventListener("input", onAllEvent, onPage);
  document.addEventListener("change", onAllEvent, onPage);
  syncAll();

  // A minimum and its maximum keep at least their gap apart, as the game's
  // own form does: the field not changed moves, within its own limits, and
  // what moved is said once. The maximum names its minimum in data-min-field.
  function keepRange(t) {
    const max = t.dataset.minField ? t : document.querySelector(`#generate-form [data-min-field="${CSS.escape(t.id)}"]`);
    const min = max && document.getElementById(max.dataset.minField);
    if (!max || !min) return;
    const gap = Number(max.dataset.gap || 0);
    const lo = parseFloat(min.value);
    const hi = parseFloat(max.value);
    if (Number.isNaN(lo) || Number.isNaN(hi) || hi >= lo + gap) return;
    const round = (n) => String(Number(n.toFixed(6)));
    const moved = [];
    const set = (el, n) => {
      if (el.value === round(n)) return;
      el.value = round(n);
      moved.push(el);
    };
    if (t === min) {
      const top = parseFloat(max.dataset.max);
      if (!Number.isNaN(top) && lo + gap > top) {
        set(min, top - gap);
        set(max, top);
      } else set(max, lo + gap);
    } else {
      const bottom = parseFloat(min.dataset.min);
      if (!Number.isNaN(bottom) && hi - gap < bottom) {
        set(min, bottom);
        set(max, bottom + gap);
      } else set(min, hi - gap);
    }
    moved.forEach((el) => {
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
    });
    if (!moved.length) return;
    const movedSaid = moved.map((el) => window.foremanText("js.generate.moved", { field: labelOf(el), value: el.value })).join(" ");
    announce(saidNow ? saidNow + " " + movedSaid : movedSaid);
  }
  // A field a redraw took away can still send its change; its pair is now
  // the redrawn one, which it must not move.
  document.addEventListener("change", (e) => {
    const t = e.target;
    if (t.isConnected && t.matches && t.matches("#generate-form input") && t.id) keepRange(t);
  }, onPage);

  // Random seed fills a new one as the game's own button does, 0 to 4294967295 (SPEC 5.6).
  document.addEventListener("click", (e) => {
    if (!e.target.closest("#seed-random")) return;
    const seed = document.getElementById("generate-seed");
    if (!seed) return;
    seed.value = String(crypto.getRandomValues(new Uint32Array(1))[0]);
    seed.dispatchEvent(new Event("input", { bubbles: true }));
    seed.dispatchEvent(new Event("change", { bubbles: true }));
  }, onPage);

  // The error summary's links reach fields in a tab not shown.
  document.addEventListener("click", (e) => {
    const link = e.target.closest("#error-summary a[href^='#'], #preview a[href^='#']");
    if (!link) return;
    const target = document.getElementById(link.getAttribute("href").slice(1));
    if (target) reveal(target);
  }, onPage);
  document.addEventListener("focusin", (e) => {
    if (e.target.closest("#generate-form .tab-panel")) reveal(e.target);
  }, onPage);

  // Leaving with settings that are not saved asks the browser's own question
  // (SPEC 5.6). Not saved: a field that differs from what the page loaded
  // with, or a form the server sent back with errors. The tab, the preview
  // size, the territory box and the one-or-all choice are views, not settings.
  const views = new Set(["tab", "preview_size", "territories", "preview_view"]);
  let unsaved = Boolean(document.getElementById("error-summary")) || formEl().dataset.unsaved === "1";
  let submitting = false;
  let leaving = false;
  function differsFromLoaded(el) {
    if (!el.name || views.has(el.name)) return false;
    if (el.type === "checkbox" || el.type === "radio") return el.checked !== el.defaultChecked;
    if (el.tagName === "SELECT") {
      const loaded = [...el.options].filter((o) => o.defaultSelected).pop() || el.options[0];
      return Boolean(loaded) && el.value !== loaded.value;
    }
    if (el.tagName !== "TEXTAREA" && el.tagName !== "INPUT") return false;
    return el.value !== el.defaultValue;
  }
  const isDirty = () => unsaved || [...formEl().elements].some(differsFromLoaded);
  window.addEventListener("beforeunload", (e) => {
    // Leave skips the question once; if the navigation is then cancelled, the next leave asks again.
    if (leaving) {
      leaving = false;
      return;
    }
    if (submitting || !isDirty()) return;
    e.preventDefault();
    // Older browsers ask only when this is set.
    e.returnValue = "";
  }, onPage);
  // Generate itself leaves the page; Preview map and Reset are htmx requests and never submit.
  document.addEventListener("submit", (e) => {
    if (e.target === formEl() && !e.defaultPrevented) submitting = true;
  }, onPage);
  // A page restored from the back-forward cache did not leave after all. Its
  // marks are drawn again from its fields, so the two cannot disagree.
  window.addEventListener("pageshow", (e) => {
    submitting = false;
    leaving = false;
    if (!e.persisted) return;
    syncAll();
    blockedBefore = refresh();
  }, onPage);

  // Leaving by a link or a form of the page (the menu, the language, sign out,
  // Cancel) asks in Foreman's own dialog, which says more than the browser's
  // question. Reload, closing the tab, the address bar and Back cannot be
  // caught and keep the browser's question above.
  const leaveDialog = document.getElementById("leave-dialog");
  let leaveOpener = null;
  let leaveGo = null;
  function askToLeave(opener, go) {
    leaveOpener = opener;
    leaveGo = go;
    leaveDialog.showModal();
  }
  if (leaveDialog) {
    // A plain click on a link to another page. A modified click, a download,
    // a link with a target, a same-page "#" link and the pictures that open
    // the large view in place are not leaving.
    document.addEventListener("click", (e) => {
      const link = e.target.closest && e.target.closest("a[href]");
      if (!link || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      if (link.hasAttribute("download") || link.hasAttribute("target") || link.classList.contains("picture")) return;
      if (link.protocol !== "http:" && link.protocol !== "https:") return;
      if (link.hash && link.href.split("#")[0] === location.href.split("#")[0]) return;
      if (leaving || submitting || !isDirty()) return;
      e.preventDefault();
      // A link into the mods plan goes with htmx, as over plain HTTP the
      // plan is worked out at once only for an htmx request (SPEC 14.10).
      // htmx's own listener on the link would send it anyway, so the press
      // stops here, and leaving presses it again, past this question. It
      // loads no page, so the next way out asks again if the plan never
      // comes.
      const plan = link.matches("[data-plan-link]");
      if (plan) e.stopPropagation();
      askToLeave(link, plan ? () => {
        link.click();
        leaving = false;
      } : () => location.assign(link.href));
    }, { capture: true, signal: onPage.signal });
    // The header's language and sign-out forms; the Generate form itself is not leaving.
    document.addEventListener("submit", (e) => {
      const form = e.target;
      if (form === formEl() || leaving || submitting || !isDirty()) return;
      e.preventDefault();
      const submitter = e.submitter;
      askToLeave(submitter || document.activeElement, () => form.requestSubmit(submitter));
    }, { capture: true, signal: onPage.signal });
    document.getElementById("leave-go").addEventListener("click", () => {
      leaving = true;
      leaveDialog.close();
      leaveGo();
    });
    document.getElementById("leave-stay").addEventListener("click", () => leaveDialog.close());
    // Stay and Escape both close it; focus goes back to what was used.
    // A button in the user menu is hidden once the menu has closed, so the menu's own button gets it.
    leaveDialog.addEventListener("close", () => {
      if (leaving || !leaveOpener) return;
      const closed = leaveOpener.matches("summary") ? null : leaveOpener.closest("details:not([open])");
      const to = closed ? closed.querySelector(":scope > summary") : leaveOpener;
      if (to) to.focus();
    });
  }
  // A redraw (Preview map's seed; a version, Space Age, preset or reset) puts in
  // fields that load with the edited values, so what was unsaved stays so, even
  // if a setting is later changed back (SPEC 5.6).
  document.body.addEventListener("htmx:beforeSwap", (e) => {
    const elt = e.detail.requestConfig && e.detail.requestConfig.elt;
    if (elt && elt.closest && elt.closest("#generate-form") && isDirty()) unsaved = true;
  }, onPage);

  // Reset to defaults throws every change away, so it is undone in one click
  // (SPEC 5.6, 17.9): the form as it was is kept and Undo sends it back for
  // the server to draw. Choosing another preset over changed settings
  // replaces them the same way, with a note saying so and the same Undo, so
  // the common path asks nothing. Any later change to the settings ends the
  // Undo, which would otherwise throw that change away.
  let undoValues = null;
  // "reset" or "preset": what the Undo puts back from, for its words.
  let undoKind = "";
  function hideUndo() {
    undoValues = null;
    const note = document.getElementById("preset-replaced");
    if (note) note.hidden = true;
    const undo = document.getElementById("preset-undo");
    if (!undo) return;
    const had = document.activeElement === undo;
    undo.hidden = true;
    undo.removeAttribute("aria-describedby");
    // Focus never falls to the page: Reset takes it back, or the preset while there is nothing to reset.
    const reset = document.getElementById("preset-reset");
    const next = reset && !reset.hidden ? reset : document.getElementById("generate-preset");
    if (had && next) next.focus();
  }
  // The reset's reply replaces the fields anyway, so a change made while it is
  // on its way leaves the Undo to bring back the form as it was when Reset was pressed.
  let resetting = false;
  document.body.addEventListener("htmx:beforeRequest", (e) => {
    if (!e.detail.elt || e.detail.elt.id !== "preset-reset") return;
    undoValues = new FormData(formEl());
    undoKind = "reset";
    resetting = true;
  }, onPage);
  // A preset chosen over changed settings keeps them, under the preset they
  // were made from, for the Undo. One chosen over a preset's own values
  // throws nothing away, so an Undo already offered stays.
  document.body.addEventListener("htmx:beforeRequest", (e) => {
    if (!e.detail.elt || e.detail.elt.id !== "generate-preset") return;
    // The reply replaces the fields anyway, so, as for Reset, an edit made
    // while it is on its way leaves the Undo be. It has also replaced a
    // Reset still on its way, since they share one queue.
    resetting = true;
    const mark = document.getElementById("preset-modified");
    const from = formEl().querySelector("input[name='filled_from']");
    if (!mark || !mark.textContent || !from) return;
    undoValues = new FormData(formEl());
    undoValues.set("preset", from.value);
    undoKind = "preset";
  }, onPage);
  document.body.addEventListener("htmx:afterRequest", (e) => {
    if (e.detail.elt && ["preset-reset", "generate-preset"].includes(e.detail.elt.id)) resetting = false;
  }, onPage);
  document.body.addEventListener("htmx:configRequest", (e) => {
    if (!e.detail.elt || e.detail.elt.id !== "preset-undo" || !undoValues) return;
    const sent = e.detail.formData;
    [...new Set(sent.keys())].forEach((k) => sent.delete(k));
    undoValues.forEach((v, k) => sent.append(k, v));
  }, onPage);
  // A view (the tab shown) changes no setting, so it keeps the Undo; a version
  // or Space Age change does end it, as Undo would mix two game lines.
  ["input", "change"].forEach((type) => document.addEventListener(type, (e) => {
    // A preset's own request decides about the Undo, above.
    if (!undoValues || resetting || !e.target.closest || views.has(e.target.name) || e.target.id === "generate-preset") return;
    if (e.target.closest("#line-box, #large-settings") || (type === "change" && e.target.closest(".version-fields"))) hideUndo();
  }, onPage));

  const actions = "#preview-button, #generate-button, #newmap-save, #generate-default";
  const isPreview = (e) => e.detail.elt && e.detail.elt.id === "preview-button";

  // Preview map is busy (swap.js drops a second press) and the other actions
  // held.
  const setBusy = (on) => markBusy(actions, on, document.getElementById("preview-button"), "preview-status");

  // A held button does nothing either, and that also stops the Enter key's
  // implicit submit. The real-game picture holds the same buttons.
  document.addEventListener("click", (e) => {
    const button = e.target.closest(actions);
    if (isBusy(button)) {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }, { capture: true, signal: onPage.signal });

  // In the large view's settings column, Enter in a field is not the Generate
  // button: it does nothing, and the value commits when the field is left, as
  // any edit does (SPEC 5.6). Enter on a button there, and in the main form, is
  // untouched. 229 is a key still being composed by an input method.
  const enterFields = ["text", "search", "number", "tel", "url", "email", "checkbox", "radio", "range"];
  document.addEventListener("keydown", (e) => {
    const t = e.target;
    if (e.key !== "Enter" || e.isComposing || e.keyCode === 229) return;
    if (t.tagName !== "INPUT" || !enterFields.includes(t.type) || !t.closest("#large-settings")) return;
    e.preventDefault();
  }, onPage);

  // The working bar appearing is not read out, so the start is said too.
  document.body.addEventListener("htmx:beforeRequest", (e) => {
    if (!isPreview(e)) return;
    setBusy(true);
    const status = document.getElementById("preview-status");
    if (status && status.dataset.wait) announce(status.dataset.wait);
  }, onPage);
  document.body.addEventListener("htmx:afterRequest", (e) => { if (isPreview(e)) setBusy(false); }, onPage);

  // htmx swaps nothing on a 4xx, a 5xx or a lost connection, so say so.
  function failed(e) {
    if (!isPreview(e)) return;
    const slot = document.getElementById("preview");
    const message = document.getElementById("preview-failed");
    if (!slot || !message) return;
    slot.replaceChildren(message.content.cloneNode(true));
    announce(slot.querySelector(".message").textContent.replace(/\s+/g, " ").trim());
  }
  document.body.addEventListener("htmx:responseError", failed, onPage);
  document.body.addEventListener("htmx:sendError", failed, onPage);

  // A field typed in while a redraw was on its way keeps what was typed.
  const textFields = () => [...document.querySelectorAll("#line-box input[type=text][name], #line-box textarea[name]")];
  let sentValues = new Map();
  let typedValues = new Map();
  // htmx skips putting back a selection that starts at 0, so typing over a
  // selected field would go in front of its text instead of replacing it.
  let caret = null;
  function keepCaret() {
    const was = caret;
    caret = null;
    const f = was && document.getElementById(was.id);
    if (f && f === document.activeElement && f.setSelectionRange) f.setSelectionRange(was.start, was.end, was.dir);
  }
  document.body.addEventListener("htmx:beforeRequest", (e) => {
    if (isRefresh(e)) sentValues = new Map(textFields().map((f) => [f.name, f.value]));
  }, onPage);
  document.body.addEventListener("htmx:beforeSwap", (e) => {
    if (!isRefresh(e)) return;
    typedValues = new Map(textFields().filter((f) => sentValues.has(f.name) && sentValues.get(f.name) !== f.value).map((f) => [f.name, f.value]));
    const at = document.activeElement;
    caret = textFields().includes(at) ? { id: at.id, start: at.selectionStart, end: at.selectionEnd, dir: at.selectionDirection } : null;
  }, onPage);

  document.body.addEventListener("htmx:afterSwap", (e) => {
    if (isRefresh(e) && typedValues.size) {
      textFields().forEach((f) => { if (typedValues.has(f.name)) f.value = typedValues.get(f.name); });
      typedValues = new Map();
    }
    // Out-of-band parts swap first; the fields come back, and htmx refocuses, with the main part.
    if (isRefresh(e) && (e.target.id === "line-box" || e.target.id === "map-settings")) keepCaret();
    const path = requestPath(e);
    // The version list's own load is also a swap; it must not touch the summary.
    if (!refreshPath.test(path) && !path.endsWith("/generate/preview")) return;
    const xhr = e.detail.xhr;
    const summary = document.getElementById("error-summary");
    // The form came back whole, with its errors: they are what to read next.
    if (xhr && xhr.getResponseHeader("HX-Retarget") === "#generate-form") {
      unsaved = true;
      const again = document.getElementById("generate-form");
      if (again) {
        again.classList.add("js-on");
        showTab(again.dataset.tab || "resources");
        addSliders(again);
        syncAll();
        if (openPlanet()) openRow(openPlanet().value);
      }
      if (summary) summary.focus();
      return;
    }
    // Otherwise only a part was redrawn, so a summary left in the form is out of date.
    if (summary) summary.remove();
    if (refreshPath.test(path)) {
      // The browser shuts a row inserted while the old one of its group was
      // still in the page, so the open planet is opened again.
      if (openPlanet()) openRow(openPlanet().value);
      // The redrawn settings keep the tab that was shown.
      const tab = formEl().querySelector("input[name='tab']:checked");
      if (tab) formEl().dataset.tab = tab.value;
      addSliders(document);
      syncAll();
      blockedBefore = refresh();
      // Choosing a preset redraws what the person is looking at; nothing more is read out.
      const sender = e.detail.requestConfig && e.detail.requestConfig.elt;
      const undo = document.getElementById("preset-undo");
      // Each out-of-band part is a swap of its own; the settings' swap speaks for them all.
      if (e.target.id !== "map-settings" && e.target.id !== "line-box") return;
      if (sender && sender.id === "preset-reset") {
        // Reset is hidden once nothing differs; Undo takes its place, with the
        // focus Reset had. Focus the person moved on, as into a field, stays there.
        const note = document.getElementById("preset-replaced");
        if (note) note.hidden = true;
        if (undo && undoValues) {
          const at = document.activeElement;
          undo.textContent = undo.dataset.resetLabel;
          undo.removeAttribute("aria-describedby");
          undo.hidden = false;
          if (at === document.getElementById("preset-reset") || at === document.body) undo.focus();
        }
        announce(window.foremanText("js.generate.reset"));
      } else if (sender && sender.id === "generate-preset") {
        // The preset replaced changed settings: say so beside the Undo. Focus stays on the preset.
        const note = document.getElementById("preset-replaced");
        if (undo && note && undoValues && undoKind === "preset") {
          undo.textContent = undo.dataset.presetLabel;
          // Its short name is read with the note, which says what it undoes.
          undo.setAttribute("aria-describedby", "preset-replaced");
          undo.hidden = false;
          if (note.hidden) {
            note.hidden = false;
            announce(note.textContent);
          }
        }
      } else if (sender && sender.id === "preset-undo") {
        hideUndo();
        const reset = document.getElementById("preset-reset");
        if (reset && !reset.hidden) reset.focus();
        announce(window.foremanText("js.generate.undone"));
      } else announce(window.foremanText("js.generate.options"));
    } else if (path.endsWith("/generate/preview")) {
      // The message's words only, not a button inside it, such as the image download.
      const failedMsg = document.querySelector("#preview .message");
      const words = failedMsg && (failedMsg.querySelector(":scope > p") || failedMsg);
      announce(words ? words.textContent.replace(/\s+/g, " ").trim() : window.foremanText("js.generate.preview_ready"));
    }
  }, onPage);
}, {
  waiting(load) {
    // The wait is said once: its text goes into the live region after the
    // page has loaded, not with it (SPEC 17.19).
    const status = document.getElementById("newmap-load-status");
    if (status) setTimeout(() => { status.textContent = status.dataset.text; }, 100);
    const seen = { focusWasIn: false };
    document.body.addEventListener("htmx:beforeSwap", (e) => {
      if (e.detail.target === load) seen.focusWasIn = load.contains(document.activeElement);
    });
    return seen;
  },
  started(seen) {
    // Focus left inside the replaced box goes to the page's heading, which the header partial draws.
    const heading = document.querySelector("main .pagehead > h1");
    if (seen.focusWasIn && heading) {
      heading.tabIndex = -1;
      heading.focus();
    }
    const body = document.getElementById("newmap-body");
    if (body) window.foremanSay(body.dataset.ready);
  },
});
