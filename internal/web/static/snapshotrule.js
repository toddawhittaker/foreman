// After "Select all automatic", a snapshot list posts the rule instead of
// one name per automatic snapshot, so a selection of thousands stays under
// the form size limit (SPEC 6.12). Just before the form is read for a post,
// by htmx or by the browser, the boxes the rule covers that are still
// ticked are left out and those unticked are sent as skips; the boxes are
// put back as they were right after. Without script the rule stays out of
// the post and every ticked box is posted by name.
(() => {
  "use strict";
  const forms = new WeakSet();
  window.foremanEach("input[data-rule]", (rule) => {
    const form = rule.form;
    if (!form || forms.has(form)) return;
    forms.add(form);
    // In the capture phase, so it runs before htmx's own click handler on
    // the button reads the form. Enter in a field clicks the default button,
    // so it comes through here too.
    form.addEventListener(
      "click",
      (e) => {
        const button = e.target.closest("button");
        if (button && button.form === form && button.type === "submit") prepare(form);
      },
      true,
    );
  });

  function prepare(form) {
    // A list swapped in place since setup brings its own rule field.
    const rule = form.querySelector("input[data-rule]");
    if (!rule) return;
    rule.disabled = false;
    const left = [];
    const skips = [];
    for (const box of form.querySelectorAll("input[data-ruled]")) {
      if (box.checked && !box.disabled) {
        box.disabled = true;
        left.push(box);
      } else if (!box.checked) {
        const skip = document.createElement("input");
        skip.type = "hidden";
        skip.name = "skip";
        skip.value = box.value;
        form.append(skip);
        skips.push(skip);
      }
    }
    setTimeout(() => {
      rule.disabled = true;
      for (const box of left) box.disabled = false;
      for (const skip of skips) skip.remove();
    });
  }
})();
