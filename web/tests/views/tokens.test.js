// Tests for views/tokens.js: the token form's input, scope and expiry text, and
// creating and revoking a token.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  DEFAULT_TOKEN_DAYS,
  MAX_TOKEN_DAYS,
  expired,
  scopeText,
  tokenInput,
  tokensSection,
} from "../../static/js/views/tokens.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  getAttribute(k) {
    return this.attrs[k] ?? null;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get value() {
    return this._value ?? this.attrs.value ?? "";
  }
  set value(v) {
    this._value = v;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

const walk = (node, out = []) => {
  if (node instanceof FakeNode) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
};
const byId = (root, id) => walk(root).find((n) => n.attrs.id === id);
const byClass = (root, cls) =>
  walk(root).filter((n) => n.className?.split(" ").includes(cls));
const byLabel = (root, label) =>
  walk(root).find((n) => n.attrs["aria-label"] === label);
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

const repos = [
  { hash: "AB12CD34", name: "cmj/cardout" },
  { hash: "EF56AB78", name: "cmj/other" },
];
const user = { login: "cmj0121", name: "CMJ", avatarUrl: "" };

test("tokenInput sends what the server takes and refuses the rest", () => {
  assert.deepEqual(
    tokenInput({
      name: " ci ",
      access: "read",
      allRepos: true,
      repos: [],
      days: "30",
    }),
    { name: "ci", access: "read", allRepos: true, expiresInDays: 30 },
  );
  assert.deepEqual(
    tokenInput({
      name: "one",
      access: "write",
      allRepos: false,
      repos: ["AB12CD34"],
      days: String(DEFAULT_TOKEN_DAYS),
    }),
    { name: "one", access: "write", repos: ["AB12CD34"], expiresInDays: 90 },
  );
  const bad = (fields, re) =>
    assert.throws(
      () =>
        tokenInput({
          name: "x",
          access: "write",
          allRepos: true,
          repos: [],
          days: "1",
          ...fields,
        }),
      re,
    );
  bad({ name: "  " }, /Name the token/);
  bad({ allRepos: false }, /at least one repository/);
  bad({ days: "0" }, /1 to 365 days/);
  bad({ days: String(MAX_TOKEN_DAYS + 1) }, /1 to 365 days/);
  bad({ days: "1.5" }, /1 to 365 days/);
});

test("scopeText names every repository or the token's own", () => {
  assert.equal(
    scopeText({ allRepos: true, repos: [] }, repos),
    "Every repository you can reach",
  );
  assert.equal(
    scopeText({ allRepos: false, repos: ["EF56AB78", "GONE0000"] }, repos),
    "cmj/other, GONE0000",
  );
});

test("expired compares the expiry with now", () => {
  const token = { expiresAt: "2026-12-01T00:00:00.000Z" };
  assert.equal(expired(token, Date.parse("2026-11-30T00:00:00Z")), false);
  assert.equal(expired(token, Date.parse("2026-12-02T00:00:00Z")), true);
});

test("tokensSection creates a token, shows its value once and revokes it", async () => {
  const api = createFakeApi({
    repos,
    session: { authEnabled: true, user },
    now: () => "2026-12-01T00:00:00.000Z",
  });
  const toasts = [];
  const copied = [];
  const { node, update } = tokensSection({
    api,
    toast: (...args) => toasts.push(args),
    copy: (line) => copied.push(line),
  });
  update(repos);
  update(repos); // the same repositories: nothing is listed again
  await settle();
  assert.equal(api.calls.filter((c) => c.method === "listTokens").length, 1);
  assert.match(node.textContent, /You hold no agent tokens/);

  const form = walk(node).find((n) => n.tag === "form");
  const submit = () => form.listeners.submit({ preventDefault() {} });
  await submit();
  assert.match(byId(node, "token-error").textContent, /Name the token/);

  byId(node, "token-name").value = "ci";
  byId(node, "token-access").value = "read";
  byId(node, "token-all").checked = false;
  await submit();
  assert.match(
    byId(node, "token-error").textContent,
    /at least one repository/,
  );

  const box = walk(node).find(
    (n) => n.tag === "input" && n.attrs.value === "EF56AB78",
  );
  box.checked = true;
  await submit();
  await settle();
  const create = api.calls.find((c) => c.method === "createToken");
  assert.deepEqual(create.args[0], {
    name: "ci",
    access: "read",
    repos: ["EF56AB78"],
    expiresInDays: 90,
  });
  const value = byClass(node, "token-value")[0];
  assert.equal(value.textContent, "cot_fake1");
  assert.match(node.textContent, /shown only this once/);
  assert.deepEqual(toasts.at(-1), ["Created token ci"]);
  byClass(node, "install-copy")[0].listeners.click();
  assert.deepEqual(copied, [{ text: "cot_fake1", what: "agent token" }]);

  const rows = byClass(node, "token-row");
  assert.equal(rows.length, 1);
  assert.match(rows[0].textContent, /ci.*Read only · cmj\/other/);
  assert.match(rows[0].textContent, /never used/);
  // Revoke waits in the row's More menu.
  const more = byLabel(rows[0], "More actions for ci");
  assert.equal(more.attrs["aria-haspopup"], "menu");
  const revoke = byLabel(rows[0], "Revoke ci");
  assert.equal(revoke.attrs.role, "menuitem");
  assert.ok(!/icon-button-danger/.test(revoke.className));
  await revoke.listeners.click();
  await settle();
  assert.deepEqual(api.calls.find((c) => c.method === "revokeToken").args, [1]);
  assert.deepEqual(toasts.at(-1), ["Revoked token ci"]);
  assert.equal(byClass(node, "token-row").length, 0);
});

test("tokensSection shows what failed to list, create or revoke", async () => {
  const api = createFakeApi({
    repos,
    session: { authEnabled: true, user: null },
  });
  const toasts = [];
  const { node, update } = tokensSection({
    api,
    toast: (...args) => toasts.push(args),
    copy() {},
  });
  update(repos);
  await settle();
  assert.match(
    byClass(node, "token-empty")[0].textContent,
    /Sign in with GitHub/,
  );
  byId(node, "token-name").value = "ci";
  byId(node, "token-all").checked = true;
  await walk(node)
    .find((n) => n.tag === "form")
    .listeners.submit({ preventDefault() {} });
  assert.match(byId(node, "token-error").textContent, /Sign in with GitHub/);

  const signedIn = createFakeApi({
    repos,
    session: { authEnabled: true, user },
  });
  const made = await signedIn.createToken({
    name: "a",
    access: "write",
    allRepos: true,
  });
  const s = tokensSection({
    api: signedIn,
    toast: (...a) => toasts.push(a),
    copy() {},
  });
  s.update(repos);
  await settle();
  await signedIn.revokeToken(made.id);
  await byLabel(
    byClass(s.node, "token-row")[0],
    `Revoke ${made.name}`,
  ).listeners.click();
  assert.equal(toasts.at(-1)[1], "error");
  assert.match(s.node.textContent, /last used|never used/);
});
