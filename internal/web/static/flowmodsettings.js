// Step 3 of the guided Generate (SPEC 5.6): saving the mod settings can take
// a game run, so once the form is sent its save button is busy, never
// disabled, so it keeps focus and a second press sends nothing
// (window.foremanBusy, swap.js), and a status line says the save is under way
// (SPEC 17.19). A page brought back from the back-forward cache, or one whose
// load was stopped, is ready again.
(() => {
  "use strict";
  const status = document.getElementById("flow-modsettings-saving");
  if (!status) return;
  const buttons = () => document.querySelectorAll("#mod-settings-form button[type=submit]");
  document.addEventListener("submit", (e) => {
    if (e.defaultPrevented || !e.target.closest("#mod-settings-form")) return;
    // The button that reads the form saves nothing.
    if (e.target.querySelector("#mod-settings-wait")) return;
    // After the submit, so the button's own press still sends the form.
    setTimeout(() => {
      buttons().forEach((b) => window.foremanBusy(b, true));
      status.textContent = status.dataset.text;
    }, 0);
  });
  const ready = () => {
    buttons().forEach((b) => window.foremanBusy(b, false));
    status.textContent = "";
  };
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) ready();
  });
  // A stopped load (Esc, the Stop button) leaves this page live, so it is
  // ready again too; without the Navigation API it stays busy.
  if (window.navigation) window.navigation.addEventListener("navigateerror", ready);
})();
