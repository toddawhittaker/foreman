// Text and speech for the page scripts. foremanText gives a string from the
// page's #i18n block (layout.html): a plural entry is picked by the page's
// language, {name} placeholders are filled in, and numbers are written the
// language's way. foremanSay reads a sentence out through a live region,
// #announcer unless another is named: the region is emptied first and filled
// a moment later, so a sentence the same as the last one is still read, and
// a newer sentence for the same region replaces one still waiting (DESIGN 7.5).
// A sentence said with keep, a result's words, is never replaced unheard: a
// newer one while it waits is read after it, in the same sentence (DESIGN 6,
// "Toasts").
// foremanEach sets up each element a selector finds, now and in every part
// of the page htmx swaps in later, once per element.
(() => {
  "use strict";

  const lang = document.documentElement.lang;
  let strings = null;
  window.foremanText = (key, args = {}) => {
    strings ??= JSON.parse(document.getElementById("i18n").textContent);
    let text = strings[key];
    if (typeof text === "object") text = text[new Intl.PluralRules(lang).select(args.count)] ?? text.other;
    return text.replace(/\{(\w+)\}/g, (_, name) => (typeof args[name] === "number" ? args[name].toLocaleString(lang) : args[name] ?? ""));
  };

  // Each region's sentence still waiting to be read: its words, its timer,
  // and whether it is kept.
  const waiting = new Map();
  window.foremanSay = (said, id = "announcer", keep = false) => {
    const region = document.getElementById(id);
    if (!region) return;
    const before = waiting.get(region);
    if (before) clearTimeout(before.timer);
    waiting.delete(region);
    region.textContent = "";
    if (!said) return;
    if (before && before.keep) {
      said = `${before.said} ${said}`;
      keep = true;
    }
    const timer = setTimeout(() => {
      waiting.delete(region);
      region.textContent = said;
    }, 50);
    waiting.set(region, { said, timer, keep });
  };

  window.foremanEach = (selector, setUp) => {
    const done = new WeakSet();
    const each = (root) => {
      const found = Array.from(root.querySelectorAll(selector));
      if (root.matches && root.matches(selector)) found.unshift(root);
      for (const el of found) {
        if (done.has(el)) continue;
        done.add(el);
        setUp(el);
      }
    };
    each(document);
    document.addEventListener("htmx:load", (e) => {
      if (e.target && e.target.querySelectorAll) each(e.target);
    });
  };
})();

// An object icon (modsettings.ShowModIcons, ShowWikiIcons) that does not
// load turns into its name, its alt text, so the page never shows a broken
// image (SPEC 14.10). This sits here, not in an onerror attribute, so the
// page policy can refuse inline script. An error event does not bubble, so
// the listener catches it on the way down; an image that failed before this
// script ran is found by its state.
(() => {
  "use strict";
  const icon = "img.rt-obj-icon";
  const fallBack = (img) => img.replaceWith(img.alt);
  document.addEventListener("error", (e) => {
    if (e.target instanceof HTMLImageElement && e.target.matches(icon)) fallBack(e.target);
  }, true);
  for (const img of document.querySelectorAll(icon)) {
    if (img.complete && img.naturalWidth === 0) fallBack(img);
  }
})();
