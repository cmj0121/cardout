// Tests for rules.js: which human actions a card offers by status and type, and
// the cards a queue or unqueue would move.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  mergedCount,
  activePick,
  canClose,
  canQueue,
  canUnqueue,
  emptyGoal,
  toQueue,
  toUnqueue,
  unblockTargets,
} from "../../static/js/lib/rules.js";

test("canClose allows any card that is not closed, merged included", () => {
  for (const status of [
    "initial",
    "queued",
    "planning",
    "processing",
    "verifying",
    "merged",
    "blocked",
  ])
    assert.equal(canClose({ status }), true, status);
  assert.equal(canClose({ status: "closed" }), false);
});

test("unblockTargets lists every status but merged and blocked, only when blocked", () => {
  assert.deepEqual(unblockTargets({ status: "blocked" }), [
    "initial",
    "queued",
    "planning",
    "processing",
    "verifying",
    "closed",
  ]);
  assert.deepEqual(unblockTargets({ status: "processing" }), []);
});

test("unblockTargets sends a blocked epic or story to verifying or merged", () => {
  for (const type of ["epic", "story"])
    assert.deepEqual(
      unblockTargets({ type, status: "blocked", derived: true }),
      ["verifying", "merged"],
    );
  assert.deepEqual(unblockTargets({ type: "story", status: "verifying" }), []);
});

const now = new Date("2026-11-30T12:00:00Z");
const held = { agent: "codex", at: "2026-11-30T11:00:00Z" };
const leaf = (type, status, pick = null) => ({ type, status, pick });
// An epic or story with cards beneath it: its status is derived.
const goal = (type, status) => ({ type, status, pick: null, derived: true });

test("an initial task or bug offers Queue, a queued one Unqueue", () => {
  for (const type of ["task", "bug"]) {
    assert.equal(canQueue(leaf(type, "initial"), [], now), true, type);
    assert.equal(canUnqueue(leaf(type, "initial"), [], now), false, type);
    assert.equal(canQueue(leaf(type, "queued"), [], now), false, type);
    assert.equal(canUnqueue(leaf(type, "queued"), [], now), true, type);
  }
  for (const status of ["planning", "processing", "blocked", "merged"]) {
    assert.equal(canQueue(leaf("task", status), [], now), false, status);
    assert.equal(canUnqueue(leaf("task", status), [], now), false, status);
  }
});

test("a picked card offers neither; an expired lease reads as unpicked", () => {
  assert.equal(canUnqueue(leaf("task", "queued", held), [], now), false);
  assert.equal(canQueue(leaf("bug", "initial", held), [], now), false);
  const lapsed = { ...held, leaseUntil: "2026-11-30T11:30:00Z" };
  assert.equal(canUnqueue(leaf("task", "queued", lapsed), [], now), true);
  assert.equal(activePick(leaf("task", "queued", lapsed), now), null);
});

test("an epic or story offers Queue and Unqueue by its descendants, not its own status", () => {
  for (const type of ["epic", "story"]) {
    // The derived status reads initial or queued; only the descendants count.
    const parent = goal(type, "queued");
    assert.equal(canQueue(parent, [], now), false, `${type} with none`);
    assert.equal(canUnqueue(parent, [], now), false, `${type} with none`);
    const below = [
      goal("story", "initial"),
      leaf("task", "initial"),
      leaf("bug", "queued", held),
    ];
    assert.equal(canQueue(parent, below, now), true, type);
    assert.equal(canUnqueue(parent, below, now), false, `${type}: picked`);
    below.push(leaf("bug", "queued"));
    assert.equal(canUnqueue(goal(type, "initial"), below, now), true, type);
    assert.equal(
      canQueue(parent, [goal("story", "initial"), leaf("task", "merged")], now),
      false,
      `${type}: a nested story's own status never counts`,
    );
  }
});

test("toQueue and toUnqueue list the cards the action would move", () => {
  const a = leaf("task", "initial");
  const b = leaf("bug", "initial");
  const c = leaf("task", "queued");
  const below = [
    goal("story", "initial"),
    a,
    c,
    b,
    leaf("bug", "queued", held),
  ];
  assert.deepEqual(toQueue(goal("epic", "queued"), below, now), [a, b]);
  assert.deepEqual(toUnqueue(goal("story", "queued"), below, now), [c]);
  assert.deepEqual(toQueue(a, below, now), [a]);
  assert.deepEqual(toUnqueue(a, below, now), []);
});

test("emptyGoal is an epic or story the server does not derive", () => {
  for (const type of ["epic", "story"]) {
    assert.equal(emptyGoal({ type, derived: false }), true, type);
    assert.equal(emptyGoal({ type }), true, type);
    assert.equal(emptyGoal({ type, derived: true }), false, type);
  }
  assert.equal(emptyGoal({ type: "task", derived: false }), false);
});

test("an empty goal offers Queue and Unqueue by its own status, like a task", () => {
  for (const type of ["epic", "story"]) {
    const initial = leaf(type, "initial");
    assert.equal(canQueue(initial, [], now), true, type);
    assert.equal(canUnqueue(initial, [], now), false, type);
    assert.deepEqual(toQueue(initial, [], now), [initial]);
    const queued = leaf(type, "queued");
    assert.equal(canQueue(queued, [], now), false, type);
    assert.deepEqual(toUnqueue(queued, [], now), [queued]);
    assert.equal(canUnqueue(leaf(type, "queued", held), [], now), false);
    for (const status of ["planning", "blocked", "closed"]) {
      assert.equal(canQueue(leaf(type, status), [], now), false, status);
      assert.equal(canUnqueue(leaf(type, status), [], now), false, status);
    }
  }
});

test("an epic with cards queues its empty stories with its tasks", () => {
  const empty = leaf("story", "initial");
  const task = leaf("task", "initial");
  const below = [
    empty,
    goal("story", "initial"),
    task,
    leaf("story", "initial", held),
    leaf("story", "planning"),
  ];
  assert.deepEqual(toQueue(goal("epic", "initial"), below, now), [empty, task]);
  const queued = leaf("story", "queued");
  assert.deepEqual(toUnqueue(goal("epic", "queued"), [queued], now), [queued]);
});

test("unblockTargets sends a blocked empty goal to initial or queued", () => {
  for (const type of ["epic", "story"])
    assert.deepEqual(unblockTargets({ type, status: "blocked" }), [
      "initial",
      "queued",
    ]);
});

test("mergedCount counts the merged cards, derived epics and stories included", () => {
  assert.equal(mergedCount([]), 0);
  assert.equal(
    mergedCount([
      { status: "merged" },
      { status: "merged", derived: true },
      { status: "closed" },
      { status: "verifying" },
    ]),
    2,
  );
});
