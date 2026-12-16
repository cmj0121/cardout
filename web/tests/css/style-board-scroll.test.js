// The board never grows the page: every box from #app down to a column has a
// definite height, so a column taller than the screen scrolls inside its
// .stack and the page itself stays put. A rule that drops a link of that
// chain fails here first.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readCss, stripComments } from "../support/sources.js";

const CSS = stripComments(readCss());

// The declarations of every top-level rule (outside any at-rule) whose
// selector list holds `selector`, later rules overriding earlier ones.
function rule(src, selector) {
  const out = {};
  let depth = 0;
  let head = "";
  let body = "";
  let inAt = false;
  for (const ch of src) {
    if (ch === "{") {
      if (depth === 0) inAt = head.trim().startsWith("@");
      depth++;
      if (depth > 1 || inAt) head = "";
    } else if (ch === "}") {
      depth--;
      if (depth === 0 && !inAt) {
        const selectors = head
          .split(",")
          .map((s) => s.trim().replace(/\s+/g, " "));
        if (selectors.includes(selector)) {
          for (const [, prop, value] of body.matchAll(
            /([\w-]+)\s*:\s*([^;]+)(;|$)/g,
          )) {
            out[prop] = value.trim().replace(/\s+/g, " ");
          }
        }
      }
      if (depth === 0) {
        head = "";
        body = "";
        inAt = false;
      }
    } else if (depth === 0) head += ch;
    else if (!inAt) body += ch;
  }
  return out;
}

test("the board's views give up their content height", () => {
  assert.equal(rule(CSS, "body:has(.board) #app")["min-height"], "0");
  assert.equal(rule(CSS, ".view:has(> .board-stage)")["min-height"], "0");
});

test("the board stage hands its columns a definite height", () => {
  const stage = rule(CSS, ".board-stage");
  assert.equal(stage["min-height"], "0");
  assert.equal(stage["grid-template-rows"], "auto minmax(0, 1fr)");
});

test("the notice slot shares the board's one column", () => {
  // A stage child left to auto-placement would open a second column and
  // squeeze the notice to nothing in the first.
  assert.equal(
    rule(CSS, ".board-stage")["grid-template-columns"],
    "minmax(0, 1fr)",
  );
  for (const child of [
    ".board-notice-slot",
    ".board-stage > .board",
    ".board-stage > .column-picker",
  ])
    assert.equal(rule(CSS, child)["grid-column"], "1", child);
});

test("a column is capped at the board and scrolls in its stack", () => {
  assert.equal(rule(CSS, ".pile")["max-height"], "100%");
  const stack = rule(CSS, ".stack");
  assert.equal(stack["min-height"], "0");
  assert.equal(stack["overflow-y"], "auto");
});

test("the phone's one column clips its hidden tips at the board's foot", () => {
  const single = rule(CSS, ".board-single");
  assert.equal(single["overflow-x"], "visible");
  assert.equal(single["overflow-y"], "clip");
});

test("columns wider than the screen still scroll and snap sideways", () => {
  const board = rule(CSS, ".board");
  assert.equal(board["overflow-x"], "auto");
  assert.equal(board["scroll-snap-type"], "x proximity");
});

test("the rule reader finds rules and ignores other selectors", () => {
  const src =
    ".a, .b .c { x: 1; } .a { y: 2 } .ab { x: 3; } @media (w) { .a { x: 9; } }";
  assert.deepEqual(rule(src, ".a"), { x: "1", y: "2" });
  assert.deepEqual(rule(src, ".b .c"), { x: "1" });
  assert.deepEqual(rule(src, ".z"), {});
});
