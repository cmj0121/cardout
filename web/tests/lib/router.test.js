// Tests for router.js: each hash route's name, params, query and workspace
// scope.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  ADMIN_TABS,
  SETUP_TABS,
  inWorkspace,
  parse,
  sameView,
  scoped,
  unscoped,
} from "../../static/js/lib/router.js";

test("parse maps each hash route to its name, params and query", () => {
  const cases = [
    ["#/signin?next=%23%2Fboard", "signin", {}, { next: "#/board" }],
    ["#/signin?error=denied", "signin", {}, { error: "denied" }],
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
    ["#/deps", "deps", {}, {}],
    [
      "#/deps?repo=3F9A1B2C&parent=CO-3F9A1B2C-1",
      "deps",
      {},
      { repo: "3F9A1B2C", parent: "CO-3F9A1B2C-1" },
    ],
    ["#/repo/settings?repo=A7C04E91", "settings", {}, { repo: "A7C04E91" }],
    ["#/repo/settings", "settings", {}, {}],
    [
      "#/repo/settings/rules?repo=A7C04E91",
      "settings",
      { tab: "rules" },
      { repo: "A7C04E91" },
    ],
    ["#/repo/settings/danger", "settings", { tab: "danger" }, {}],
    ["#/card/CO-3F9A1B2C-42", "card", { key: "CO-3F9A1B2C-42" }, {}],
    ["#/card/CO-42", "card", { key: "CO-42" }, {}],
    [
      "#/card/CO-42?repo=3F9A1B2C",
      "card",
      { key: "CO-42" },
      { repo: "3F9A1B2C" },
    ],
    ["#/overview", "overview", {}, {}],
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
    "#/card/CO-",
    "#/card/CO-3f9a1b2c-42",
    "#/card/CO-3F9A1B2C",
    "#/board/x",
    "#/deps/x",
    "#/repo",
    "#/repo/settings/x",
    "#/oauth/github/authorize?state=ab12",
    "#/oauth/github/callback?code=x&state=ab12",
  ]) {
    assert.equal(parse(hash).name, "unknown", hash);
  }
});

test("parse reads the workspace a route sits under", () => {
  const cases = [
    ["#/board?repo=3F9A1B2C", "board", null],
    ["#/w/acme/board?repo=3F9A1B2C", "board", "acme"],
    ["#/w/acme-2/status/blocked", "status", "acme-2"],
    ["#/w/default/card/CO-42", "card", "default"],
    ["#/w/acme", "unknown", "acme"],
    ["#/w/acme/", "unknown", "acme"],
    ["#/w/ab/board", "unknown", null],
    ["#/w/Acme/board", "unknown", null],
    ["#/w/acmex/nope", "unknown", "acmex"],
  ];
  for (const [hash, name, workspace] of cases) {
    const route = parse(hash);
    assert.equal(route.name, name, hash);
    assert.equal(route.workspace, workspace, hash);
  }
  assert.equal(parse("#/w/acme/board?repo=A").query.get("repo"), "A");
});

test("parse opens every Repo setup tab, under a workspace too", () => {
  for (const tab of SETUP_TABS) {
    const route = parse(`#/w/acme/repo/settings/${tab}?repo=A7C04E91`);
    assert.equal(route.name, "settings", tab);
    assert.deepEqual(route.params, { tab }, tab);
    assert.equal(route.workspace, "acme", tab);
    assert.equal(route.query.get("repo"), "A7C04E91", tab);
  }
  assert.ok(SETUP_TABS.includes("audit"));
});

test("parse opens the CardOut admin's panel and each of its tabs", () => {
  const home = parse("#/admin");
  assert.equal(home.name, "admin");
  assert.deepEqual(home.params, {});
  assert.deepEqual(ADMIN_TABS, [
    "users",
    "repos",
    "workspaces",
    "audit",
    "alerts",
  ]);
  for (const tab of ADMIN_TABS) {
    const route = parse(`#/admin/${tab}?status=unreadable`);
    assert.equal(route.name, "admin", tab);
    assert.deepEqual(route.params, { tab }, tab);
    assert.equal(route.workspace, null, tab);
    assert.equal(route.query.get("status"), "unreadable", tab);
  }
  assert.equal(parse("#/admin/overview").name, "unknown");
  assert.equal(parse("#/admin/plans").name, "unknown");
  // Under a workspace it still parses, so app.js can take the workspace away.
  assert.equal(parse("#/w/acme/admin/repos").workspace, "acme");
});

test("unscoped takes the workspace out of a hash", () => {
  assert.equal(unscoped("#/w/acme/admin/repos?q=x"), "#/admin/repos?q=x");
  assert.equal(unscoped("#/admin"), "#/admin");
  assert.equal(unscoped(""), "#");
});

test("inWorkspace scopes a hash only when a workspace is shown", () => {
  assert.equal(inWorkspace("#/board?repo=A", "acme"), "#/w/acme/board?repo=A");
  assert.equal(inWorkspace("#/board?repo=A", null), "#/board?repo=A");
});

test("scoped puts a hash under a workspace", () => {
  assert.equal(scoped("#/board?repo=A", "acme"), "#/w/acme/board?repo=A");
  assert.equal(scoped("#/w/acme/board", "beta"), "#/w/beta/board");
  assert.equal(scoped("#/", "acme"), "#/w/acme");
  assert.equal(scoped("", "acme"), "#/w/acme");
  assert.equal(scoped("#/w/acme", "default"), "#/w/default");
  assert.equal(
    scoped("#/card/CO-42?repo=A", "acme"),
    "#/w/acme/card/CO-42?repo=A",
  );
});

test("sameView holds only for one kind of view in one workspace", () => {
  for (const name of ["board", "deps"]) {
    const view = parse(`#/${name}?repo=AAAAAAAA`);
    const to = (hash) => sameView(view, parse(hash));
    assert.equal(to(`#/${name}?repo=AAAAAAAA&type=bug`), true, name);
    assert.equal(to(`#/${name}?repo=BBBBBBBB`), true, name);
    assert.equal(to(`#/w/other-team/${name}`), false, name);
    assert.equal(to("#/status/blocked"), false, name);
    assert.equal(sameView(null, view), false, name);
  }
  assert.equal(sameView(parse("#/board"), parse("#/deps")), false);
  const blocked = parse("#/status/blocked");
  assert.equal(sameView(blocked, blocked), false, "a status list remounts");
});
