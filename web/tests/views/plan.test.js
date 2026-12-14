// Tests for views/plan.js: the plan's usage rows, its state text and the grace
// and read-only banner.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { setLocale } from "../../static/js/lib/i18n.js";
import {
  full,
  planRows,
  planSection,
  stateText,
  usageText,
} from "../../static/js/views/plan.js";

class Node {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], dataset: {} });
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
  addEventListener() {}
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
}

globalThis.document = {
  createElement: (tag) => new Node(tag),
  createTextNode: (text) => ({ text }),
};

const walk = (n) => [n, ...(n.children ?? []).flatMap(walk)];

const free = {
  workspace: "acme",
  plan: { name: "free", maxRepos: 3, maxMembers: 1, maxCards: 1000 },
  usage: { repos: 3, members: 1, cards: 12 },
  state: "ok",
  graceUntil: null,
};

afterEach(() => setLocale("en"));

test("usage reads used of max, or no limit", () => {
  assert.equal(usageText(2, 3), "2 of 3");
  assert.equal(usageText(5, null), "5 (no limit)");
  assert.equal(full(3, 3), true);
  assert.equal(full(2, 3), false);
  assert.equal(full(9, null), false);
});

test("planRows lists repositories, members and cards, marking a full one", () => {
  assert.deepEqual(planRows(free), [
    { label: "Repositories", text: "3 of 3", full: true },
    { label: "Members", text: "1 of 1", full: true },
    { label: "Cards", text: "12 of 1000", full: false },
  ]);
});

test("stateText names the state and when a grace period ends", () => {
  assert.equal(stateText(free), "Active");
  assert.equal(stateText({ state: "read_only" }), "Read only: over its plan");
  assert.equal(
    stateText({ state: "grace" }),
    "Over its plan: in a grace period",
  );
  assert.match(
    stateText({ state: "grace", graceUntil: "2027-01-01T00:00:00Z" }),
    /^Over its plan: in a grace period until .*2027/,
  );
  assert.equal(stateText({}), "Active");
});

test("the section shows the plan in the current language", () => {
  setLocale("zh-TW");
  const node = planSection(free);
  const text = node.textContent;
  assert.match(text, /方案/);
  assert.match(text, /free/);
  assert.match(text, /3／3/);
  assert.match(text, /正常/);
  assert.equal(walk(node).filter((n) => n.className === "plan-full").length, 2);
});

test("the banner counts the grace days left, and says read only", async () => {
  const { graceDaysLeft, planBanner } =
    await import("../../static/js/views/plan.js");
  const now = Date.parse("2026-12-01T00:00:00.000Z");
  assert.equal(graceDaysLeft("2026-12-15T00:00:00.000Z", now), 14);
  assert.equal(graceDaysLeft("2026-12-01T06:00:00.000Z", now), 1);
  assert.equal(graceDaysLeft("2026-11-30T00:00:00.000Z", now), 0);
  assert.equal(graceDaysLeft("soon", now), 0);

  assert.equal(planBanner(free, now), null);
  assert.equal(planBanner(null, now), null);

  const grace = planBanner(
    { ...free, state: "grace", graceUntil: "2026-12-15T00:00:00.000Z" },
    now,
  );
  assert.equal(grace.attrs.role, "status");
  assert.match(grace.className, /plan-banner-grace/);
  assert.match(grace.textContent, /over its plan.*14 more days/);
  const lastDay = planBanner(
    { ...free, state: "grace", graceUntil: "2026-12-01T06:00:00.000Z" },
    now,
  );
  assert.match(lastDay.textContent, /1 more day;/);
  assert.match(
    planBanner({ ...free, state: "grace" }, now).textContent,
    /grace period/,
  );

  const ro = planBanner({ ...free, state: "read_only" }, now);
  assert.equal(ro.attrs.role, "alert");
  assert.match(ro.textContent, /read only/);

  setLocale("zh-TW");
  assert.match(
    planBanner(
      { ...free, state: "grace", graceUntil: "2026-12-15T00:00:00.000Z" },
      now,
    ).textContent,
    /14 天/,
  );
  assert.match(
    planBanner({ ...free, state: "read_only" }, now).textContent,
    /唯讀/,
  );
});
