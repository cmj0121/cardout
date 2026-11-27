import { test } from "node:test";
import assert from "node:assert/strict";

import { canClose, unblockTargets } from "./rules.js";

test("canClose allows any card that is not merged or closed", () => {
  for (const status of [
    "initial",
    "planning",
    "processing",
    "verifying",
    "blocked",
  ])
    assert.equal(canClose({ status }), true, status);
  assert.equal(canClose({ status: "merged" }), false);
  assert.equal(canClose({ status: "closed" }), false);
});

test("unblockTargets lists every status but merged and blocked, only when blocked", () => {
  assert.deepEqual(unblockTargets({ status: "blocked" }), [
    "initial",
    "planning",
    "processing",
    "verifying",
    "closed",
  ]);
  assert.deepEqual(unblockTargets({ status: "processing" }), []);
});
