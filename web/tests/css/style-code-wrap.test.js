// A code block scrolls sideways, except the old text in an edit event: that is
// prose, often one long line, and must wrap so none of it is out of view.
import { test } from "node:test";
import assert from "node:assert/strict";

import { readCss, stripComments } from "../support/sources.js";

test("only an edit event's code block wraps", () => {
  const found = [];
  for (const [, selectors, body] of stripComments(readCss()).matchAll(
    /([^{}]+)\{([^}]*)\}/g,
  )) {
    const value = (prop) =>
      body.match(new RegExp(`(?:^|[;\\s])${prop}\\s*:\\s*([^;]+)`))?.[1].trim();
    if (!value("white-space")) continue;
    for (const sel of selectors.split(",").map((s) => s.trim()))
      if (/\bpre code$/.test(sel))
        found.push([sel, value("white-space"), value("overflow-wrap")]);
  }
  // Both selectors weigh the same, so the edit event's must come last.
  assert.deepEqual(found, [
    [".markdown pre code", "pre", "normal"],
    [".event-edit pre code", "pre-wrap", "anywhere"],
  ]);
});
