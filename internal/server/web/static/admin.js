// doorman admin: confirm dialogs, live Markdown preview and image uploads.
"use strict";

document.addEventListener("submit", (e) => {
  const msg = e.target.dataset && e.target.dataset.confirm;
  if (msg && !window.confirm(msg)) e.preventDefault();
});

const body = document.getElementById("body");
const preview = document.getElementById("preview");

if (body && preview) {
  // Live preview, rendered by the server so it matches the gate page exactly.
  let timer = null;
  let seq = 0;
  const refresh = async () => {
    const mine = ++seq;
    const form = new FormData();
    form.append("body", body.value);
    try {
      const res = await fetch("/render", { method: "POST", body: form });
      if (res.ok && mine === seq) preview.innerHTML = await res.text();
    } catch (_) { /* keep the last good preview */ }
  };
  body.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(refresh, 250);
  });
  refresh();

  // Image upload: button, paste and drag-and-drop all end up here.
  const status = document.getElementById("upload-status");
  const defaultHint = status.textContent;
  const fileInput = document.getElementById("image-file");
  const insertButton = document.getElementById("insert-image");

  const setStatus = (text, isError) => {
    status.textContent = text;
    status.classList.toggle("err", !!isError);
  };

  const insertAtCursor = (text) => {
    const start = body.selectionStart;
    const end = body.selectionEnd;
    body.setRangeText(text, start, end, "end");
    body.dispatchEvent(new Event("input"));
    return start;
  };

  const upload = async (file) => {
    const tag = Math.random().toString(36).slice(2, 7); // keeps concurrent placeholders distinct
    const placeholder = `![Uploading ${file.name || "image"} (${tag})…]()`;
    const before = body.value.slice(0, body.selectionStart).endsWith("\n") || body.selectionStart === 0 ? "" : "\n";
    insertAtCursor(before + placeholder + "\n");
    setStatus(`Uploading ${file.name || "image"}…`);

    const form = new FormData();
    form.append("file", file);
    let result;
    try {
      const res = await fetch("/uploads", { method: "POST", body: form });
      result = await res.json().catch(() => ({ error: `Upload failed (${res.status})` }));
      if (!res.ok && !result.error) result.error = `Upload failed (${res.status})`;
    } catch (_) {
      result = { error: "Upload failed: could not reach doorman." };
    }

    const replacement = result.url ? `![](${result.url})` : "";
    const idx = body.value.indexOf(placeholder);
    if (idx !== -1) {
      const end = idx + placeholder.length + (replacement ? 0 : 1); // drop the newline too on failure
      body.setRangeText(replacement, idx, end, "preserve");
      body.dispatchEvent(new Event("input"));
    }
    if (result.error) setStatus(result.error, true);
    else setStatus(defaultHint);
  };

  insertButton.addEventListener("click", () => fileInput.click());
  fileInput.addEventListener("change", () => {
    for (const f of fileInput.files) upload(f);
    fileInput.value = "";
  });

  body.addEventListener("paste", (e) => {
    const files = [...(e.clipboardData ? e.clipboardData.files : [])].filter((f) => f.type.startsWith("image/"));
    if (files.length === 0) return;
    e.preventDefault();
    files.forEach(upload);
  });

  body.addEventListener("dragover", (e) => {
    if ([...e.dataTransfer.types].includes("Files")) {
      e.preventDefault();
      body.classList.add("dragover");
    }
  });
  body.addEventListener("dragleave", () => body.classList.remove("dragover"));
  body.addEventListener("drop", (e) => {
    body.classList.remove("dragover");
    const files = [...e.dataTransfer.files];
    if (files.length === 0) return;
    e.preventDefault();
    body.focus();
    files.forEach(upload);
  });
}
