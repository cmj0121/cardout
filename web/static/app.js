"use strict";

(async function showVersion() {
  const el = document.getElementById("version");
  try {
    const res = await fetch("/api/version");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const { version, commit } = await res.json();
    if (!version || !commit) throw new Error("incomplete version info");
    el.textContent = `cardout ${version} (${commit})`;
  } catch {
    el.textContent = "cardout version unavailable";
  }
})();
