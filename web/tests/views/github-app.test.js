// Tests for views/github-app.js: the GitHub App section's steps, from a missing
// client ID to a linked installation.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  appSection,
  appStatus,
  appSteps,
  pendingLink,
} from "../../static/js/views/github-app.js";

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
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

const walk = (node, out = []) => {
  if (node instanceof FakeNode) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
};
const button = (s) => walk(s.node).find((n) => n.tag === "button");
const status = (s) =>
  walk(s.node).find((n) => n.attrs["aria-live"] === "polite").textContent;
const steps = (s) => walk(s.node).find((n) => n.tag === "ol");
const state = "f".repeat(64);
const signedIn = { authEnabled: true, user: { login: "cmj0121" } };

function mount(app) {
  const api = createFakeApi({
    session: signedIn,
    members: [{ userId: 1, login: "cmj0121", role: "owner" }],
    app,
  });
  const toasts = [];
  const opened = [];
  let cleared = 0;
  const s = appSection({
    api,
    toast: (text, kind) => toasts.push([text, kind ?? "info"]),
    navigate: (url) => opened.push(url),
    clear: () => cleared++,
  });
  return { s, api, toasts, opened, cleared: () => cleared };
}

test("pendingLink takes a well-formed install from the query only", () => {
  const q = (s) => new URLSearchParams(s);
  assert.deepEqual(pendingLink(q(`installation_id=7&state=${state}`)), {
    installationId: 7,
    state,
  });
  for (const bad of [
    "",
    `installation_id=0&state=${state}`,
    `installation_id=x&state=${state}`,
    "installation_id=7&state=short",
  ])
    assert.equal(pendingLink(q(bad)), null, bad);
  assert.equal(pendingLink(undefined), null);
});

test("appStatus says whether an installation is linked", () => {
  assert.match(appStatus(null), /no GitHub App/);
  assert.match(
    appStatus({ configured: true, installation: null }),
    /No installation/,
  );
  assert.match(
    appStatus({ configured: true, installation: { account: "octo" } }),
    /on octo/,
  );
});

test("without a GitHub App the install button stays off", async () => {
  const m = mount(null);
  await m.s.load(new URLSearchParams());
  assert.equal(button(m.s).disabled, true);
  assert.match(status(m.s), /no GitHub App/);
});

test("install opens the App's page; the install it sends back links once", async () => {
  const m = mount({ installs: { 7: "octo" } });
  await m.s.load(new URLSearchParams());
  assert.equal(button(m.s).disabled, false);
  assert.match(status(m.s), /No installation/);
  await button(m.s).listeners.click();
  assert.deepEqual(m.opened, [
    `https://github.com/apps/cardout/installations/new?state=${state}`,
  ]);

  await m.s.load(new URLSearchParams(`installation_id=7&state=${state}`));
  assert.equal(m.cleared(), 1);
  assert.deepEqual(m.toasts.at(-1), [
    "Linked the GitHub App installation on octo",
    "info",
  ]);
  assert.match(status(m.s), /on octo/);
  // the same state again is refused
  await m.s.load(new URLSearchParams(`installation_id=7&state=${state}`));
  assert.equal(m.toasts.at(-1)[1], "error");
});

test("an installation the account cannot reach, or an error back from GitHub, shows an error", async () => {
  const m = mount({ installs: { 7: "octo" } });
  await button(m.s).listeners.click();
  await m.s.load(new URLSearchParams(`installation_id=9&state=${state}`));
  assert.match(m.toasts.at(-1)[0], /cannot reach installation 9/);
  assert.match(status(m.s), /No installation/);
  for (const [why, text] of [
    ["requested", /approve the install/],
    ["state", /expired/],
  ]) {
    await m.s.load(new URLSearchParams(`appError=${why}`));
    assert.match(m.toasts.at(-1)[0], text);
  }
});

test("a failed start keeps the page and shows why", async () => {
  const m = mount(null);
  await button(m.s).listeners.click();
  assert.deepEqual(m.opened, []);
  assert.equal(m.toasts.at(-1)[1], "error");
});

const mismatch = {
  clientId: "mismatch",
  appClientId: "Iv23liAP…",
  signInClientId: "Ov23liOA…",
};

test("appSteps fixes the client ID first, then an unlinked workspace", () => {
  assert.deepEqual(appSteps(null), []);
  assert.deepEqual(
    appSteps({ configured: true, installation: { account: "octo" } }),
    [],
  );
  const link = appSteps({ configured: true, installation: null });
  assert.equal(link.length, 4);
  assert.match(link[0], /Install or link the GitHub App/);
  const fix = appSteps({ configured: true, installation: null, ...mismatch });
  assert.equal(fix.length, 4);
  assert.match(fix[1], /CARDOUT_GITHUB_CLIENT_ID/);
  assert.match(fix[2], /\/auth\/github\/callback/);
  assert.match(
    appStatus({
      configured: true,
      installation: { account: "octo" },
      ...mismatch,
    }),
    /Ov23liOA….*Iv23liAP…/,
  );
});

test("sign-in on another client ID shows how to fix it and keeps install off", async () => {
  const m = mount({ installs: { 7: "octo" }, client: mismatch });
  await m.s.load(new URLSearchParams());
  assert.match(
    status(m.s),
    /client ID Ov23liOA…, not this GitHub App's own client ID Iv23liAP…/,
  );
  assert.equal(steps(m.s).hidden, false);
  assert.equal(steps(m.s).children.length, 4);
  assert.match(steps(m.s).textContent, /CARDOUT_GITHUB_CLIENT_SECRET/);
  assert.equal(button(m.s).disabled, true);
});

test("the link steps show until an installation is linked", async () => {
  const m = mount({ installs: { 7: "octo" } });
  await m.s.load(new URLSearchParams());
  assert.equal(steps(m.s).hidden, false);
  assert.match(steps(m.s).textContent, /admin of that organization/);
  await button(m.s).listeners.click();
  await m.s.load(new URLSearchParams(`installation_id=7&state=${state}`));
  assert.equal(steps(m.s).hidden, true);
  assert.equal(steps(m.s).children.length, 0);

  const off = mount(null);
  await off.s.load(new URLSearchParams());
  assert.equal(steps(off.s).hidden, true);
});
