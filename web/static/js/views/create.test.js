import { test } from "node:test";
import assert from "node:assert/strict";

import { parentOptions, parseAC, sentence } from "./create.js";

test("parseAC keeps one trimmed criterion per non-empty line", () => {
  assert.deepEqual(parseAC("  first \r\n\n second\n   \nthird"), [
    "first",
    "second",
    "third",
  ]);
  assert.deepEqual(parseAC(""), []);
  assert.deepEqual(parseAC(null), []);
});

const card = (key, repo, rank, parent = null) => ({
  key,
  repo,
  rank,
  parent,
  subject: `S${key}`,
});

test("parentOptions lists only the chosen repo, as a tree in rank order", () => {
  const cards = [
    card("A-3", "A", 2, "A-1"),
    card("B-1", "B", 0),
    card("A-1", "A", 1),
    card("A-2", "A", 0),
    card("A-4", "A", 3, "A-3"),
  ];
  assert.deepEqual(parentOptions(cards, "A"), [
    { value: "A-2", label: "A-2 SA-2" },
    { value: "A-1", label: "A-1 SA-1" },
    { value: "A-3", label: "\u00a0\u00a0\u2013 A-3 SA-3" },
    { value: "A-4", label: "\u00a0\u00a0\u00a0\u00a0\u2013 A-4 SA-4" },
  ]);
  assert.deepEqual(
    parentOptions(cards, "B").map((o) => o.value),
    ["B-1"],
  );
  assert.deepEqual(parentOptions(cards, "C"), []);
});

test("parentOptions treats a card whose parent is elsewhere as a root", () => {
  const cards = [card("A-1", "A", 0, "B-9")];
  assert.deepEqual(
    parentOptions(cards, "A").map((o) => o.value),
    ["A-1"],
  );
});

test("sentence capitalises store messages", () => {
  assert.equal(sentence("subject is required"), "Subject is required");
});
