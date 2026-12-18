// The merge check's badge in the toolbar: when the server last looked for
// merged pull requests and a countdown to the next look.
import { h, icon, tip as tipEl } from "../lib/dom.js";
import { clockTime, formatDay, t } from "../lib/i18n.js";
import { isClosed } from "../lib/review.js";

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

// How long ago `ms` milliseconds was, coarsely: "just now", "3 min ago", "2 h ago", "4 d ago".
export function agoText(ms) {
  if (ms < MINUTE) return t("time.justNow");
  if (ms < HOUR) return t("time.minAgo", { n: Math.floor(ms / MINUTE) });
  if (ms < DAY) return t("time.hAgo", { n: Math.floor(ms / HOUR) });
  return t("time.dAgo", { n: Math.floor(ms / DAY) });
}

// The time left, rounded up to the second: "4:05", or "1:02:03" past an hour.
export function countdown(ms) {
  const s = Math.max(0, Math.ceil(ms / SECOND));
  const hours = Math.floor(s / 3600);
  const pad = (n) => String(n).padStart(2, "0");
  const rest = `${pad(Math.floor((s % 3600) / 60))}:${pad(s % 60)}`;
  return hours ? `${hours}:${rest}` : rest.replace(/^0/, "");
}

// A local clock time, with the date when it is not today.
export function localTime(at, now = new Date()) {
  const time = clockTime(at);
  if (at.toDateString() === now.toDateString()) return time;
  return t("time.dayTime", {
    day: formatDay(at, { month: "short", day: "numeric" }),
    time,
  });
}

// What the merge-checker tip says about `repo` at `now`: its state
// (checked | due | never | unreadable) and one or two lines.
export function checkTip(repo, now = new Date()) {
  if (isClosed(repo))
    return { state: "never", lines: [t("check.notApproved")] };
  if (repo?.readStatus === "unreadable")
    return {
      state: "unreadable",
      lines: [t("check.unreadable")],
    };
  if (repo?.readStatus === "no_url")
    return {
      state: "never",
      lines: [t("check.noUrl")],
    };
  if (!repo?.lastCheckAt || !repo?.nextCheckAt)
    return {
      state: "never",
      lines: [t("check.never")],
    };
  const last = new Date(repo.lastCheckAt);
  const left = new Date(repo.nextCheckAt) - now;
  const scanned = t("check.last", {
    at: localTime(last, now),
    ago: agoText(now - last),
  });
  if (left <= 0) return { state: "due", lines: [scanned, t("check.due")] };
  return {
    state: "checked",
    lines: [scanned, t("check.next", { left: countdown(left) })],
  };
}

// The board's merge-checker icon for `repo`; its tip text updates in place
// every second while the countdown runs and the tab is visible.
// → { el, stop }; stop ends the timer for good.
export function mergeCheckBadge(
  repo,
  {
    now = () => new Date(),
    every = (fn, ms) => setInterval(fn, ms),
    cancel = (id) => clearInterval(id),
    doc = globalThis.document,
  } = {},
) {
  const id = `check-tip-${repo?.hash ?? "none"}`;
  const lines = [0, 1].map(() => h("span", { class: "check-line" }));
  const tip = tipEl(lines, { id });
  const el = h(
    "span",
    {
      class: "icon-button check-badge",
      tabindex: "0",
      role: "img",
      "aria-label": t("check.label"),
      "aria-describedby": id,
    },
    icon("merge"),
    tip,
  );
  let timer = null;
  let stopped = false;
  const halt = () => {
    if (timer !== null) cancel(timer);
    timer = null;
  };
  const paint = () => {
    const tipNow = checkTip(repo, now());
    el.className = `icon-button check-badge check-${tipNow.state}`;
    lines.forEach((line, i) => {
      line.textContent = tipNow.lines[i] ?? "";
      line.hidden = i >= tipNow.lines.length;
    });
    // Once due, the times only change when a refetch redraws the board.
    if (tipNow.state !== "checked") halt();
    return tipNow.state;
  };
  const start = () => {
    halt();
    if (stopped || doc?.hidden) return;
    if (paint() === "checked") timer = every(paint, SECOND);
  };
  const onVisibility = () => (doc.hidden ? halt() : start());
  paint();
  start();
  doc?.addEventListener?.("visibilitychange", onVisibility);
  return {
    el,
    stop() {
      stopped = true;
      halt();
      doc?.removeEventListener?.("visibilitychange", onVisibility);
    },
    running: () => timer !== null,
  };
}
