// Tests for views/merge-check.js: the merge check badge's times, tip and
// ticking countdown.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  agoText,
  checkTip,
  countdown,
  localTime,
  mergeCheckBadge,
} from "../../static/js/views/merge-check.js";

const now = new Date("2026-11-30T08:00:00Z");
const at = (ms) => new Date(now.getTime() + ms).toISOString();
const repo = (extra) => ({ hash: "3F9A1B2C", readStatus: "ok", ...extra });

test("countdown rounds up to the second and shows hours only past one", () => {
  assert.equal(countdown(0), "0:00");
  assert.equal(countdown(-5000), "0:00");
  assert.equal(countdown(1), "0:01");
  assert.equal(countdown(999), "0:01");
  assert.equal(countdown(1000), "0:01");
  assert.equal(countdown(1001), "0:02");
  assert.equal(countdown(65_000), "1:05");
  assert.equal(countdown(15 * 60_000), "15:00");
  assert.equal(countdown(3_723_000), "1:02:03");
});

test("agoText says how long ago, coarsely", () => {
  assert.equal(agoText(0), "just now");
  assert.equal(agoText(59_999), "just now");
  assert.equal(agoText(3 * 60_000 + 30_000), "3 min ago");
  assert.equal(agoText(2 * 3_600_000), "2 h ago");
  assert.equal(agoText(4 * 86_400_000), "4 d ago");
});

test("localTime adds the date only for another day", () => {
  assert.match(localTime(new Date(now), now), /^\d\d:\d\d$/);
  assert.match(
    localTime(new Date(now.getTime() - 3 * 86_400_000), now),
    /^[A-Z][a-z]{2} \d{1,2}, \d\d:\d\d$/,
  );
});

test("checkTip shows the last scan and a countdown for a checked repository", () => {
  const t = checkTip(
    repo({ lastCheckAt: at(-3 * 60_000), nextCheckAt: at(12 * 60_000 + 5000) }),
    now,
  );
  assert.equal(t.state, "checked");
  assert.match(t.lines[0], /^Last scan \d\d:\d\d \(3 min ago\)$/);
  assert.equal(t.lines[1], "Next check in 12:05");
});

test("checkTip says the check is due once the countdown reaches zero", () => {
  for (const next of [0, -60_000]) {
    const t = checkTip(
      repo({ lastCheckAt: at(-15 * 60_000), nextCheckAt: at(next) }),
      now,
    );
    assert.equal(t.state, "due");
    assert.match(t.lines[0], /\(15 min ago\)$/);
    assert.equal(t.lines[1], "The next check is due now");
  }
});

test("checkTip says so, without a timer, when never checked or unreadable", () => {
  const never = checkTip(repo({ lastCheckAt: null, nextCheckAt: null }), now);
  assert.deepEqual(never, {
    state: "never",
    lines: ["The server has not checked this repository yet"],
  });
  assert.equal(checkTip(undefined, now).state, "never");
  const noURL = checkTip(repo({ readStatus: "no_url" }), now);
  assert.equal(noURL.state, "never");
  assert.match(noURL.lines[0], /no URL/);
  const unreadable = checkTip(
    repo({
      readStatus: "unreadable",
      lastCheckAt: null,
      nextCheckAt: null,
    }),
    now,
  );
  assert.equal(unreadable.state, "unreadable");
  assert.equal(unreadable.lines.length, 1);
  assert.match(unreadable.lines[0], /cannot read/);
});

class Node {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], dataset: {} });
    this.className = "";
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener() {}
  append(...nodes) {
    this.children.push(...nodes);
  }
}

function fakeDocument() {
  const listeners = {};
  globalThis.document = {
    hidden: false,
    createElement: (tag) => new Node(tag),
    createElementNS: (_ns, tag) => new Node(tag),
    createTextNode: (text) => ({ text }),
    addEventListener: (type, fn) => (listeners[type] = fn),
    removeEventListener: (type, fn) => {
      if (listeners[type] === fn) delete listeners[type];
    },
  };
  return { doc: globalThis.document, listeners };
}

function fakeClock(start) {
  let t = start.getTime();
  let next = 1;
  const timers = new Map();
  return {
    now: () => new Date(t),
    every: (fn, ms) => {
      timers.set(next, { fn, ms });
      return next++;
    },
    cancel: (id) => timers.delete(id),
    tick(ms) {
      t += ms;
      for (const { fn } of [...timers.values()]) fn();
    },
    count: () => timers.size,
  };
}

const lineText = (badge) =>
  badge.el.children[1].children
    .filter((l) => !l.hidden)
    .map((l) => l.textContent);

test("mergeCheckBadge names itself and ticks its tip in place each second", () => {
  const { doc } = fakeDocument();
  const clock = fakeClock(now);
  const badge = mergeCheckBadge(
    repo({ lastCheckAt: at(-60_000), nextCheckAt: at(2000) }),
    { ...clock, doc },
  );
  assert.equal(badge.el.attrs.role, "img");
  assert.equal(badge.el.attrs["aria-label"], "Merge checker");
  assert.equal(badge.el.attrs.tabindex, "0");
  const tip = badge.el.children[1];
  assert.equal(tip.attrs.role, "tooltip");
  assert.equal(badge.el.attrs["aria-describedby"], tip.attrs.id);
  assert.equal(badge.el.className, "icon-button check-badge check-checked");
  assert.equal(lineText(badge)[1], "Next check in 0:02");
  assert.equal(clock.count(), 1);

  clock.tick(1000);
  assert.equal(lineText(badge)[1], "Next check in 0:01");
  clock.tick(1000);
  assert.equal(lineText(badge)[1], "The next check is due now");
  assert.equal(badge.el.className, "icon-button check-badge check-due");
  assert.equal(clock.count(), 0, "a due tip stops ticking");
  badge.stop();
});

test("mergeCheckBadge has no timer without a countdown", () => {
  const { doc } = fakeDocument();
  const clock = fakeClock(now);
  const badge = mergeCheckBadge(repo({ lastCheckAt: null }), {
    ...clock,
    doc,
  });
  assert.deepEqual(lineText(badge), [
    "The server has not checked this repository yet",
  ]);
  assert.equal(clock.count(), 0);
  badge.stop();
});

test("mergeCheckBadge pauses while the tab is hidden and stops for good on stop", () => {
  const { doc, listeners } = fakeDocument();
  const clock = fakeClock(now);
  const badge = mergeCheckBadge(
    repo({ lastCheckAt: at(-60_000), nextCheckAt: at(10 * 60_000) }),
    { ...clock, doc },
  );
  assert.ok(badge.running());
  doc.hidden = true;
  listeners.visibilitychange();
  assert.ok(!badge.running());
  assert.equal(clock.count(), 0);

  clock.tick(60_000);
  doc.hidden = false;
  listeners.visibilitychange();
  assert.ok(badge.running());
  assert.equal(lineText(badge)[1], "Next check in 9:00");

  badge.stop();
  assert.ok(!badge.running());
  assert.equal(clock.count(), 0);
  assert.equal(listeners.visibilitychange, undefined);
});

test("mergeCheckBadge starts paused in a hidden tab", () => {
  const { doc } = fakeDocument();
  doc.hidden = true;
  const clock = fakeClock(now);
  const badge = mergeCheckBadge(
    repo({ lastCheckAt: at(-60_000), nextCheckAt: at(60_000) }),
    { ...clock, doc },
  );
  assert.ok(!badge.running());
  assert.equal(lineText(badge)[1], "Next check in 1:00");
  badge.stop();
});
