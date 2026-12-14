// Tests for views/audit.js: the audit log's action, actor and detail text, and
// its paged section.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  actionText,
  actorText,
  auditSection,
  detailText,
} from "../../static/js/views/audit.js";

class Node {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
}

globalThis.document = {
  createElement: (tag) => new Node(tag),
  createElementNS: (_, tag) => new Node(tag),
  createTextNode: (text) => ({ text }),
};

const walk = (n) => [n, ...(n.children ?? []).flatMap(walk)];
const byClass = (root, cls) =>
  walk(root).filter((n) => (n.className ?? "").split(" ").includes(cls));
const settle = () => new Promise((r) => setTimeout(r, 0));

const entry = (seq, action, extra = {}) => ({
  seq,
  at: "2026-12-01T08:00:00.000Z",
  actor: { kind: "human", name: "octocat" },
  action,
  detail: {},
  ...extra,
});

afterEach(() => setLocale("en"));

test("actionText names known actions in the locale and shows others as they are", () => {
  assert.equal(actionText("member.role"), "Member role changed");
  assert.equal(actionText("something.new"), "something.new");
  setLocale("zh-TW");
  assert.equal(actionText("token.revoke"), "撤銷 agent token");
});

test("actorText names a person, an agent token with its member, or the server", () => {
  assert.equal(actorText({ kind: "human", name: "octocat" }), "octocat");
  assert.equal(
    actorText({ kind: "agent", name: "ci", member: "hubot" }),
    "ci (hubot)",
  );
  assert.equal(actorText({ kind: "system", name: "cardout" }), "CardOut");
});

test("detailText lists the detail's fields, nested ones as JSON", () => {
  assert.equal(
    detailText({
      login: "bob",
      from: "member",
      replaced: { installationId: 7 },
    }),
    'login: bob, from: member, replaced: {"installationId":7}',
  );
  assert.equal(detailText({}), "");
  assert.equal(detailText(null), "");
});

test("auditSection shows the newest page and loads more until the last", async () => {
  const api = createFakeApi({
    audit: [
      entry(1, "workspace.create"),
      entry(2, "member.add", { detail: { login: "bob" } }),
      entry(3, "token.create", {
        actor: { kind: "agent", name: "ci", member: "hubot" },
      }),
    ],
  });
  const toasts = [];
  const s = auditSection({ api, toast: (m) => toasts.push(m) });
  await s.load();
  const rows = () => byClass(s.node, "audit-row");
  assert.deepEqual(
    rows().map((r) => r.children[0].children[0].textContent),
    ["Agent token created", "Member added"],
  );
  assert.ok(rows()[0].textContent.includes("ci (hubot)"));
  assert.ok(rows()[1].textContent.includes("login: bob"));
  const more = byClass(s.node, "icon-button")[0];
  assert.equal(more.attrs.hidden, undefined);
  more.listeners.click();
  await settle();
  assert.equal(rows().length, 3);
  assert.equal(more.attrs.hidden, "");
  assert.equal(byClass(s.node, "audit-empty")[0].attrs.hidden, "");
  assert.deepEqual(toasts, []);
});

test("auditSection says when nothing is recorded, and toasts a failed read", async () => {
  const empty = auditSection({ api: createFakeApi(), toast: () => {} });
  await empty.load();
  assert.equal(byClass(empty.node, "audit-empty")[0].attrs.hidden, undefined);

  const toasts = [];
  const failing = auditSection({
    api: {
      audit: async () => {
        throw new Error("only an owner or admin");
      },
    },
    toast: (m) => toasts.push(m),
  });
  await failing.load();
  assert.deepEqual(toasts, ["only an owner or admin"]);
});
