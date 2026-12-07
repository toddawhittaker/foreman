// Makes each [data-dropzone] field also a drop target (DESIGN 7.10). The
// native file input stays the control: it is stretched over the zone, so a
// click or Enter or Space opens the picker as before. A wrong type, a file
// over the limit or several files are refused here before uploading; the
// server still checks everything (SPEC 14.6). Without script the field is
// the plain labelled file input.
// A form that posts its file in the background (swap.js) shows the upload's
// progress over the zone, where nothing else moves, because the browser
// shows its own only for a plain post. A screen reader hears the start and
// each quarter, not every step.
document.addEventListener("DOMContentLoaded", () => {
  const zones = () => document.querySelectorAll("[data-dropzone]");

  // Text from the page's #i18n block, with {name} placeholders filled in.
  const t = window.foremanText;

  // A size in the server's words and 1024-based units, as the limits are: "512 B", "1.5 MB".
  function size(n) {
    const units = ["common.bytes.b", "common.bytes.kb", "common.bytes.mb", "common.bytes.gb"];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
    const digits = i ? 1 : 0;
    const num = new Intl.NumberFormat(document.documentElement.lang || undefined,
      { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false }).format(n);
    return t(units[i], { n: num });
  }

  // A drag anywhere on the page marks every zone, not by colour alone: the
  // border and the prompt's words change.
  let depth = 0;
  const marking = (on) => zones().forEach((z) => z.classList.toggle("dropzone--page", on));
  const hasFiles = (e) => e.dataTransfer && Array.from(e.dataTransfer.types).some((type) => type.toLowerCase() === "files");
  document.addEventListener("dragenter", (e) => { if (hasFiles(e)) { depth++; marking(true); } });
  document.addEventListener("dragleave", (e) => { if (hasFiles(e) && --depth <= 0) { depth = 0; marking(false); } });
  // A file dropped beside a zone must not open in place of the page.
  document.addEventListener("dragover", (e) => { if (hasFiles(e)) e.preventDefault(); });
  document.addEventListener("drop", (e) => {
    depth = 0;
    marking(false);
    if (hasFiles(e)) e.preventDefault();
  });

  // A share as the page's language writes it: "45%", "45 %".
  const percent = new Intl.NumberFormat(document.documentElement.lang || undefined, { style: "percent", maximumFractionDigits: 0 });

  function enhance(zone) {
    const input = zone.querySelector('input[type="file"]');
    const prompt = zone.querySelector(".dropzone__prompt");
    const chosen = zone.querySelector(".dropzone__chosen");
    const fileText = zone.querySelector(".dropzone__file");
    const clear = zone.querySelector(".dropzone__clear");
    const error = document.getElementById(input.id + "-client-error");
    const accept = zone.dataset.accept.toLowerCase();
    const serverError = document.getElementById(input.id + "-error");
    let describedBy = input.getAttribute("aria-describedby") || "";
    let serverInvalid = input.getAttribute("aria-invalid") === "true";

    // A new file answers the server's last refusal, so its error goes.
    function dropServerError() {
      if (!serverError) return;
      serverError.hidden = true;
      describedBy = describedBy.split(" ").filter((id) => id !== serverError.id).join(" ");
      serverInvalid = false;
    }
    zone.classList.add("dropzone--on");
    prompt.hidden = false;

    // Over the area, so showing it moves nothing; it also keeps a click
    // during the upload from opening the picker.
    const sending = document.createElement("div");
    sending.className = "dropzone__sending";
    sending.hidden = true;
    sending.innerHTML = '<p class="dropzone__sending-text"></p><p class="dropzone__meter"><progress max="100" value="0"></progress><span class="dropzone__percent" aria-hidden="true"></span></p>';
    const sendingText = sending.querySelector(".dropzone__sending-text");
    const bar = sending.querySelector("progress");
    const shown = sending.querySelector(".dropzone__percent");
    sendingText.id = input.id + "-sending";
    bar.setAttribute("aria-labelledby", sendingText.id);
    input.parentElement.append(sending);

    // The words that refuse these files, or "".
    function refusal(files) {
      if (files.length !== 1) return zone.dataset.single;
      const f = files[0];
      if (!f.name.toLowerCase().endsWith(accept)) return t("common.dropzone.wrong_type", { file: f.name, types: zone.dataset.accept });
      if (f.size > Number(zone.dataset.maxBytes)) return t("common.dropzone.too_big", { file: f.name, limit: zone.dataset.limit });
      return "";
    }

    function showError(text) {
      error.hidden = text === "";
      error.querySelector("span").textContent = text;
      const ids = [describedBy, text ? error.id : ""].filter((s) => s).join(" ");
      input.setAttribute("aria-describedby", ids);
      if (text || serverInvalid) input.setAttribute("aria-invalid", "true");
      else input.removeAttribute("aria-invalid");
      if (text) window.foremanSay(text);
    }

    function showChosen() {
      const f = input.files[0];
      chosen.hidden = !f;
      zone.classList.toggle("dropzone--chosen", !!f);
      fileText.textContent = f ? t("common.dropzone.chosen", { file: f.name, size: size(f.size) }) : "";
    }

    // Capture runs before the page's own listeners, so a refused file never
    // reaches them.
    zone.addEventListener("change", (e) => {
      if (e.target !== input) return;
      if (input.files.length) dropServerError();
      const said = input.files.length ? refusal(input.files) : "";
      if (said) {
        e.stopPropagation();
        input.value = "";
      }
      showError(said);
      showChosen();
    }, true);

    zone.addEventListener("dragover", (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      zone.classList.add("dropzone--over");
    });
    zone.addEventListener("dragleave", (e) => {
      if (!zone.contains(e.relatedTarget)) zone.classList.remove("dropzone--over");
    });
    zone.addEventListener("drop", (e) => {
      zone.classList.remove("dropzone--over");
      if (!hasFiles(e)) return;
      e.preventDefault();
      e.stopPropagation();
      depth = 0;
      marking(false);
      // The file being sent stays the zone's until its answer comes.
      if (input.disabled) return;
      dropServerError();
      const said = refusal(e.dataTransfer.files);
      if (said) {
        // An earlier good choice must never upload behind a refusal.
        input.value = "";
        showChosen();
        showError(said);
        return;
      }
      input.files = e.dataTransfer.files;
      input.dispatchEvent(new Event("change", { bubbles: true }));
      input.focus();
    });

    // Held while the file uploads: aria-disabled, so it keeps focus and is
    // still read, and a press then does nothing (DESIGN 7.1).
    clear.addEventListener("click", () => {
      if (clear.getAttribute("aria-disabled") === "true") return;
      input.value = "";
      input.dispatchEvent(new Event("change", { bubbles: true }));
      input.focus();
      window.foremanSay(zone.dataset.cleared);
    });

    // The upload of xhr, from its first byte to the answer. The field and
    // its Clear take nothing new meanwhile, from the keyboard either.
    function start(xhr) {
      const file = input.files[0].name;
      let said = 0;
      const show = (share) => {
        bar.value = share;
        shown.textContent = percent.format(share / 100);
      };
      sendingText.textContent = t("common.dropzone.uploading", { file });
      show(0);
      sending.hidden = false;
      zone.classList.add("dropzone--sending");
      input.disabled = true;
      clear.setAttribute("aria-disabled", "true");
      window.foremanSay(sendingText.textContent);
      xhr.upload.addEventListener("progress", (e) => {
        if (!e.lengthComputable || !e.total) return;
        const share = Math.min(100, Math.floor((e.loaded / e.total) * 100));
        show(share);
        const quarter = Math.floor(share / 25) * 25;
        if (quarter > said && quarter < 100) {
          said = quarter;
          window.foremanSay(t("common.dropzone.uploaded_share", { percent: percent.format(quarter / 100) }));
        }
      });
      // Sent; the server checks the file before it answers.
      xhr.upload.addEventListener("load", () => {
        show(100);
        sendingText.textContent = t("common.dropzone.checking", { file });
        window.foremanSay(sendingText.textContent);
      });
      const done = () => {
        sending.hidden = true;
        zone.classList.remove("dropzone--sending");
        input.disabled = false;
        clear.removeAttribute("aria-disabled");
      };
      // An answer that loads another page marks the form (swap.js): the bar
      // stays until that page comes, or until swap.js takes the mark off, as
      // when the browser brings this page back from its back-forward cache or
      // the load is stopped.
      xhr.addEventListener("loadend", () => {
        const form = input.form;
        if (!form.hasAttribute("data-leaving")) return done();
        const left = new MutationObserver(() => {
          if (form.hasAttribute("data-leaving")) return;
          left.disconnect();
          done();
        });
        left.observe(form, { attributes: true, attributeFilter: ["data-leaving"] });
      });
    }

    // htmx fires this on the posting form before it sends; input.form
    // follows form=, as the plan's zip field uses. The upload's own
    // listeners, not htmx's progress events, which also count the answer
    // coming down.
    if (input.form) input.form.addEventListener("htmx:beforeSend", (e) => { if (input.files.length) start(e.detail.xhr); });
  }

  // Each zone once, and again in every part of the page a swap brings in,
  // as a plan's redraw does for a mod's zip.
  window.foremanEach("[data-dropzone]", enhance);
});
