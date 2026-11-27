import { test } from "node:test";
import assert from "node:assert/strict";

import { STATUSES } from "../store.js";
import {
  SETUP_STATUSES,
  cardsText,
  exportCards,
  exportedText,
  statusRows,
} from "./settings.js";

test("SETUP_STATUSES lists board columns, then blocked and closed", () => {
  assert.deepEqual(SETUP_STATUSES, [
    "initial",
    "planning",
    "processing",
    "verifying",
    "merged",
    "blocked",
    "closed",
  ]);
  assert.deepEqual([...SETUP_STATUSES].sort(), [...STATUSES].sort());
});

test("statusRows gives every status its count, zero when missing", () => {
  const rows = statusRows({ initial: 3, blocked: 1 });
  assert.equal(rows.length, SETUP_STATUSES.length);
  assert.deepEqual(rows[0], { status: "initial", count: 3 });
  assert.deepEqual(rows.find((r) => r.status === "blocked").count, 1);
  assert.equal(rows.find((r) => r.status === "merged").count, 0);
});

test("exportCards keeps every card for [] and filters by type otherwise", () => {
  const cards = [
    { key: "a", type: "epic" },
    { key: "b", type: "bug" },
    { key: "c", type: "task" },
  ];
  assert.equal(exportCards(cards, []), cards);
  assert.deepEqual(
    exportCards(cards, ["bug", "epic"]).map((c) => c.key),
    ["a", "b"],
  );
});

test("exportedText counts cards with the right plural", () => {
  assert.equal(exportedText(0), "Exported 0 cards");
  assert.equal(exportedText(1), "Exported 1 card");
  assert.equal(exportedText(12), "Exported 12 cards");
  assert.equal(cardsText(1), "1 card");
});
