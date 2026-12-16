// A download that asks for amounts or territories on Generate (SPEC 5.6).
// preview.js calls foremanPreviewPrep once its form is in, with "state", the
// mutable state shared with the page, "voice", the announcer's own, and the
// functions of the preview it uses. It returns endPrep. Load it before
// preview.js.
"use strict";

window.foremanPreviewPrep = (shared) => {
  const {
    state, voice, tr, el, words, formEl, dialog, announce, inTurn, turn, redrawing,
    zipLink, zipPlanets, pictureLink, nameOf, terrPlanet, terrPath, amountsPath,
    heldTerritories, markTerritories, territories, heldAmounts, markCounted,
  } = shared;

  // A download that asks for amounts or territories never comes out plain or
  // mixed (SPEC 5.6): before it starts, the page counts each of its planets
  // that has nothing held yet, one at a time, saying which planet of how
  // many, with Cancel. A planet that fails is named, with Try again and, for
  // the zip, the zip without it. What is counted stays held for the page.

  function prepSteps(href) {
    const url = new URL(href, location.href);
    const q = url.searchParams;
    const zip = url.pathname.endsWith("/all.zip");
    const without = q.getAll("without");
    const list = zip ? zipPlanets(zipLink()).filter((p) => !without.includes(p)) : [url.pathname.split("/").at(-2)];
    const steps = [];
    for (const planet of list) {
      const territories = q.has("territories") && planet === terrPlanet && !heldTerritories();
      const amounts = q.has("amounts") && !heldAmounts(planet);
      if (territories || amounts) steps.push({ planet, territories, amounts });
    }
    return { zip, steps, count: list.length };
  }

  document.addEventListener("click", (e) => {
    const a = e.target.closest && e.target.closest("#preview a.download, #large-download");
    if (!a) return;
    if (state.prep) {
      e.preventDefault();
      // One download is prepared at a time; another link says so.
      // The same link says where its preparation is; another says one is on its way.
      const news = a === state.prep.a ? words(state.prep.block.querySelector("[data-hook=prep-failed]").hidden ? state.prep.block.querySelector("[data-prep-wait] .working__text") : state.prep.block.querySelector("[data-hook=prep-failed]")) : tr("js.preview.prepare_busy");
      // Another link is offered the Cancel of the one on its way.
      if (a !== state.prep.a) state.prep.block.querySelector("[data-prep-cancel]").focus();
      voice.owed = news;
      announce(news, state.prep.inView);
      return;
    }
    const plan = prepSteps(a.getAttribute("href"));
    if (!plan.steps.length) return;
    e.preventDefault();
    if (redrawing()) {
      announce(tr("js.preview.prepare_redrawing"));
      return;
    }
    const block = el("download-prep").content.firstElementChild.cloneNode(true);
    // In the large view it sits over the top of the stage, as the controls do, so the picture does not move (DESIGN 8.8).
    const inView = a.id === "large-download";
    if (inView) dialog.querySelector(".large-view__stage").prepend(block);
    // The zip's link sits in a paragraph, which cannot hold the block's own.
    else (a.parentElement.tagName === "P" ? a.parentElement : a).after(block);
    state.prep = { a, block, inView, planet: plan.steps[0].planet, href: a.getAttribute("href"), ...plan, at: 0, ctrl: null };
    block.querySelector("[data-prep-cancel]").addEventListener("click", () => endPrep(tr("js.preview.prepare_canceled")));
    block.querySelector("[data-prep-retry]").addEventListener("click", () => runPrep(state.prep));
    block.querySelector("[data-prep-without]").addEventListener("click", () => {
      const step = state.prep.steps[state.prep.at];
      const url = new URL(state.prep.href, location.href);
      url.searchParams.append("without", step.planet);
      state.prep.href = url.pathname + url.search;
      state.prep.steps.splice(state.prep.at, 1);
      state.prep.count--;
      runPrep(state.prep);
    });
    runPrep(state.prep);
  });

  // Ends the preparation, saying why when there is something to say; focus
  // in the block goes back to the link.
  function endPrep(said) {
    if (!state.prep) return;
    const p = state.prep;
    state.prep = null;
    if (p.ctrl) p.ctrl.abort();
    if (p.block.contains(document.activeElement)) p.a.focus();
    p.block.remove();
    // Its news goes with it, so the dialog never tells of a download no longer there.
    const news = el("large-prep-news");
    if (news) news.textContent = "";
    if (!said) return;
    // Owed until said, so a planet's news that follows says it as well (SPEC 17.15).
    voice.owed = said;
    announce(said);
  }

  async function runPrep(p) {
    const block = p.block;
    const wait = block.querySelector("[data-prep-wait]");
    const text = block.querySelector("[data-prep-wait] .working__text");
    const failure = block.querySelector("[data-hook=prep-failed]");
    const retry = block.querySelector("[data-prep-retry]");
    const without = block.querySelector("[data-prep-without]");
    // The choice just made goes away, so focus moves to Cancel, which stays.
    if (block.contains(document.activeElement)) block.querySelector("[data-prep-cancel]").focus();
    failure.hidden = true;
    retry.hidden = true;
    without.hidden = true;
    wait.hidden = false;
    const lang = document.documentElement.lang;
    while (p.at < p.steps.length) {
      const step = p.steps[p.at];
      const vars = { planet: nameOf(step.planet), n: (p.at + 1).toLocaleString(lang), total: p.steps.length.toLocaleString(lang) };
      // The words say which planet of how many; the working bar beside them only shows it works.
      // Said once as each run starts; the bar is only seen.
      const tell = (key) => {
        text.textContent = tr(key, vars);
        // The block shows the words, so in the large view they are only said.
        announce(text.textContent, p.inView);
      };
      p.ctrl = new AbortController();
      const why = await prepStep(step, p.ctrl.signal, block, tell);
      if (state.prep !== p) return;
      if (why) {
        // Focus on the download or in its block goes to the first choice, so the failure is not passed by.
        const here = document.activeElement;
        const lead = here === document.body || here === p.a || block.contains(here);
        wait.hidden = true;
        // why may hold the reply's own link, such as the world's Mods tab, which stays a link.
        failure.querySelector("[data-prep-why]").replaceChildren(tr("js.preview.prepare_failed", { planet: vars.planet }) + " ", why);
        failure.hidden = false;
        // Named with the planet, so it differs from the count's own Try again.
        retry.textContent = tr("js.preview.prepare_retry", { planet: vars.planet });
        retry.hidden = false;
        // The zip can go without the planet when others are left in it.
        if (p.zip && p.count > 1) {
          without.textContent = tr("js.preview.prepare_without", { planet: vars.planet });
          without.hidden = false;
        }
        announce(words(failure), p.inView);
        if (lead) (without.hidden ? retry : without).focus();
        return;
      }
      p.at++;
    }
    const href = p.href;
    const parent = p.a.parentElement;
    endPrep(tr("js.preview.prepare_started"));
    // A plain link, so this handler leaves it alone, where the open view can click it.
    const go = document.createElement("a");
    go.href = href;
    go.download = "";
    go.hidden = true;
    parent.append(go);
    go.click();
    go.remove();
  }

  // One planet's step: its territories, then its amounts. It returns why it
  // failed, or "" once both are held.
  async function prepStep(step, signal, block, tell) {
    if (step.territories) {
      tell("js.preview.prepare_territories");
      // A read on its way is waited for, and may hold them by then.
      await turn();
      if (signal.aborted) return "";
      if (!heldTerritories()) {
        const why = await prepAsk(terrPath, null, "territory-reply", ".territory-result", block.dataset.territoriesFailed, "", signal);
        if (why) return why;
        markTerritories();
        // Shown on the page too, from what the server now holds.
        if (pictureLink(terrPlanet)) territories(false);
      }
    }
    if (step.amounts) {
      tell("js.preview.prepare_amounts");
      // A count on its way, of any planet, is waited for; it may be this one's.
      await turn();
      if (signal.aborted) return "";
      if (!heldAmounts(step.planet)) {
        const why = await prepAsk(amountsPath, step.planet, "resource-reply", ".resource-result", block.dataset.amountsFailed, block.dataset.notKept, signal);
        if (why) return why;
        markCounted(step.planet);
      }
    }
    return "";
  }

  // Asks the server for one result, in turn; a reply with its error message
  // (not a note, such as a count of no patches) gives that sentence, links kept, a failed request the block's own sentence for it.
  // With notKept set, a result the server did not keep is a failure too.
  async function prepAsk(to, planet, reply, found, failed, notKept, signal) {
    const body = new URLSearchParams(new FormData(formEl()));
    if (planet) body.set("planet", planet);
    try {
      const html = await inTurn(to, body, signal);
      const doc = new DOMParser().parseFromString(html, "text/html").getElementById(reply);
      const message = doc && doc.querySelector(".message--error p");
      if (message) return sentence(message);
      const result = doc && doc.querySelector(found);
      if (!result) return failed;
      return notKept && !result.hasAttribute("data-kept") ? notKept : "";
    } catch {
      return signal.aborted ? "" : failed;
    }
  }

  // A message's sentence, without its "Error:" label, as nodes, so a link in
  // it stays one. The reply is Foreman's own page, whose templates escaped the game's words.
  function sentence(p) {
    const copy = document.importNode(p, true);
    copy.querySelectorAll("strong").forEach((s) => s.remove());
    const first = copy.firstChild;
    if (first && first.nodeType === Node.TEXT_NODE) first.textContent = first.textContent.trimStart();
    const out = document.createDocumentFragment();
    out.append(...copy.childNodes);
    return out;
  }

  return { endPrep };
};
