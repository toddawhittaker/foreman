// Step 3 of the guided Generate (SPEC 5.6): saving the mod settings can take
// a game run, so once the form is sent a status line says the save is under
// way (SPEC 17.19). Its pressed button is busy as every plain post's is
// (swap.js). A page brought back from the back-forward cache, or one whose
// load was stopped, is ready again.
(() => {
  "use strict";
  const status = document.getElementById("flow-modsettings-saving");
  if (!status) return;
  document.addEventListener("submit", (e) => {
    if (e.defaultPrevented || !e.target.closest("#mod-settings-form")) return;
    // The button that reads the form saves nothing.
    if (e.target.querySelector("#mod-settings-wait")) return;
    // After the submit, as swap.js marks the button, and only if no script
    // stopped it.
    setTimeout(() => {
      if (!e.defaultPrevented) status.textContent = status.dataset.text;
    }, 0);
  });
  const ready = () => {
    status.textContent = "";
  };
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) ready();
  });
  // A stopped load (Esc, the Stop button) leaves this page live, so it is
  // ready again too.
  if (window.navigation) window.navigation.addEventListener("navigateerror", ready);
})();
