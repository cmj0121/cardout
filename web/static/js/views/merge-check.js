import { h, icon } from "../dom.js";

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

// How long ago `ms` milliseconds was, coarsely: "just now", "3 min ago", "2 h ago", "4 d ago".
export function agoText(ms) {
  if (ms < MINUTE) return "just now";
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)} min ago`;
  if (ms < DAY) return `${Math.floor(ms / HOUR)} h ago`;
  return `${Math.floor(ms / DAY)} d ago`;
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
  const time = at.toLocaleTimeString("en", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  if (at.toDateString() === now.toDateString()) return time;
  return `${at.toLocaleDateString("en", { month: "short", day: "numeric" })}, ${time}`;
}

// What the merge-checker tip says about `repo` at `now`: its state
// (checked | due | never | unreadable) and one or two lines.
export function checkTip(repo, now = new Date()) {
  if (repo?.readStatus === "unreadable")
    return {
      state: "unreadable",
      lines: ["The server cannot read this repository, so merge checks wait"],
    };
  if (repo?.readStatus === "no_url")
    return {
      state: "never",
      lines: ["No merge checks: the repository has no URL"],
    };
  if (!repo?.lastCheckAt || !repo?.nextCheckAt)
    return {
      state: "never",
      lines: ["The server has not checked this repository yet"],
    };
  const last = new Date(repo.lastCheckAt);
  const left = new Date(repo.nextCheckAt) - now;
  const scanned = `Last scan ${localTime(last, now)} (${agoText(now - last)})`;
  if (left <= 0)
    return { state: "due", lines: [scanned, "The next check is due now"] };
  return {
    state: "checked",
    lines: [scanned, `Next check in ${countdown(left)}`],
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
  const tip = h("span", { class: "check-tip", role: "tooltip", id }, ...lines);
  const el = h(
    "span",
    {
      class: "icon-button check-badge",
      tabindex: "0",
      role: "img",
      "aria-label": "Merge checker",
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
    const t = checkTip(repo, now());
    el.className = `icon-button check-badge check-${t.state}`;
    lines.forEach((line, i) => {
      line.textContent = t.lines[i] ?? "";
      line.hidden = i >= t.lines.length;
    });
    // Once due, the times only change when a refetch redraws the board.
    if (t.state !== "checked") halt();
    return t.state;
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
