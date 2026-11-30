import { h, icon } from "./dom.js";

const DURATION_MS = 4000;
export const NOTICE_MS = 8000;
let region = null;

function toasts() {
  if (!region?.isConnected) {
    region = h("div", {
      class: "toasts",
      role: "status",
      "aria-live": "polite",
    });
    document.body.append(region);
  }
  return region;
}

export function toast(text, kind = "info") {
  const el = h("p", { class: `toast toast-${kind}` }, text);
  toasts().append(el);
  setTimeout(() => el.remove(), DURATION_MS);
}

// A toast that stays a little longer and has its own Dismiss button.
export function notice(text) {
  const el = h(
    "p",
    { class: "toast toast-info toast-notice" },
    h("span", {}, text),
    h(
      "button",
      {
        type: "button",
        class: "toast-dismiss",
        "aria-label": "Dismiss",
        title: "Dismiss",
        onClick: () => el.remove(),
      },
      icon("close"),
    ),
  );
  toasts().append(el);
  setTimeout(() => el.remove(), NOTICE_MS);
}
