// Tests for views/signin.js: the sign-in screen signed out, after a callback
// error and when locked out.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { parse } from "../../static/js/lib/router.js";
import { render } from "../../static/js/views/signin.js";
import { walker } from "../support/helpers.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], className: "" });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener() {}
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
}

const walk = walker(FakeNode);

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

function show(session, hash) {
  const root = new FakeNode("div");
  render(root, { session, route: parse(hash) });
  return walk(root);
}

test("signed out with GitHub on: only a link to the server's sign-in", () => {
  const nodes = show(
    { authEnabled: true, user: null },
    "#/signin?next=%23%2Fboard%3Frepo%3DAB",
  );
  const links = nodes.filter((n) => n.tag === "a");
  assert.equal(links.length, 1);
  assert.equal(links[0].textContent, "Sign in with GitHub");
  assert.equal(
    links[0].attrs.href,
    "/auth/github/login?next=%23%2Fboard%3Frepo%3DAB",
  );
  assert.equal(nodes.filter((n) => n.tag === "button").length, 0);
});

test("a callback error shows above a retry link", () => {
  const nodes = show(
    { authEnabled: true, user: null },
    "#/signin?error=denied",
  );
  assert.match(
    nodes.find((n) => n.attrs.role === "alert").textContent,
    /cancelled/,
  );
  assert.equal(
    nodes.find((n) => n.tag === "a").textContent,
    "Try signing in again",
  );
});

test("a deactivated user sees why sign-in was refused", () => {
  const nodes = show(
    { authEnabled: true, user: null },
    "#/signin?error=deactivated",
  );
  assert.match(
    nodes.find((n) => n.attrs.role === "alert").textContent,
    /deactivated on this server/,
  );
});

test("locked out with GitHub off: no sign-in link, says why", () => {
  const nodes = show(
    { authEnabled: false, user: null, locked: true },
    "#/signin?error=denied",
  );
  assert.equal(nodes.filter((n) => n.tag === "a").length, 0);
  assert.equal(nodes.filter((n) => n.attrs.role === "alert").length, 0);
  assert.match(
    nodes.find((n) => n.className.includes("signin-locked")).textContent,
    /GitHub sign-in turned off/,
  );
});
