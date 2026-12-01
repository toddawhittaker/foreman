// A schedule that was never saved starts on the viewer's own time zone, not
// UTC (DESIGN 8.15). The server cannot know the browser's zone, so the page
// marks the select and this picks the zone when the list has it. A saved or
// refused form is not marked and keeps its zone; without script UTC stays.
// Per select, so a form swapped in place is set up again (foremanEach, text.js).
(() => {
  "use strict";
  let zone = "";
  try {
    zone = Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch (e) {
    return;
  }
  window.foremanEach("#schedule-zone[data-viewer-zone]", (select) => {
    const option = Array.from(select.options).find((o) => o.value === zone);
    if (option) select.value = option.value;
  });
})();
