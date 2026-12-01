// Copy buttons (SPEC 3.2, 5.6). Browsers give the Clipboard API only on HTTPS
// or localhost, so a button shows only where it works; elsewhere the text is
// plain text to select. A button carries its text in data-copy, or names a
// field to read in data-copy-from; data-done names the element that says it
// was copied, "copy-done" when absent.
(() => {
  "use strict";
  if (!window.isSecureContext || !navigator.clipboard?.writeText) return;
  // Again for each button a swap brings in (foremanEach, text.js).
  window.foremanEach("button[data-copy], button[data-copy-from]", (button) => {
    const done = document.getElementById(button.dataset.done || "copy-done");
    if (!done) return;
    button.hidden = false;
    button.addEventListener("click", async () => {
      const field = button.dataset.copyFrom && document.getElementById(button.dataset.copyFrom);
      try {
        await navigator.clipboard.writeText(field ? field.value : button.dataset.copy);
      } catch (_) {
        return;
      }
      done.hidden = false;
      window.foremanSay(done.textContent);
    });
  });
})();
