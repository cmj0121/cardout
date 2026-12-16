// Tests for views/admin-users.js: the CardOut admin's Users tab, its rows, search, state filter
// and pages, a user's detail, and the deactivate, reactivate and sign-out questions.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import { parse } from "../../static/js/lib/router.js";
import { render } from "../../static/js/views/admin.js";
import {
  deactivatedText,
  losses,
  signInText,
  userActions,
} from "../../static/js/views/admin-users.js";
import { settleAll as settle } from "../support/helpers.js";

afterEach(() => setLocale("en"));

const ADMIN = { authEnabled: true, user: { login: "root", admin: true } };

const user = (id, login, extra = {}) => ({
  userId: id,
  login,
  name: "",
  avatarUrl: "",
  firstSignInAt: "2026-11-01T08:00:00Z",
  lastSignInAt: "2026-12-01T08:00:00Z",
  deactivatedAt: null,
  deactivatedBy: null,
  sessions: 1,
  agentTokens: 0,
  protected: false,
  ...extra,
});

const USERS = [
  user(1, "root", { name: "Root Admin", protected: true, sessions: 1 }),
  user(2, "ann", {
    name: "Ann Lee",
    sessions: 2,
    agentTokens: 3,
    avatarUrl: "https://avatars.example/ann.png",
    workspaces: [
      { slug: "acme", name: "Acme", role: "owner", soleOwner: true },
      { slug: "beta", name: "Beta", role: "member", soleOwner: false },
    ],
    borrowing: [
      { hash: "AAAA0001", name: "acme/api", workspace: "acme" },
      { hash: "AAAA0002", name: "acme/web", workspace: "acme" },
    ],
  }),
  user(3, "bea", {
    firstSignInAt: null,
    lastSignInAt: null,
    sessions: 0,
    deactivatedAt: "2026-12-10T09:00:00Z",
    deactivatedBy: "root",
  }),
  user(0, "oldtimer", { firstSignInAt: null, lastSignInAt: null, sessions: 0 }),
];

const fakeApi = (opts = {}) =>
  createFakeApi({ session: ADMIN, users: USERS, ...opts });

// Mounts the panel at hash with the shared #dialog; → its root, dialog, toasts and document.
async function mount(t, api, hash = "#/admin/users") {
  const dom = installDom();
  t.after(dom.uninstall);
  const root = dom.doc.createElement("div");
  const dialog = dom.doc.createElement("dialog");
  dialog.id = "dialog";
  dialog.setAttribute("id", "dialog");
  dom.doc.body.append(root, dialog);
  const toasts = [];
  const stop = render(root, {
    api,
    session: ADMIN,
    route: parse(hash),
    toast: (...args) => toasts.push(args),
    setHash: () => {},
    delay: 0,
  });
  t.after(stop);
  await settle();
  return { root, dialog, toasts, doc: dom.doc };
}

const button = (node, label) =>
  [...node.querySelectorAll("button")].find(
    (b) => b.attrs["aria-label"] === label,
  );
const rowOf = (root, id) => root.querySelector(`[data-user="${id}"]`);
const rowNamed = (root, login) =>
  [...root.querySelectorAll(".admin-user")].find(
    (r) => r.querySelector(".admin-name").textContent === login,
  );
const texts = (node, selector) =>
  [...node.querySelectorAll(selector)].map((n) => n.textContent);
const submit = (dialog) =>
  dialog.querySelector("form").dispatchEvent({ type: "submit" });

test("signInText, deactivatedText, userActions and losses", () => {
  assert.equal(signInText(null), "Before the upgrade");
  assert.notEqual(signInText("2026-11-01T08:00:00Z"), "Before the upgrade");
  assert.equal(deactivatedText(user(2, "ann")), null);
  assert.match(
    deactivatedText(
      user(3, "bea", {
        deactivatedAt: "2026-12-10T09:00:00Z",
        deactivatedBy: "root",
      }),
    ),
    /^Deactivated by root on /,
  );
  assert.match(
    deactivatedText(user(3, "bea", { deactivatedAt: "2026-12-10T09:00:00Z" })),
    /^Deactivated on /,
  );
  assert.deepEqual(userActions(user(0, "old")), []);
  assert.deepEqual(userActions(user(1, "root", { protected: true })), [
    "signout",
  ]);
  assert.deepEqual(userActions(user(2, "ann")), ["signout", "deactivate"]);
  assert.deepEqual(
    userActions(user(3, "bea", { deactivatedAt: "2026-12-10T09:00:00Z" })),
    ["reactivate"],
  );
  const lost = losses(USERS[1]);
  assert.deepEqual(
    lost.repos.map((r) => r.name),
    ["acme/api", "acme/web"],
  );
  assert.deepEqual(
    lost.ownerless.map((w) => w.slug),
    ["acme"],
  );
  assert.deepEqual(losses({}), { repos: [], ownerless: [] });
});

test("the Users tab lists everyone with their sign-ins, sessions, tokens and state", async (t) => {
  const api = fakeApi();
  const { root } = await mount(t, api);
  assert.equal(
    root.querySelector("#setup-tab-users").attrs["aria-selected"],
    "true",
  );
  assert.deepEqual(texts(root, ".admin-user .admin-name"), [
    "root",
    "ann",
    "bea",
    "oldtimer",
  ]);
  const ann = rowOf(root, 2);
  assert.match(ann.textContent, /Ann Lee/);
  assert.equal(
    ann.querySelector(".avatar-photo").attrs.src,
    "https://avatars.example/ann.png",
  );
  const facts = [...ann.querySelectorAll(".admin-facts dd")].map(
    (d) => d.textContent,
  );
  assert.equal(facts.length, 4);
  assert.deepEqual(facts.slice(2), ["2", "3"]);
  assert.deepEqual(
    [...ann.querySelectorAll("[data-action]")].map((b) => b.dataset.action),
    ["signout", "deactivate"],
  );
  // Each row action is an icon named in its tip; deactivate's in the alarm colour.
  assert.deepEqual(
    [...ann.querySelectorAll("[data-action]")].map((b) => b.className),
    ["icon-button", "icon-button admin-user-danger"],
  );

  const bea = rowOf(root, 3);
  assert.ok(bea.className.includes("admin-user-off"));
  assert.deepEqual(
    [...bea.querySelectorAll(".admin-facts dd")]
      .slice(0, 2)
      .map((d) => d.textContent),
    ["Before the upgrade", "Before the upgrade"],
  );
  assert.match(
    bea.querySelector(".admin-flag").textContent,
    /^Deactivated by root on /,
  );
  assert.deepEqual(
    [...bea.querySelectorAll("[data-action]")].map((b) => b.dataset.action),
    ["reactivate"],
  );

  // The admin and the owner have no deactivate button.
  const rootRow = rowOf(root, 1);
  assert.equal(button(rootRow, "Deactivate root"), undefined);
  assert.ok(button(rootRow, "Sign root out everywhere"));
  assert.match(rootRow.textContent, /cannot be deactivated/);

  // An account from before user ids shows as such, with nothing to press.
  const old = rowNamed(root, "oldtimer");
  // It has no detail region and no id the list could find it by.
  // (Booleans: a failed check would print the whole fake document.)
  assert.equal(old.querySelector(".admin-user-detail") === null, true);
  assert.equal(root.querySelector("#admin-user-detail-0") === null, true);
  assert.equal(rowOf(root, 0) === null, true);
  assert.ok(rowOf(root, 2).querySelector("#admin-user-detail-2"));
  assert.equal(
    old.querySelector(".admin-flag").textContent,
    "Unidentified account",
  );
  assert.equal(old.querySelectorAll("button").length, 0);
  assert.equal(old.querySelector(".admin-controls"), null);
  assert.match(root.querySelector(".list-count").textContent, /4/);
});

test("search, the state filter from the URL and Load more read the server's pages", async (t) => {
  const many = Array.from({ length: 60 }, (_, i) =>
    user(i + 10, `user${String(i).padStart(2, "0")}`, {
      deactivatedAt: "2026-12-10T09:00:00Z",
      deactivatedBy: "root",
    }),
  );
  const api = fakeApi({ users: [...USERS, ...many] });
  const { root } = await mount(t, api, "#/admin/users?state=deactivated");
  const state = root.querySelector("#admin-user-state");
  assert.equal(state.value, "deactivated");
  assert.deepEqual(api.calls.find((c) => c.method === "adminUsers").args, [
    { q: "", state: "deactivated", limit: 50, offset: 0 },
  ]);
  assert.equal(root.querySelectorAll(".admin-user").length, 50);
  button(root, "Load more").click();
  await settle();
  assert.equal(root.querySelectorAll(".admin-user").length, 61);

  const q = root.querySelector("#admin-user-q");
  q.value = "BEA";
  q.dispatchEvent({ type: "input" });
  await settle();
  assert.deepEqual(texts(root, ".admin-user .admin-name"), ["bea"]);

  state.value = "active";
  state.dispatchEvent({ type: "change" });
  await settle();
  assert.equal(root.querySelectorAll(".admin-user").length, 0);
  assert.equal(
    root.querySelector(".audit-empty").textContent,
    "No user matches these filters.",
  );
});

test("an empty server says nobody has signed in", async (t) => {
  const { root } = await mount(t, fakeApi({ users: [] }));
  assert.equal(
    root.querySelector(".audit-empty").textContent,
    "Nobody has signed in yet.",
  );
});

test("a row opens to the user's workspaces and borrowing repositories, read once", async (t) => {
  const api = fakeApi();
  const { root } = await mount(t, api);
  const ann = rowOf(root, 2);
  const toggle = button(ann, "Details for ann");
  const region = ann.querySelector("#admin-user-detail-2");
  assert.equal(toggle.attrs["aria-controls"], "admin-user-detail-2");
  assert.equal(toggle.attrs["aria-expanded"], "false");
  assert.equal(region.hidden || "hidden" in region.attrs, true);
  toggle.click();
  await settle();
  assert.equal(toggle.attrs["aria-expanded"], "true");
  assert.equal(region.attrs.role, "region");
  assert.deepEqual(texts(region, "li"), [
    "Acme: Owner, its only active owner",
    "Beta: Member",
    "acme/api in acme",
    "acme/web in acme",
  ]);
  toggle.click();
  assert.equal(toggle.attrs["aria-expanded"], "false");
  assert.ok("hidden" in region.attrs);
  toggle.click();
  await settle();
  assert.equal(api.calls.filter((c) => c.method === "adminUser").length, 1);

  // A user in no workspace, lending nothing.
  const bea = rowOf(root, 3);
  button(bea, "Details for bea").click();
  await settle();
  assert.deepEqual(texts(bea.querySelector(".admin-user-detail"), "p"), [
    "In no workspace.",
    "No repository reads with their sign-in.",
  ]);
});

test("the deactivate question names the repos losing their token, the ownerless workspaces and the shared rate limit", async (t) => {
  const api = fakeApi({
    serverAudit: [],
  });
  const { root, dialog, toasts, doc } = await mount(t, api);
  // The counts were read on no tab yet; open Overview so a change must read them again.
  root.querySelector("#setup-tab-overview").click();
  await settle();
  root.querySelector("#setup-tab-users").click();
  const opener = button(rowOf(root, 2), "Deactivate ann");
  opener.focus();
  opener.click();
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Deactivate ann?",
  );
  assert.equal(doc.activeElement, button(dialog, "Cancel"));
  const go = button(dialog, "Deactivate ann");
  assert.equal(go.disabled, true);
  await settle();
  assert.equal(go.disabled, false);
  assert.ok(go.className.includes("icon-button-danger"));

  const groups = dialog.querySelectorAll(".admin-group");
  assert.equal(
    groups[0].querySelector(".admin-group-title").textContent,
    "These repositories lose their token",
  );
  assert.deepEqual(texts(groups[0], "li"), [
    "acme/api in acme",
    "acme/web in acme",
  ]);
  assert.match(
    groups[0].querySelector(".admin-group-note").textContent,
    /share.* a single GitHub rate limit.*GitHub App.*its own token/,
  );
  assert.equal(
    groups[1].querySelector(".admin-group-title").textContent,
    "These workspaces are left without an active owner",
  );
  assert.deepEqual(texts(groups[1], "li"), ["Acme"]);
  assert.equal(
    dialog.querySelector("form").attrs["aria-describedby"],
    "admin-confirm-body",
  );

  const overviews = api.calls.filter(
    (c) => c.method === "adminOverview",
  ).length;
  submit(dialog);
  await settle();
  assert.equal(dialog.open, false);
  assert.deepEqual(toasts.at(-1), ["Deactivated ann"]);
  assert.deepEqual(
    api.calls.filter((c) => c.method === "deactivateUser").map((c) => c.args),
    [[2]],
  );
  const ann = rowOf(root, 2);
  assert.match(
    ann.querySelector(".admin-flag").textContent,
    /^Deactivated by root/,
  );
  // The list was read again before the dialog closed, so focus lands on the fresh row.
  assert.equal(doc.activeElement, button(ann, "Details for ann"));
  root.querySelector("#setup-tab-overview").click();
  await settle();
  assert.equal(
    api.calls.filter((c) => c.method === "adminOverview").length,
    overviews + 1,
  );
  assert.equal(
    root.querySelector(".admin-count .admin-count-note").textContent,
    "2 deactivated",
  );
});

test("a user lending nothing is deactivated without the token or owner warnings", async (t) => {
  const api = fakeApi({ users: [user(5, "cy")] });
  const { root, dialog } = await mount(t, api);
  button(rowOf(root, 5), "Deactivate cy").click();
  await settle();
  assert.equal(dialog.querySelectorAll(".admin-group").length, 0);
  assert.match(dialog.textContent, /No repository reads with their sign-in\./);
  // Filtered to active users, the row is gone: focus goes back to the search box.
  const doc = globalThis.document;
  const state = root.querySelector("#admin-user-state");
  state.value = "active";
  state.dispatchEvent({ type: "change" });
  await settle();
  button(rowOf(root, 5), "Deactivate cy").click();
  await settle();
  submit(dialog);
  await settle();
  assert.equal(doc.activeElement, root.querySelector("#admin-user-q"));
});

test("a conflict from the server stays in the dialog as its message", async (t) => {
  const api = fakeApi();
  api.deactivateUser = async () => {
    throw new Error("the owner must sign in once first");
  };
  const { root, dialog, toasts } = await mount(t, api);
  button(rowOf(root, 2), "Deactivate ann").click();
  await settle();
  submit(dialog);
  await settle();
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector(".form-error").textContent,
    "The owner must sign in once first",
  );
  assert.equal(button(dialog, "Deactivate ann").disabled, false);
  assert.deepEqual(toasts, []);
  button(dialog, "Cancel").click();
  assert.equal(dialog.open, false);
});

test("a user found protected when asked gets no deactivate button in the dialog", async (t) => {
  const api = fakeApi();
  const real = api.adminUser;
  api.adminUser = async (id) => ({ ...(await real(id)), protected: true });
  const { root, dialog } = await mount(t, api);
  button(rowOf(root, 2), "Deactivate ann").click();
  await settle();
  assert.equal(button(dialog, "Deactivate ann"), undefined);
  assert.match(dialog.textContent, /cannot be deactivated/);
  submit(dialog);
  await settle();
  assert.equal(
    api.calls.filter((c) => c.method === "deactivateUser").length,
    0,
  );
});

test("a failed read in the deactivate question offers a retry", async (t) => {
  const api = fakeApi();
  const real = api.adminUser;
  let fail = true;
  api.adminUser = async (id) => {
    if (fail) throw new Error("the server is busy");
    return real(id);
  };
  const { root, dialog } = await mount(t, api);
  button(rowOf(root, 2), "Deactivate ann").click();
  await settle();
  assert.match(
    dialog.querySelector(".list-error").textContent,
    /The server is busy/,
  );
  assert.equal(button(dialog, "Deactivate ann").disabled, true);
  fail = false;
  button(dialog, "Try again").click();
  await settle();
  assert.equal(button(dialog, "Deactivate ann").disabled, false);
});

test("reactivate asks, then restores the user", async (t) => {
  const api = fakeApi();
  const { root, dialog, toasts } = await mount(t, api);
  button(rowOf(root, 3), "Reactivate bea").click();
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Reactivate bea?",
  );
  assert.match(dialog.textContent, /sessions that ended stay ended/);
  submit(dialog);
  await settle();
  assert.equal(dialog.open, false);
  assert.deepEqual(toasts.at(-1), ["Reactivated bea"]);
  assert.equal(rowOf(root, 3).querySelector(".admin-flag"), null);
});

test("sign out everywhere asks, then says how many sessions ended", async (t) => {
  const api = fakeApi();
  const { root, dialog, toasts } = await mount(t, api);
  button(rowOf(root, 2), "Sign ann out everywhere").click();
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Sign ann out everywhere?",
  );
  assert.match(dialog.textContent, /Ends ann's 2 sessions on every device/);
  assert.doesNotMatch(dialog.textContent, /That is you/);
  submit(dialog);
  await settle();
  assert.deepEqual(toasts.at(-1), ["Signed ann out: 2 sessions ended"]);
  assert.equal(
    rowOf(root, 2).querySelectorAll(".admin-facts dd")[2].textContent,
    "0",
  );

  // Signing yourself out says this browser goes too.
  button(rowOf(root, 1), "Sign root out everywhere").click();
  assert.match(dialog.textContent, /Ends root's 1 session on every device/);
  assert.match(dialog.textContent, /That is you/);
  submit(dialog);
  await settle();
  assert.deepEqual(toasts.at(-1), ["Signed root out: 1 session ended"]);
});

test("the Users tab reads in zh-TW", async (t) => {
  setLocale("zh-TW");
  const api = fakeApi();
  const { root, dialog } = await mount(t, api);
  assert.equal(
    root.querySelector("#setup-tab-users").textContent.includes("使用者"),
    true,
  );
  assert.equal(
    rowNamed(root, "oldtimer").querySelector(".admin-flag").textContent,
    "無法識別的帳號",
  );
  button(rowOf(root, 2), "停用 ann").click();
  await settle();
  assert.equal(
    dialog.querySelector(".admin-group-title").textContent,
    "這些儲存庫將失去 token",
  );
  assert.match(dialog.textContent, /GitHub 速率限制/);
});

// A request the caller settles by hand: → { promise, resolve, reject }.
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

test("while a change is in flight the question stays, and a late answer leaves the next question alone", async (t) => {
  const api = fakeApi();
  const real = api.deactivateUser;
  const answers = [deferred(), deferred()];
  let n = 0;
  api.deactivateUser = async (id) => {
    await answers[n++].promise;
    return real(id);
  };
  const { root, dialog, toasts } = await mount(t, api);
  button(rowOf(root, 2), "Deactivate ann").click();
  await settle();
  submit(dialog);
  await settle();
  // Busy: Cancel is disabled and Escape is refused.
  assert.equal(button(dialog, "Cancel").disabled, true);
  const escape = { type: "cancel" };
  dialog.dispatchEvent(escape);
  assert.equal(escape.defaultPrevented, true);

  // The browser closes it anyway, and the admin asks about someone else.
  dialog.close();
  button(rowOf(root, 3), "Reactivate bea").click();
  answers[0].resolve();
  await settle();
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Reactivate bea?",
  );
  assert.equal(button(dialog, "Cancel").disabled, false);
  const idle = { type: "cancel" };
  dialog.dispatchEvent(idle);
  assert.notEqual(idle.defaultPrevented, true);
  // The late success still read the list again.
  assert.match(
    rowOf(root, 2).querySelector(".admin-flag").textContent,
    /^Deactivated by root/,
  );
  assert.deepEqual(toasts.at(-1), ["Deactivated ann"]);
  button(dialog, "Cancel").click();

  // A late refusal goes to a toast, not into the question on screen.
  const cy = fakeApi({ users: [user(5, "cy"), user(6, "dee")] });
  cy.deactivateUser = async () => {
    await answers[1].promise;
  };
  const second = await mount(t, cy);
  button(rowOf(second.root, 5), "Deactivate cy").click();
  await settle();
  submit(second.dialog);
  await settle();
  second.dialog.close();
  button(rowOf(second.root, 6), "Sign dee out everywhere").click();
  answers[1].reject(new Error("the owner must sign in once first"));
  await settle();
  assert.equal(second.dialog.open, true);
  assert.equal(second.dialog.querySelector(".form-error").textContent, "");
  assert.deepEqual(second.toasts.at(-1), [
    "The owner must sign in once first",
    "error",
  ]);
});
