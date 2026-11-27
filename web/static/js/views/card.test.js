import { test } from "node:test";
import assert from "node:assert/strict";

import {
  activityHeading,
  baseHash,
  focusSelector,
  moveLabel,
  onBackdrop,
  safeHref,
} from "./card.js";

const claude = { kind: "agent", name: "claude-code" };

test("activityHeading describes status moves with both ends", () => {
  assert.equal(
    activityHeading({
      kind: "status",
      actor: claude,
      from: "initial",
      to: "planning",
    }),
    "claude-code moved it from initial to planning",
  );
});

test("activityHeading names the other kinds", () => {
  const head = (kind) => activityHeading({ kind, actor: claude });
  assert.equal(head("created"), "claude-code created the card");
  assert.equal(head("comment"), "claude-code commented");
  assert.equal(head("pick"), "claude-code picked the card");
  assert.equal(head("reorder"), "claude-code reordered the card");
  assert.equal(head("close"), "claude-code closed the card");
});

test("safeHref allows only http(s) links", () => {
  assert.equal(
    safeHref("https://github.com/cmj/cardout/pull/17"),
    "https://github.com/cmj/cardout/pull/17",
  );
  assert.equal(safeHref("javascript:alert(1)"), null);
  assert.equal(safeHref("not a url"), null);
  assert.equal(safeHref(null), null);
});

test("moveLabel names the target in sentence case", () => {
  assert.equal(moveLabel("planning"), "Move to planning");
  assert.equal(moveLabel("closed"), "Move to closed");
});

test("focusSelector targets the action form named by ?action=", () => {
  assert.equal(focusSelector("comment"), '[data-action="comment"] textarea');
  assert.equal(focusSelector("close"), '[data-action="close"] textarea');
  assert.equal(focusSelector("unblock"), '[data-action="unblock"] textarea');
});

test("focusSelector falls back to the card title", () => {
  for (const a of [null, "", "title", "delete", '"] *'])
    assert.equal(focusSelector(a), ".card-title", String(a));
});

test("baseHash keeps the remembered list view", () => {
  const remembered = "#/board?repo=A7C04E91&type=bug";
  assert.equal(baseHash(remembered, { repo: "3F9A1B2C" }), remembered);
  assert.equal(
    baseHash("#/status/blocked?repo=3F9A1B2C", null),
    "#/status/blocked?repo=3F9A1B2C",
  );
});

test("baseHash defaults to the card's own board", () => {
  assert.equal(baseHash(null, { repo: "A7C04E91" }), "#/board?repo=A7C04E91");
  assert.equal(baseHash(null, null), "#/board");
});

test("onBackdrop is true only outside the dialog box", () => {
  const rect = { left: 10, top: 20, right: 110, bottom: 220 };
  assert.equal(onBackdrop(rect, 50, 100), false);
  assert.equal(onBackdrop(rect, 10, 20), false);
  assert.equal(onBackdrop(rect, 5, 100), true);
  assert.equal(onBackdrop(rect, 50, 221), true);
  assert.equal(onBackdrop(rect, 111, 100), true);
  assert.equal(onBackdrop(rect, 50, 19), true);
});
