// What changed on the board while its tab was hidden, and the opt-in browser
// Notification for changes that arrive then. The board keeps its last draw
// while hidden, so on return the cards glide from where the user left them.

const NOTIFY_KEY = "cardout.notify";

// The cards in `after` that changed column since `before`, are new to it, or
// left it: { moved, added, removed }, each a list of card keys.
export function awaySummary(before, after) {
  const was = new Map(before.map((c) => [c.key, c.status]));
  const now = new Set(after.map((c) => c.key));
  const moved = [];
  const added = [];
  for (const c of after) {
    if (!was.has(c.key)) added.push(c.key);
    else if (was.get(c.key) !== c.status) moved.push(c.key);
  }
  const removed = before.map((c) => c.key).filter((k) => !now.has(k));
  return { moved, added, removed };
}

const count = (n, one, many) => `${n} ${n === 1 ? one : many}`;

// "3 cards moved and 1 new card while you were away", or "" when nothing did.
export function awayText({ moved, added, removed }) {
  const parts = [
    moved.length && count(moved.length, "card moved", "cards moved"),
    added.length && count(added.length, "new card", "new cards"),
    removed.length &&
      count(removed.length, "card left the board", "cards left the board"),
  ].filter(Boolean);
  if (parts.length === 0) return "";
  const list =
    parts.length === 1
      ? parts[0]
      : `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}`;
  return `${list} while you were away`;
}

// Remembers the cards on screen when the tab hides; the first seen() once it
// is visible again → the summary since then, or null when nothing changed or
// the board now shows another repo.
export function awayTracker(doc = globalThis.document) {
  let last = null;
  let left = null;
  const onVisibility = () => {
    if (doc.visibilityState === "hidden") left ??= last;
  };
  doc.addEventListener("visibilitychange", onVisibility);
  return {
    seen(repo, cards) {
      last = { repo, cards: cards.map(({ key, status }) => ({ key, status })) };
      if (!left || doc.visibilityState === "hidden") return null;
      const was = left;
      left = null;
      if (was.repo !== repo) return null;
      const s = awaySummary(was.cards, last.cards);
      return s.moved.length + s.added.length + s.removed.length ? s : null;
    },
    stop: () => doc.removeEventListener("visibilitychange", onVisibility),
  };
}

// Runs fn on each onChange while the tab is visible; changes while it is
// hidden collapse into one fn when it shows again.
export function deferHidden(fn, doc = globalThis.document) {
  let missed = false;
  const onVisibility = () => {
    if (doc.visibilityState === "hidden" || !missed) return;
    missed = false;
    fn();
  };
  doc.addEventListener("visibilitychange", onVisibility);
  return {
    onChange() {
      if (doc.visibilityState === "hidden") missed = true;
      else fn();
    },
    stop: () => doc.removeEventListener("visibilitychange", onVisibility),
  };
}

function stored(win) {
  try {
    return win.localStorage?.getItem(NOTIFY_KEY) === "on";
  } catch {
    return false;
  }
}

function store(win, on) {
  try {
    if (on) win.localStorage?.setItem(NOTIFY_KEY, "on");
    else win.localStorage?.removeItem(NOTIFY_KEY);
  } catch {
    // Storage blocked: the choice lasts only until the page reloads.
  }
}

// "unsupported" | "denied" | "on" | "off". Only "on" sends Notifications;
// reading it never asks the browser for permission.
export function notifyState(win = globalThis) {
  const N = win.Notification;
  if (typeof N !== "function") return "unsupported";
  if (N.permission === "denied") return "denied";
  return N.permission === "granted" && stored(win) ? "on" : "off";
}

// The user's click on the board's toggle: asks for permission (only here) and
// turns notifications on when granted. → the new notifyState.
export async function enableNotify(win = globalThis) {
  const N = win.Notification;
  if (typeof N !== "function") return "unsupported";
  let permission = N.permission;
  if (permission === "default") {
    try {
      permission = await N.requestPermission();
    } catch {
      permission = N.permission;
    }
  }
  store(win, permission === "granted");
  return notifyState(win);
}

export function disableNotify(win = globalThis) {
  store(win, false);
  return notifyState(win);
}

// One Notification per hidden spell when changes arrive and notifications
// are on; subscribe(fn) is api.subscribe. → stop.
export function backgroundNotifier({
  subscribe,
  doc = globalThis.document,
  win = globalThis,
}) {
  let sent = false;
  const onVisibility = () => {
    if (doc.visibilityState !== "hidden") sent = false;
  };
  const onChange = () => {
    if (sent || doc.visibilityState !== "hidden") return;
    if (notifyState(win) !== "on") return;
    sent = true;
    try {
      new win.Notification("CardOut", {
        body: "The board changed while this tab was hidden",
        tag: "cardout-away",
      });
    } catch {
      // Some browsers only notify through a service worker; the board's
      // notice on return still tells what changed.
    }
  };
  doc.addEventListener("visibilitychange", onVisibility);
  const unsubscribe = subscribe(onChange);
  return () => {
    unsubscribe();
    doc.removeEventListener("visibilitychange", onVisibility);
  };
}
