// Shows each <time datetime="..."> in the browser's time zone, followed by
// how long ago it was, refreshed every minute. Without this script the page
// keeps the UTC text the server wrote (DESIGN 9). Durations such as the
// uptime are left alone. A time inside visually hidden text (part of a
// control's spoken name) or inside a button's label gets the local time
// only: relative text there would go stale and make the name long. A
// button whose time is the point of it, such as the next scheduled restart,
// asks for the age with data-age; it is refreshed with the rest. A time
// still to come reads forward ("in 7 hours"). A time marked data-clock shows
// the clock alone, with the full time in its title; one marked data-day the
// date alone.
(function () {
  "use strict";

  var lang = document.documentElement.lang;
  var ages = [];

  var absolute = /^\d{4}-\d\d-\d\dT/;
  var steps = [
    ["second", 60],
    ["minute", 60],
    ["hour", 24],
    ["day", 30],
    ["month", 12],
    ["year", Infinity],
  ];

  function relative(date) {
    var rtf = new Intl.RelativeTimeFormat(lang, { numeric: "auto" });
    var amount = (date.getTime() - Date.now()) / 1000;
    for (var i = 0; i < steps.length; i++) {
      if (Math.abs(amount) < steps[i][1] || steps[i][1] === Infinity) {
        return rtf.format(Math.round(amount), steps[i][0]);
      }
      amount /= steps[i][1];
    }
  }

  function localize(el) {
    var iso = el.getAttribute("datetime");
    if (el.dataset.local || !iso || !absolute.test(iso)) {
      return;
    }
    var date = new Date(iso);
    if (isNaN(date.getTime())) {
      return;
    }
    // A day alone, such as a mod's last release, shows the date only.
    if (el.hasAttribute("data-day")) {
      el.textContent = new Intl.DateTimeFormat(lang, { day: "numeric", month: "short", year: "numeric" }).format(date);
      el.dataset.local = "true";
      return;
    }
    var withSeconds = /:\d\d:\d\d/.test(el.textContent);
    // The year is left out for a date in the current year, to keep the line short.
    var dayOptions = { month: "short", day: "numeric" };
    if (date.getFullYear() !== new Date().getFullYear()) {
      dayOptions.year = "numeric";
    }
    var day = new Intl.DateTimeFormat(lang, dayOptions).format(date);
    var clockParts = new Intl.DateTimeFormat(lang, {
      hour: "numeric",
      minute: "2-digit",
      second: withSeconds ? "2-digit" : undefined,
      timeZoneName: "short",
    }).formatToParts(date);
    var clock = clockParts
      .filter(function (p) {
        return p.type !== "timeZoneName";
      })
      .map(function (p) {
        return p.value;
      })
      .join("")
      .trim();
    var zone = document.createElement("span");
    zone.className = "nowrap";
    zone.textContent = clockParts.filter(function (p) {
      return p.type === "timeZoneName";
    })[0].value;

    var zoneName = zone.textContent;
    // A chat line shows its clock alone; the title gives the full time
    // (DESIGN 8.14).
    if (el.hasAttribute("data-clock")) {
      el.textContent = clock;
      el.title = day + " " + clock + " " + zoneName;
      el.dataset.local = "true";
      return;
    }

    // The date, the clock and the zone each stay on one line, and the zone,
    // such as "GMT+5:45", may take a line of its own (DESIGN 8.3). A table
    // cell already holds the date and the clock in .nowrap spans.
    var parts = el.querySelectorAll(":scope > .nowrap");
    var dayNode = day;
    var clockNode = clock;
    if (parts.length === 2) {
      parts[0].textContent = day;
      parts[1].textContent = clock;
      dayNode = parts[0];
      clockNode = parts[1];
    }
    // Some languages, such as Chinese, put the zone before the clock.
    var order = clockParts[0].type === "timeZoneName" ? [dayNode, zone, clockNode] : [dayNode, clockNode, zone];
    el.replaceChildren(order[0], " ", order[1], " ", order[2]);
    el.dataset.local = "true";
    if (el.closest(".visually-hidden") || (el.closest(".button") && !el.hasAttribute("data-age"))) {
      return;
    }
    var age = document.createElement("span");
    age.textContent = " (" + relative(date) + ")";
    ages.push({ date: date, el: age, plain: false });
    if (el.hasAttribute("data-age-only")) {
      // The full text and the age alone are both written; the style sheet
      // shows one, by the width of the panel (DESIGN 8.2).
      var full = document.createElement("span");
      full.className = "time-full";
      full.append.apply(full, el.childNodes);
      // The space before the age sits outside its span, so a style sheet
      // can keep the age on one line and still break before it.
      age.textContent = "(" + relative(date) + ")";
      ages[ages.length - 1].bare = true;
      full.append(" ", age);
      var short = document.createElement("span");
      short.className = "time-short";
      short.textContent = relative(date);
      ages.push({ date: date, el: short, plain: true });
      el.replaceChildren(short, full);
      return;
    }
    el.append(age);
  }

  function refresh() {
    ages = ages.filter(function (a) {
      return a.el.isConnected;
    });
    ages.forEach(function (a) {
      a.el.textContent = a.plain ? relative(a.date) : (a.bare ? "(" : " (") + relative(a.date) + ")";
    });
  }

  // A time already shown in local time is skipped (data-local), so calling
  // this again on the same element is harmless.
  function run(root) {
    root.querySelectorAll("time[datetime]").forEach(localize);
  }

  // Lets a script put a region in local time before a screen reader reads it,
  // without waiting for the page to settle.
  window.foremanTimes = { run: run };

  run(document);
  setInterval(refresh, 60000);
  // On the swap, in the same task, so no frame shows a redraw's time in the
  // server's shorter words: the local words would push the lines after it
  // down a frame later (DESIGN 8.11, "nothing moves"). htmx fires the swap
  // event on each element it put in, an out-of-band one too, so only that
  // element is looked through; anything else, such as a text node or an
  // element no longer in the page, has the whole page looked through.
  document.addEventListener("htmx:afterSwap", function (e) {
    var el = e.target;
    if (!(el instanceof Element) || !el.isConnected) {
      run(document);
      return;
    }
    if (el.matches("time[datetime]")) {
      localize(el);
    }
    run(el);
  });
  // The settle catches anything a swap's settle step adds. For a new element
  // with the same id as an old one, htmx shows the old element's class and
  // style (its attributesToSettle) through the swap and puts the new ones
  // back at the settle, after the swap run above. No <time> has an id, so
  // none is rewritten after it is shown in local time; keep it that way.
  document.addEventListener("htmx:afterSettle", function () {
    run(document);
  });
})();
