import { test } from "node:test";
import assert from "node:assert/strict";

import { parse } from "./router.js";

test("parse maps each hash route to its name, params and query", () => {
  const cases = [
    ["#/signin?next=%23%2Fboard", "signin", {}, { next: "#/board" }],
    ["#/oauth/github/authorize?state=ab12", "authorize", {}, { state: "ab12" }],
    [
      "#/oauth/github/callback?code=mock-cmj&state=ab12",
      "callback",
      {},
      { code: "mock-cmj", state: "ab12" },
    ],
    [
      "#/board?repo=3F9A1B2C&status=initial,planning",
      "board",
      {},
      { repo: "3F9A1B2C", status: "initial,planning" },
    ],
    [
      "#/status/blocked?repo=3F9A1B2C",
      "status",
      { status: "blocked" },
      { repo: "3F9A1B2C" },
    ],
    ["#/status/closed", "status", { status: "closed" }, {}],
    ["#/repo/settings?repo=A7C04E91", "settings", {}, { repo: "A7C04E91" }],
    ["#/repo/settings", "settings", {}, {}],
    ["#/card/CO-3F9A1B2C-42", "card", { key: "CO-3F9A1B2C-42" }, {}],
  ];
  for (const [hash, name, params, query] of cases) {
    const route = parse(hash);
    assert.equal(route.name, name, hash);
    assert.deepEqual(route.params, params, hash);
    assert.deepEqual(Object.fromEntries(route.query), query, hash);
  }
});

test("parse returns unknown for anything else", () => {
  for (const hash of [
    "",
    "#",
    "#/",
    "#/nope",
    "#/status/merged",
    "#/card/42",
    "#/board/x",
    "#/repo",
    "#/repo/settings/x",
  ]) {
    assert.equal(parse(hash).name, "unknown", hash);
  }
});
