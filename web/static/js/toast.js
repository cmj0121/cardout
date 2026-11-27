import { h } from "./dom.js";

const DURATION_MS = 4000;
let region = null;

export function toast(text, kind = "info") {
  if (!region?.isConnected) {
    region = h("div", {
      class: "toasts",
      role: "status",
      "aria-live": "polite",
    });
    document.body.append(region);
  }
  const el = h("p", { class: `toast toast-${kind}` }, text);
  region.append(el);
  setTimeout(() => el.remove(), DURATION_MS);
}
