// index.html links every file of static/css/ exactly once: the stylesheet is
// split by area and the link order is the cascade, so a file left out, linked
// twice or misnamed changes how the board looks.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync } from "node:fs";

import { stylesheets } from "../support/sources.js";

test("index.html links each css file once, tokens first", () => {
  const linked = stylesheets();
  const files = readdirSync(new URL("../../static/css/", import.meta.url))
    .filter((f) => f.endsWith(".css"))
    .map((f) => `css/${f}`);
  assert.deepEqual([...linked].sort(), files.sort());
  assert.equal(linked[0], "css/tokens.css");
});
