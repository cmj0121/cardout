// Toasts: short messages stacked in one live region, each with a Dismiss button
// and a countdown that pauses on hover and focus.
import { h, icon, iconAction } from "./dom.js";
import { t } from "./i18n.js";

export const TOAST_MS = 4000;
export const NOTICE_MS = 8000;
// How long a dismissed toast stays for its exit; the CSS exit is shorter.
export const LEAVE_MS = 200;
const ICONS = {
  success: "check",
  info: "info",
  warning: "warning",
  error: "alert",
};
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

// One toast on the top-right stack, closed after ms. The countdown pauses
// while the pointer is over it or focus is in it, and resumes with what was
// left. → close(), which its Dismiss button also runs.
function show(text, kind, ms) {
  const tone = Object.hasOwn(ICONS, kind) ? kind : "info";
  const holds = new Set();
  let left = ms;
  let since = 0;
  let timer = null;
  let gone = false;

  const close = () => {
    if (gone) return;
    gone = true;
    clearTimeout(timer);
    el.dataset.leaving = "";
    setTimeout(() => el.remove(), LEAVE_MS);
  };
  const run = () => {
    since = Date.now();
    timer = setTimeout(close, left);
  };
  const hold = (why) => () => {
    if (gone || holds.has(why)) return;
    holds.add(why);
    if (holds.size > 1) return;
    clearTimeout(timer);
    left = Math.max(0, left - (Date.now() - since));
  };
  const free = (why) => () => {
    if (gone || !holds.delete(why) || holds.size > 0) return;
    run();
  };

  const el = h(
    "div",
    {
      class: `toast toast-${tone}`,
      onMouseenter: hold("pointer"),
      onMouseleave: free("pointer"),
      onFocusin: hold("focus"),
      onFocusout: free("focus"),
    },
    h("span", { class: "toast-icon" }, icon(ICONS[tone])),
    h("p", { class: "toast-text" }, text),
    iconAction("button", {
      name: "close",
      label: t("toast.dismiss"),
      className: "toast-dismiss",
      onClick: close,
    }),
  );
  toasts().append(el);
  run();
  return close;
}

// kind is success, info, warning or error; anything else shows as info.
export function toast(text, kind = "info") {
  return show(text, kind, TOAST_MS);
}

// A toast that stays twice as long, for news worth reading twice.
export function notice(text) {
  return show(text, "info", NOTICE_MS);
}
