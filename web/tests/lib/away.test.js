// Tests for away.js: what changed while the tab was hidden, and the opt-in
// background notification.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  awaySummary,
  awayText,
  awayTracker,
  backgroundNotifier,
  deferHidden,
  disableNotify,
  enableNotify,
  notifyState,
} from "../../static/js/lib/away.js";

function fakeDocument(state = "visible") {
  const listeners = new Set();
  return {
    visibilityState: state,
    addEventListener: (name, fn) =>
      name === "visibilitychange" && listeners.add(fn),
    removeEventListener: (_, fn) => listeners.delete(fn),
    listeners,
    show(next) {
      this.visibilityState = next;
      for (const fn of [...listeners]) fn();
    },
  };
}

// A window with a Notification stand-in that records what it was asked.
function fakeWindow({
  permission = "default",
  answer = "granted",
  storage,
} = {}) {
  const shown = [];
  const asked = [];
  class Notification {
    static permission = permission;
    static async requestPermission() {
      asked.push(true);
      Notification.permission = answer;
      return answer;
    }
    constructor(title, opts) {
      shown.push({ title, ...opts });
    }
  }
  const data = new Map();
  const localStorage = storage ?? {
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => data.set(k, v),
    removeItem: (k) => data.delete(k),
  };
  return { Notification, localStorage, shown, asked };
}

const cards = (...pairs) => pairs.map(([key, status]) => ({ key, status }));

test("awaySummary lists moved, new and gone cards by key", () => {
  const s = awaySummary(
    cards(["A", "queued"], ["B", "planning"], ["C", "initial"]),
    cards(["A", "planning"], ["B", "planning"], ["D", "initial"]),
  );
  assert.deepEqual(s, { moved: ["A"], added: ["D"], removed: ["C"] });
});

test("awayText summarises the changes in one sentence", () => {
  const none = { moved: [], added: [], removed: [] };
  assert.equal(awayText(none), "");
  assert.equal(
    awayText({ ...none, moved: ["A", "B", "C"] }),
    "3 cards moved while you were away",
  );
  assert.equal(
    awayText({ moved: ["A"], added: ["B"], removed: ["C", "D"] }),
    "1 card moved, 1 new card and 2 cards left the board while you were away",
  );
});

test("tracker: hidden then visible reports the changes once", () => {
  const doc = fakeDocument();
  const away = awayTracker(doc);
  assert.equal(away.seen("R", cards(["A", "queued"], ["B", "queued"])), null);
  doc.show("hidden");
  // A draw while hidden reports nothing and does not move the snapshot.
  assert.equal(away.seen("R", cards(["A", "planning"])), null);
  doc.show("visible");
  assert.deepEqual(
    away.seen(
      "R",
      cards(["A", "planning"], ["B", "verifying"], ["C", "initial"]),
    ),
    { moved: ["A", "B"], added: ["C"], removed: [] },
  );
  assert.equal(away.seen("R", cards(["A", "merged"])), null);
});

test("tracker: no change, another repo or no draw before hiding reports null", () => {
  const doc = fakeDocument();
  const away = awayTracker(doc);
  doc.show("hidden");
  doc.show("visible");
  assert.equal(away.seen("R", cards(["A", "queued"])), null);
  doc.show("hidden");
  doc.show("visible");
  assert.equal(away.seen("R", cards(["A", "queued"])), null);
  doc.show("hidden");
  doc.show("visible");
  assert.equal(away.seen("OTHER", cards(["A", "planning"])), null);
  away.stop();
  assert.equal(doc.listeners.size, 0);
});

test("deferHidden runs at once while visible and once on return after hidden changes", () => {
  const doc = fakeDocument();
  let runs = 0;
  const d = deferHidden(() => runs++, doc);
  d.onChange();
  assert.equal(runs, 1);
  doc.show("hidden");
  d.onChange();
  d.onChange();
  assert.equal(runs, 1);
  doc.show("visible");
  assert.equal(runs, 2);
  doc.show("hidden");
  doc.show("visible");
  assert.equal(runs, 2);
  d.stop();
  assert.equal(doc.listeners.size, 0);
});

test("notifyState never asks for permission and is off until opted in", () => {
  const win = fakeWindow({ permission: "granted" });
  assert.equal(notifyState(win), "off");
  assert.equal(notifyState({}), "unsupported");
  assert.equal(notifyState(fakeWindow({ permission: "denied" })), "denied");
  assert.equal(notifyState(fakeWindow()), "off");
  assert.equal(win.asked.length, 0);
});

test("enableNotify asks only when called, and stays off when denied", async () => {
  const yes = fakeWindow();
  assert.equal(await enableNotify(yes), "on");
  assert.equal(yes.asked.length, 1);
  assert.equal(notifyState(yes), "on");
  assert.equal(disableNotify(yes), "off");

  const no = fakeWindow({ answer: "denied" });
  assert.equal(await enableNotify(no), "denied");
  assert.equal(await enableNotify({}), "unsupported");
});

test("blocked storage keeps the board working, with notifications off", async () => {
  const boom = () => {
    throw new Error("blocked");
  };
  const win = fakeWindow({
    storage: { getItem: boom, setItem: boom, removeItem: boom },
  });
  assert.equal(await enableNotify(win), "off");
  assert.equal(disableNotify(win), "off");
});

function notifierSetup(win) {
  const doc = fakeDocument();
  const subs = new Set();
  const stop = backgroundNotifier({
    subscribe: (fn) => (subs.add(fn), () => subs.delete(fn)),
    doc,
    win,
  });
  const change = () => subs.forEach((fn) => fn());
  return { doc, subs, stop, change };
}

test("background notifier sends one Notification per hidden spell when on", async () => {
  const win = fakeWindow();
  await enableNotify(win);
  const { doc, change, stop, subs } = notifierSetup(win);
  change();
  assert.equal(win.shown.length, 0);
  doc.show("hidden");
  change();
  change();
  assert.equal(win.shown.length, 1);
  assert.equal(win.shown[0].title, "CardOut");
  doc.show("visible");
  doc.show("hidden");
  change();
  assert.equal(win.shown.length, 2);
  stop();
  assert.equal(subs.size, 0);
  assert.equal(doc.listeners.size, 0);
});

test("background notifier stays silent when off, denied or unsupported", () => {
  for (const win of [
    fakeWindow({ permission: "granted" }),
    fakeWindow({ permission: "denied" }),
    {},
  ]) {
    const { doc, change } = notifierSetup(win);
    doc.show("hidden");
    change();
    assert.deepEqual(win.shown ?? [], []);
    assert.equal(win.asked?.length ?? 0, 0);
  }
});

test("a Notification constructor that throws does not break the board", async () => {
  const win = fakeWindow();
  await enableNotify(win);
  const Base = win.Notification;
  win.Notification = class extends Base {
    constructor() {
      super();
      throw new TypeError("Illegal constructor");
    }
  };
  const { doc, change } = notifierSetup(win);
  doc.show("hidden");
  assert.doesNotThrow(change);
});
