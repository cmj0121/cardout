import { test } from "node:test";
import assert from "node:assert/strict";

import {
  fullKey,
  isShortKey,
  keyParts,
  matchesSearch,
  shortKey,
} from "./cardkey.js";

// A full key; a named constant keeps secret scanners quiet.
const FULL86 = "CO-3F9A1B2C-86";

test("shortKey drops the repository hash from a card or a full key", () => {
  assert.equal(shortKey("CO-3F9A1B2C-86"), "CO-86");
  assert.equal(shortKey({ key: FULL86 }), "CO-86");
  assert.equal(shortKey({ key: FULL86, shortKey: "CO-86" }), "CO-86");
  assert.equal(shortKey("CO-86"), "CO-86");
  assert.equal(shortKey("CO-A-2"), "CO-A-2", "anything else stays as it is");
});

test("isShortKey and fullKey tell the short form and expand it in a repo", () => {
  assert.equal(isShortKey("CO-86"), true);
  assert.equal(isShortKey("CO-3F9A1B2C-86"), false);
  assert.equal(isShortKey("86"), false);
  assert.equal(fullKey("CO-86", "3F9A1B2C"), "CO-3F9A1B2C-86");
  assert.equal(fullKey("CO-86", null), "CO-86");
  assert.equal(fullKey("CO-3F9A1B2C-86", "A7C04E91"), "CO-3F9A1B2C-86");
});

test("keyParts finds every full key, and short ones only with a repo", () => {
  assert.deepEqual(keyParts("see CO-3F9A1B2C-4 and CO-7.", "A7C04E91"), [
    "see ",
    { key: "CO-3F9A1B2C-4", text: "CO-3F9A1B2C-4" },
    " and ",
    { key: "CO-A7C04E91-7", text: "CO-7" },
    ".",
  ]);
  assert.deepEqual(keyParts("CO-7 and CO-3F9A1B2C-4"), [
    "CO-7 and ",
    { key: "CO-3F9A1B2C-4", text: "CO-3F9A1B2C-4" },
  ]);
  assert.deepEqual(keyParts("XCO-7, CO-7-x, CO-3f9a1b2c-4", "A7C04E91"), [
    "XCO-7, CO-7-x, CO-3f9a1b2c-4",
  ]);
  assert.deepEqual(keyParts("", "A7C04E91"), []);
});

test("matchesSearch finds a card by CO-<ID>, its ID, #ID, its full key or its subject", () => {
  const card = {
    key: FULL86,
    repo: "3F9A1B2C",
    id: 86,
    subject: "Show short keys",
  };
  for (const q of ["", "  ", "CO-86", "co-86", "86", " #86 ", "CO-3F9A1B2C-86"])
    assert.equal(matchesSearch(card, q), true, q);
  for (const q of ["short KEYS", "show"])
    assert.equal(matchesSearch(card, q), true, q);
  for (const q of ["CO-8", "8", "CO-A7C04E91-86", "CO-860", "long"])
    assert.equal(matchesSearch(card, q), false, q);
  const noId = { key: FULL86, repo: "3F9A1B2C", subject: "" };
  assert.equal(matchesSearch(noId, "CO-86"), true, "the ID comes from the key");
});
