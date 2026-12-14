// Tests for views/members.js: who may manage whom, the members list and the
// per-repo grants.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  accessSection,
  canManage,
  givableRoles,
  grantOf,
  inviteInput,
  memberLock,
  membersSection,
  needsGrant,
  ownerCount,
} from "../../static/js/views/members.js";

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
  focus() {
    focused = this;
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

let focused = null;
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
const disabled = (n) => "disabled" in n.attrs || n.disabled === true;

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

const owner = { userId: 1, login: "cmj0121", role: "owner" };
const admin = { userId: 2, login: "ada", role: "admin" };
const member = { userId: 3, login: "bob", role: "member" };
const viewer = { userId: 4, login: "vic", role: "viewer" };
const repos = [
  { hash: "AB12CD34", name: "cmj/cardout" },
  { hash: "EF56AB78", name: "cmj/other" },
];
const ws = (role) => [
  { slug: "default", name: "Default", role, createdAt: "2026-11-01T00:00:00Z" },
];

test("who manages, who needs grants, and which roles a caller gives", () => {
  assert.deepEqual(
    ["owner", "admin", "member", "viewer", undefined].map(canManage),
    [true, true, false, false, false],
  );
  assert.deepEqual(["owner", "admin", "member", "viewer"].map(needsGrant), [
    false,
    false,
    true,
    true,
  ]);
  assert.deepEqual(givableRoles("owner"), [
    "owner",
    "admin",
    "member",
    "viewer",
  ]);
  assert.deepEqual(givableRoles("admin"), ["admin", "member", "viewer"]);
});

test("memberLock keeps the last owner and keeps admins off owners", () => {
  const two = [owner, { ...admin, role: "owner" }, member];
  assert.equal(ownerCount([owner, admin]), 1);
  assert.equal(memberLock(owner, [owner, admin], "owner"), "lastOwner");
  assert.equal(memberLock(owner, two, "owner"), null);
  assert.equal(memberLock(owner, two, "admin"), "ownerByAdmin");
  assert.equal(memberLock(member, two, "admin"), null);
});

test("inviteInput trims the login, drops a leading @ and refuses none", () => {
  assert.deepEqual(inviteInput(" @Octocat ", "viewer"), {
    login: "Octocat",
    role: "viewer",
  });
  assert.throws(() => inviteInput("  ", "member"), /Type a GitHub login/);
});

test("grantOf reads a member's access to a repository", () => {
  const grants = [
    { subjectKind: "member", subject: "3", repo: "AB12CD34", access: "write" },
    { subjectKind: "token", subject: "3", repo: "EF56AB78", access: "read" },
  ];
  assert.equal(grantOf(grants, "3", "AB12CD34"), "write");
  assert.equal(grantOf(grants, "3", "EF56AB78"), "");
  assert.equal(grantOf(grants, "4", "AB12CD34"), "");
});

async function mountMembers(api, role, me = "cmj0121") {
  const toasts = [];
  const focus = [];
  const s = membersSection({
    api,
    toast: (...a) => toasts.push(a),
    keepFocus: (sel) => focus.push(sel),
  });
  const redraw = async () =>
    s.update({ members: await api.listMembers(), role, me });
  await redraw();
  return { ...s, toasts, focus, redraw };
}

test("membersSection lists members, marks you and locks the last owner", async () => {
  const api = createFakeApi({
    workspaces: ws("owner"),
    members: [member, owner, viewer],
  });
  const { node } = await mountMembers(api, "owner");
  const rows = byClass(node, "member-row");
  assert.deepEqual(
    rows.map((r) => byClass(r, "member-login")[0].textContent),
    ["cmj0121 (you)", "bob", "vic"],
  );
  const role = byId(node, "member-role-1");
  // Remove waits in the row's More menu, locked with the role.
  const more = byLabel(node, "More actions for cmj0121");
  assert.ok(disabled(role) && disabled(more));
  assert.equal(role.attrs["aria-describedby"], "member-hint-1");
  assert.equal(more.attrs["aria-describedby"], "member-hint-1");
  const remove = byLabel(node, "Remove cmj0121");
  assert.equal(remove.attrs.role, "menuitem");
  assert.ok(!/icon-button-danger/.test(remove.className));
  assert.ok(!disabled(byLabel(node, "More actions for bob")));
  assert.match(byId(node, "member-hint-1").textContent, /only owner/);
  assert.ok(!disabled(byId(node, "member-role-3")));
  assert.equal(byId(node, "member-hint-3"), undefined);
});

test("an admin cannot change owners nor make one", async () => {
  const api = createFakeApi({
    workspaces: ws("admin"),
    members: [owner, admin, member],
  });
  const { node } = await mountMembers(api, "admin", "ada");
  assert.ok(disabled(byId(node, "member-role-1")));
  assert.match(byId(node, "member-hint-1").textContent, /Only an owner/);
  const options = byId(node, "member-role-3").children.map((o) => o.value);
  assert.deepEqual(options, ["admin", "member", "viewer"]);
  const invite = byId(node, "member-invite-role").children.map((o) => o.value);
  assert.deepEqual(invite, ["admin", "member", "viewer"]);
});

test("membersSection invites by GitHub login and shows what failed", async () => {
  const api = createFakeApi({
    workspaces: ws("owner"),
    members: [owner],
    githubUsers: { octocat: 583231 },
  });
  const s = await mountMembers(api, "owner");
  const form = walk(s.node).find((n) => n.tag === "form");
  const submit = () => form.listeners.submit({ preventDefault() {} });

  await submit();
  assert.match(byId(s.node, "member-invite-error").textContent, /Type a/);
  assert.equal(byId(s.node, "member-login").attrs["aria-invalid"], "true");
  byId(s.node, "member-login").listeners.input();
  assert.equal(byId(s.node, "member-invite-error").textContent, "");

  byId(s.node, "member-login").value = "nobody";
  await submit();
  assert.match(
    byId(s.node, "member-invite-error").textContent,
    /GitHub account nobody not found/,
  );
  assert.deepEqual(s.focus, ["#member-login", null]);

  byId(s.node, "member-login").value = "@octocat";
  byId(s.node, "member-invite-role").value = "viewer";
  await submit();
  assert.deepEqual(api.calls.findLast((c) => c.method === "addMember").args, [
    { login: "octocat", role: "viewer" },
  ]);
  assert.equal(byId(s.node, "member-login").value, "");
  assert.deepEqual(s.toasts.at(-1), ["Added octocat as Viewer"]);
  assert.deepEqual(s.focus, ["#member-login", null, "#member-login"]);
  await s.redraw();
  assert.equal(byClass(s.node, "member-row").length, 2);
  // The invite's role choice survives a redraw.
  assert.equal(
    byId(s.node, "member-invite-role").children.find(
      (o) => "selected" in o.attrs,
    ).value,
    "viewer",
  );
});

test("membersSection changes a role, and puts it back when refused", async () => {
  const api = createFakeApi({
    workspaces: ws("owner"),
    members: [owner, member],
  });
  const s = await mountMembers(api, "owner");
  const select = byId(s.node, "member-role-3");
  select.value = "member";
  await select.listeners.change({ currentTarget: select });
  assert.equal(api.calls.filter((c) => c.method === "setMemberRole").length, 0);

  select.value = "admin";
  await select.listeners.change({ currentTarget: select });
  assert.deepEqual(api.calls.find((c) => c.method === "setMemberRole").args, [
    3,
    "admin",
  ]);
  assert.deepEqual(s.toasts.at(-1), ["bob is now Admin"]);
  assert.deepEqual(s.focus, ["#member-role-3"]);
  assert.equal(select.disabled, false);

  // A stale screen: the server refuses demoting its last owner.
  const stale = createFakeApi({ workspaces: ws("owner"), members: [owner] });
  const t2 = membersSection({ api: stale, toast: (...a) => s.toasts.push(a) });
  t2.update({ members: [owner, { ...owner, userId: 9 }], role: "owner" });
  const own = byId(t2.node, "member-role-1");
  own.value = "member";
  await own.listeners.change({ currentTarget: own });
  assert.equal(own.value, "owner");
  assert.equal(s.toasts.at(-1)[1], "error");
  assert.match(s.toasts.at(-1)[0], /at least one owner/);
});

test("membersSection removes a member after asking once", async () => {
  const api = createFakeApi({
    workspaces: ws("owner"),
    members: [owner, member],
    grants: [
      { subjectKind: "member", subject: "3", repo: "AB12CD34", access: "read" },
    ],
    repos,
  });
  const s = await mountMembers(api, "owner");
  const more = byLabel(s.node, "More actions for bob");
  const remove = byLabel(s.node, "Remove bob");
  remove.listeners.click();
  assert.match(s.node.textContent, /Remove from this workspace\?/);
  assert.equal(focused.attrs["aria-label"], "Keep");
  focused.listeners.click();
  assert.equal(focused, more);

  remove.listeners.click();
  await byLabel(s.node, "Remove bob for good").listeners.click();
  assert.deepEqual(
    api.calls.find((c) => c.method === "removeMember").args,
    [3],
  );
  assert.deepEqual(s.toasts.at(-1), ["Removed bob"]);
  assert.deepEqual(await api.listGrants(), []);
  await s.redraw();
  assert.equal(byClass(s.node, "member-row").length, 1);

  // A refused removal puts the More menu back.
  const gone = createFakeApi({ workspaces: ws("owner"), members: [owner] });
  const t2 = membersSection({ api: gone, toast: (...a) => s.toasts.push(a) });
  t2.update({ members: [owner, member], role: "owner" });
  byLabel(t2.node, "Remove bob").listeners.click();
  await byLabel(t2.node, "Remove bob for good").listeners.click();
  assert.equal(s.toasts.at(-1)[1], "error");
  assert.equal(focused, byLabel(t2.node, "More actions for bob"));
  assert.equal(byLabel(t2.node, "Remove bob for good"), undefined);
});

test("membersSection says when there is nobody", () => {
  const s = membersSection({ api: createFakeApi(), toast() {} });
  s.update({ members: [], role: "owner" });
  assert.match(byClass(s.node, "member-empty")[0].textContent, /no members/);
});

test("accessSection grants, changes and takes back a member's access", async () => {
  const api = createFakeApi({
    workspaces: ws("owner"),
    members: [owner, admin, member, viewer],
    grants: [
      { subjectKind: "member", subject: "3", repo: "AB12CD34", access: "read" },
    ],
    repos,
  });
  const toasts = [];
  const focus = [];
  const s = accessSection({
    api,
    toast: (...a) => toasts.push(a),
    keepFocus: (sel) => focus.push(sel),
  });
  const redraw = async () =>
    s.update({
      members: await api.listMembers(),
      grants: await api.listGrants(),
      repos,
    });
  await redraw();
  // Only members and viewers get a group; owners and admins reach everything.
  const legends = walk(s.node).filter((n) => n.tag === "legend");
  assert.deepEqual(
    legends.map((l) => l.textContent),
    ["bob · Member", "vic · Viewer"],
  );
  const bobCardout = byId(s.node, "grant-3-AB12CD34");
  const selected = (sel) =>
    sel.children.find((o) => "selected" in o.attrs)?.value;
  assert.equal(selected(bobCardout), "read");
  assert.equal(selected(byId(s.node, "grant-3-EF56AB78")), "");
  // A viewer is offered no write.
  const vic = byId(s.node, "grant-4-AB12CD34");
  assert.ok("disabled" in vic.children.find((o) => o.value === "write").attrs);
  assert.match(s.node.textContent, /A viewer only reads/);

  bobCardout.value = "write";
  await bobCardout.listeners.change({ currentTarget: bobCardout });
  assert.deepEqual(api.calls.find((c) => c.method === "setGrant").args, [
    { subject: "3", repo: "AB12CD34", access: "write" },
  ]);
  assert.deepEqual(toasts.at(-1), ["bob: Read and write on cmj/cardout"]);
  assert.deepEqual(focus, ["#grant-3-AB12CD34"]);

  await redraw();
  const again = byId(s.node, "grant-3-AB12CD34");
  assert.equal(selected(again), "write");
  again.value = "";
  await again.listeners.change({ currentTarget: again });
  assert.deepEqual(api.calls.find((c) => c.method === "removeGrant").args, [
    { subject: "3", repo: "AB12CD34" },
  ]);
  assert.deepEqual(toasts.at(-1), ["bob no longer reaches cmj/cardout"]);
  assert.deepEqual(await api.listGrants(), []);
});

test("accessSection puts the choice back when refused, and says when there is nothing", async () => {
  const api = createFakeApi({ workspaces: ws("owner"), members: [], repos });
  const toasts = [];
  const s = accessSection({ api, toast: (...a) => toasts.push(a) });
  s.update({ members: [owner], grants: [], repos });
  assert.match(s.node.textContent, /No members or viewers yet/);
  s.update({ members: [member], grants: [], repos: [] });
  assert.match(s.node.textContent, /no repositories to grant/);

  // bob is no longer a member on the server: the grant is refused.
  s.update({ members: [member], grants: [], repos });
  const sel = byId(s.node, "grant-3-AB12CD34");
  sel.value = "read";
  await sel.listeners.change({ currentTarget: sel });
  assert.equal(sel.value, "");
  assert.equal(toasts.at(-1)[1], "error");
  assert.match(toasts.at(-1)[0], /member 3 not found/i);
});

test("the fake refuses members and viewers, and admins on owners", async () => {
  const api = createFakeApi({ workspaces: ws("member"), members: [owner] });
  await assert.rejects(api.listMembers(), /only an owner or admin/);
  await assert.rejects(api.listGrants(), /only an owner or admin/);
  const adm = createFakeApi({
    workspaces: ws("admin"),
    members: [owner, admin],
    githubUsers: { octocat: 5 },
    repos,
  });
  await assert.rejects(
    adm.addMember({ login: "octocat", role: "owner" }),
    /only an owner can add/,
  );
  await assert.rejects(adm.removeMember(1), /only an owner can change/);
  await assert.rejects(adm.setMemberRole(2, "boss"), /unknown role/);
  await adm.addMember({ login: "octocat" });
  await assert.rejects(adm.addMember({ login: "octocat" }), /already/);
  await assert.rejects(
    adm.setGrant({ subject: "5", repo: "AB12CD34", access: "all" }),
    /read or write/,
  );
  await adm.setGrant({ subject: "5", repo: "AB12CD34", access: "read" });
  await adm.setGrant({ subject: "5", repo: "AB12CD34", access: "write" });
  assert.deepEqual(await adm.listGrants(), [
    { subjectKind: "member", subject: "5", repo: "AB12CD34", access: "write" },
  ]);
});
