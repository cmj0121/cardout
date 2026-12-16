// Tests for views/audit.js: the audit log's action, actor and detail text, and
// its paged section.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  actionText,
  actorText,
  auditSection,
  detailText,
} from "../../static/js/views/audit.js";
import { settle } from "../support/helpers.js";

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

// Sections render in the fuller fake DOM, which answers selectors.
function inDom(t) {
  const dom = installDom();
  t.after(dom.uninstall);
  return dom;
}

const button = (node, label) =>
  [...node.querySelectorAll("button")].find(
    (b) => b.attrs["aria-label"] === label,
  );

test("auditSection shows the newest page and loads more until the last", async (t) => {
  inDom(t);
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
  const rows = () => [...s.node.querySelectorAll(".audit-row")];
  assert.deepEqual(
    rows().map((r) => r.querySelector("strong").textContent),
    ["Agent token created", "Member added"],
  );
  assert.ok(rows()[0].textContent.includes("ci (hubot)"));
  assert.ok(rows()[1].textContent.includes("login: bob"));
  const more = button(s.node, "Load more");
  assert.equal(more.hidden, false);
  more.click();
  await settle();
  assert.equal(rows().length, 3);
  assert.equal(more.attrs.hidden, "");
  assert.equal(s.node.querySelector(".audit-empty").attrs.hidden, "");
  assert.equal(s.node.querySelector(".list-error").attrs.hidden, "");
  assert.deepEqual(toasts, []);
});

test("auditSection says when nothing is recorded", async (t) => {
  inDom(t);
  const empty = auditSection({ api: createFakeApi(), toast: () => {} });
  await empty.load();
  assert.equal(
    empty.node.querySelector(".audit-empty").attrs.hidden,
    undefined,
  );
});

test("auditSection shows a failed first read with a retry, and toasts a failed next page", async (t) => {
  inDom(t);
  let fail = true;
  const real = createFakeApi({
    audit: [1, 2, 3].map((n) => entry(n, "member.add")),
  });
  const toasts = [];
  const s = auditSection({
    api: {
      audit: async (before) => {
        if (fail) throw new Error("only an owner or admin");
        return real.audit(before);
      },
    },
    toast: (...args) => toasts.push(args),
  });
  await s.load();
  const error = s.node.querySelector(".list-error");
  assert.equal(error.attrs.hidden, undefined);
  assert.equal(error.attrs.role, "alert");
  assert.match(error.textContent, /Only an owner or admin/);
  assert.equal(s.node.querySelector(".audit-empty").attrs.hidden, "");
  fail = false;
  button(error, "Try again").click();
  await settle();
  assert.equal(error.attrs.hidden, "");
  assert.equal(s.node.querySelectorAll(".audit-row").length, 2);
  fail = true;
  button(s.node, "Load more").click();
  await settle();
  assert.deepEqual(toasts, [["Only an owner or admin", "error"]]);
  assert.equal(s.node.querySelectorAll(".audit-row").length, 2);
});

test("auditSection reads the log it is given under its own heading", async (t) => {
  inDom(t);
  const s = auditSection({
    api: {},
    read: async () => ({ entries: [entry(9, "plan.set")], next: null }),
    id: "admin-audit",
    title: "Server audit log",
    text: "Every workspace",
  });
  await s.load();
  assert.equal(s.node.attrs["aria-labelledby"], "admin-audit");
  assert.equal(s.node.querySelector("h2").id, "admin-audit");
  assert.equal(s.node.querySelector("h2").textContent, "Server audit log");
  assert.equal(
    s.node.querySelector(".audit-row strong").textContent,
    "Plan defined",
  );
});

test("a stale page read leaves the newer one's loader and button alone", async (t) => {
  inDom(t);
  const pending = [];
  const s = auditSection({
    api: {},
    read: () => new Promise((resolve) => pending.push(resolve)),
  });
  s.load();
  s.load();
  const more = button(s.node, "Load more");
  assert.equal(more.attrs["aria-busy"], "true");
  pending[0]({ entries: [entry(1, "member.add")], next: null });
  await settle();
  // The first read was overtaken: the second is still in flight.
  assert.equal(more.attrs["aria-busy"], "true");
  assert.equal(s.node.querySelectorAll(".audit-row").length, 0);
  pending[1]({ entries: [entry(2, "member.role")], next: null });
  await settle();
  assert.equal(more.attrs["aria-busy"], undefined);
  assert.equal(s.node.querySelectorAll(".audit-row").length, 1);
});
