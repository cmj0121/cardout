// Tests for the review of new repositories: the CardOut admin's list with its Approve and Reject
// (views/admin.js), and what a member sees of a repository that waits or was rejected, before
// adding one and after (board, card, status, settings, navbar, forms, picker and import).
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { settleAll, tipOf } from "../support/helpers.js";
import { createApi } from "../../static/js/lib/api.js";
import { setLocale, t as tr } from "../../static/js/lib/i18n.js";
import {
  closedLabel,
  isClosed,
  reviewOption,
} from "../../static/js/lib/review.js";
import { parse } from "../../static/js/lib/router.js";
import { addRepoView } from "../../static/js/views/add-repo.js";
import { refusedText, render as admin } from "../../static/js/views/admin.js";
import {
  attentionAction,
  cardMenu,
  render as board,
} from "../../static/js/views/board.js";
import { cardActions, hide, show } from "../../static/js/views/card.js";
import { checkTip } from "../../static/js/views/merge-check.js";
import { createNavbar } from "../../static/js/views/navbar.js";
import {
  authNotice,
  needsAttention,
  readState,
  reviewNotice,
  sourceForm,
} from "../../static/js/views/repo-form.js";
import { repoPicker } from "../../static/js/views/repo-picker.js";
import { render as settings } from "../../static/js/views/settings.js";
import { render as status } from "../../static/js/views/status.js";
import { workspaceImportSection } from "../../static/js/views/workspace-import.js";

afterEach(() => setLocale("en"));

const ADMIN = { authEnabled: true, user: { login: "root", admin: true } };
const MEMBER = {
  authEnabled: true,
  user: { login: "ann", name: "Ann", avatarUrl: "", admin: false },
  repoReview: true,
};
const HASH = "AB12CD34";
const URL_A = "https://github.com/acme/app";

const repo = (extra = {}) => ({
  hash: HASH,
  name: "acme/app",
  url: URL_A,
  ...extra,
});
const pending = (extra = {}) =>
  repo({
    review: "pending",
    reviewRequestedBy: "ann",
    reviewRequestedAt: "2026-12-01T08:00:00Z",
    ...extra,
  });
const card = (id, extra = {}) => ({
  key: `CO-${HASH}-${id}`,
  shortKey: `CO-${id}`,
  id,
  repo: HASH,
  type: "task",
  subject: `Card ${id}`,
  ...extra,
});

const settle = async () => {
  for (let i = 0; i < 4; i++) await settleAll();
};
const texts = (node, selector) =>
  [...node.querySelectorAll(selector)].map((n) => n.textContent);
const named = (node, label) =>
  [...node.querySelectorAll("button")].find(
    (b) => b.getAttribute("aria-label") === label,
  );
const change = (el, value) => {
  el.value = value;
  el.dispatchEvent({ type: "change" });
};
const submit = (node) =>
  node.querySelector("form").dispatchEvent({ type: "submit" });

// A document with the shared dialog, and a view mounted in it at hash.
async function mount(t, view, api, hash, session = MEMBER, opts = {}) {
  const dom = installDom();
  const { doc } = dom;
  const { narrow = false, ...more } = opts;
  globalThis.window.matchMedia = () => ({
    matches: narrow,
    addEventListener() {},
    removeEventListener() {},
  });
  globalThis.location = { hash, origin: "http://localhost" };
  globalThis.FormData = class {
    constructor(form) {
      this.values = [...form.querySelectorAll("input")].map((n) => [
        n.getAttribute("name"),
        n.value,
      ]);
    }
    [Symbol.iterator]() {
      return this.values.values();
    }
  };
  const dialog = doc.createElement("dialog");
  dialog.id = "dialog";
  const root = doc.createElement("div");
  doc.body.append(root, dialog);
  const toasts = [];
  const went = [];
  const ctx = {
    api,
    session,
    route: parse(hash),
    go: (to) => went.push(to),
    toast: (...args) => toasts.push(args),
    setHash: () => {},
    delay: 0,
    arm: 0,
    ...more,
  };
  const stop = view(root, ctx);
  t.after(() => {
    stop?.();
    delete globalThis.location;
    delete globalThis.FormData;
    dom.uninstall();
  });
  await settle();
  return { root, doc, dialog, toasts, went, ctx };
}

const rows = (root) => [
  ...root.querySelectorAll("#setup-panel-repos .admin-row"),
];
const names = (root) => texts(root, "#setup-panel-repos .admin-name");
// Presses the row's button, then the question's.
const decide = async (root, dialog, label) => {
  named(root, label).click();
  submit(dialog);
  await settle();
};
const decisions = (api) =>
  api.calls.filter((c) => /^(approve|reject)Repo$/.test(c.method));

// ---- The admin's panel ----

const queue = (opts = {}) =>
  createFakeApi({
    session: ADMIN,
    repos: [
      repo({ hash: "00000001", name: "acme/old", url: `${URL_A}-old` }),
      pending(),
      pending({ hash: "00000002", name: "acme/two", url: `${URL_A}-two` }),
      repo({
        hash: "00000003",
        name: "acme/no",
        url: `${URL_A}-no`,
        review: "rejected",
        reviewRequestedBy: "bea",
        reviewedBy: "root",
        reviewedAt: "2026-12-02T08:00:00Z",
      }),
    ],
    ...opts,
  });

test("Repositories opens on the waiting ones: their count, whole URL, requester and time", async (t) => {
  const { root } = await mount(t, admin, queue(), "#/admin/repos", ADMIN);
  const count = root.querySelector(".admin-waiting");
  assert.equal(count.textContent, "2 repositories wait for approval.");
  assert.equal(count.getAttribute("role"), "status");
  assert.equal(root.querySelector("#admin-repo-review").value, "pending");
  assert.deepEqual(names(root), ["acme/app", "acme/two"]);
  const [row] = rows(root);
  assert.ok(row.className.includes("admin-review-pending"));
  assert.equal(row.querySelector("code.admin-url").textContent, URL_A);
  assert.equal(row.querySelector("a"), null);
  assert.equal(
    row.querySelector(".read-badge").textContent,
    "Waiting for approval",
  );
  assert.match(row.textContent, /Workspacedefault/);
  assert.match(row.textContent, /Asked byann/);
  assert.match(row.textContent, /Asked on.*2026/);
  assert.ok(named(row, "Approve acme/app"));
  assert.ok(named(row, "Reject acme/app"));
});

test("the approval filter lists each state, and any of them", async (t) => {
  const { root } = await mount(t, admin, queue(), "#/admin/repos", ADMIN);
  const filter = root.querySelector("#admin-repo-review");
  assert.deepEqual(texts(filter, "option"), [
    "Any approval",
    "Waiting for approval",
    "Approved",
    "Rejected",
  ]);
  change(filter, "rejected");
  await settle();
  assert.deepEqual(names(root), ["acme/no"]);
  const [row] = rows(root);
  assert.match(row.textContent, /Rejected byroot/);
  assert.match(row.textContent, /Asked onUnknown/);
  assert.ok(named(row, "Approve acme/no"));
  assert.equal(named(row, "Reject acme/no"), undefined);
  change(filter, "approved");
  await settle();
  assert.deepEqual(names(root), ["acme/old"]);
  assert.equal(rows(root)[0].querySelector(".admin-decide"), null);
  change(filter, "");
  await settle();
  assert.equal(names(root).length, 4);
});

test("a filter in the URL is kept, and with none waiting every repository shows", async (t) => {
  const asked = await mount(
    t,
    admin,
    queue(),
    "#/admin/repos?review=rejected",
    ADMIN,
  );
  assert.deepEqual(names(asked.root), ["acme/no"]);
  const other = await mount(t, admin, queue(), "#/admin/repos?q=old", ADMIN);
  assert.equal(other.root.querySelector("#admin-repo-review").value, "");
  assert.deepEqual(names(other.root), ["acme/old"]);
  const none = await mount(
    t,
    admin,
    createFakeApi({ session: ADMIN, repos: [repo()] }),
    "#/admin/repos?review=<b>",
    ADMIN,
  );
  assert.equal(none.root.querySelector("#admin-repo-review").value, "");
  // A server that reviews nothing says nothing of it, until the filter asks.
  const line = none.root.querySelector(".admin-waiting");
  assert.equal(line.textContent, "");
  change(none.root.querySelector("#admin-repo-review"), "pending");
  assert.equal(line.textContent, "No repository waits for approval.");
  change(none.root.querySelector("#admin-repo-review"), "");
  assert.equal(line.textContent, "");
  await settle();
  assert.deepEqual(names(none.root), ["acme/app"]);
});

test("Approve asks first with the whole URL, sends exactly it, and leaves focus on no button", async (t) => {
  const api = queue();
  const { root, dialog, toasts, doc } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
  );
  const opener = named(root, "Approve acme/app");
  opener.click();
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Approve acme/app?",
  );
  assert.equal(dialog.querySelector(".admin-url").textContent, URL_A);
  assert.match(dialog.textContent, /cannot be rejected later/);
  assert.equal(doc.activeElement, named(dialog, "Cancel"));
  named(dialog, "Cancel").click();
  assert.deepEqual(decisions(api), []);
  assert.equal(doc.activeElement, opener);
  await decide(root, dialog, "Approve acme/app");
  assert.deepEqual(decisions(api), [
    { method: "approveRepo", args: [HASH, URL_A] },
  ]);
  assert.deepEqual(toasts, [["Approved acme/app"]]);
  assert.deepEqual(names(root), ["acme/two"]);
  const count = root.querySelector(".admin-waiting");
  assert.equal(count.textContent, "1 repository waits for approval.");
  assert.equal(doc.activeElement, count);
  // The overview counts again when it is next opened.
  root.querySelector("#setup-tab-overview").click();
  await settle();
  assert.match(
    root.querySelector(".admin-count-warn").textContent,
    /1 waiting for approval/,
  );
  await decide(root, dialog, "Approve acme/two");
  assert.deepEqual(names(root), []);
  assert.equal(count.textContent, "No repository waits for approval.");
  assert.equal(doc.activeElement, count);
});

test("the rest of a double click confirms nothing, on the question or on a row", async (t) => {
  const api = queue();
  const { root, dialog, doc } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
    {
      arm: 40,
    },
  );
  for (const label of ["Approve acme/app", "Reject acme/app"]) {
    named(root, label).click();
    const go = named(dialog, label);
    // Off, yet still there for the keyboard, and it says why.
    assert.equal(go.disabled, false);
    assert.equal(go.getAttribute("aria-disabled"), "true");
    const wait = dialog.querySelector("#admin-confirm-wait");
    assert.equal(go.getAttribute("aria-describedby"), wait.id);
    assert.equal(wait.getAttribute("role"), "status");
    assert.equal(wait.textContent, "The action is ready in a moment.");
    assert.equal(doc.activeElement, named(dialog, "Cancel"));
    assert.equal(go.dispatchEvent({ type: "click", detail: 1 }), false);
    submit(dialog);
    await settle();
    assert.deepEqual(decisions(api), []);
    await new Promise((r) => setTimeout(r, 60));
    assert.equal(go.getAttribute("aria-disabled"), null);
    assert.equal(wait.textContent, "The action is ready.");
    assert.equal(doc.activeElement, named(dialog, "Cancel"));
    const second = { type: "click", detail: 2 };
    assert.equal(go.dispatchEvent(second), false);
    assert.equal(go.dispatchEvent({ type: "click", detail: 1 }), true);
    named(dialog, "Cancel").click();
  }
  named(root, "Approve acme/two").dispatchEvent({ type: "click", detail: 2 });
  assert.equal(dialog.open, false);
});

test("the wait before the action is said in Traditional Chinese too, and a question without one says nothing", async (t) => {
  setLocale("zh-TW");
  const { root, dialog } = await mount(
    t,
    admin,
    queue(),
    "#/admin/repos",
    ADMIN,
    { arm: 30 },
  );
  named(root, "核准 acme/app").click();
  const wait = dialog.querySelector("#admin-confirm-wait");
  assert.equal(wait.textContent, "請稍候，這個動作馬上就能使用。");
  await new Promise((r) => setTimeout(r, 50));
  assert.equal(wait.textContent, "這個動作現在可以使用了。");
  named(dialog, "取消").click();
  const plain = await mount(t, admin, queue(), "#/admin/repos", ADMIN);
  named(plain.root, "核准 acme/app").click();
  assert.equal(plain.dialog.querySelector("#admin-confirm-wait"), null);
});

test("a count that cannot be read never says none: the last one stays, and the waiting ones still come first", async (t) => {
  const api = queue();
  const list = api.adminRepos;
  let down = true;
  api.adminRepos = async (params) => {
    if (down && params.limit === 1 && params.review === "pending")
      throw new Error("the count is down");
    return list(params);
  };
  const { root, dialog } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const line = root.querySelector(".admin-waiting");
  assert.equal(line.textContent, "");
  assert.equal(root.querySelector("#admin-repo-review").value, "pending");
  assert.deepEqual(names(root), ["acme/app", "acme/two"]);
  down = false;
  await decide(root, dialog, "Approve acme/app");
  assert.equal(line.textContent, "1 repository waits for approval.");
  down = true;
  await decide(root, dialog, "Reject acme/two");
  assert.equal(line.textContent, "1 repository waits for approval.");
});

test("Load more shows no row twice and skips none after another admin's decisions", async (t) => {
  const made = Array.from({ length: 130 }, (_, i) => {
    const n = String(i).padStart(3, "0");
    return pending({
      hash: `00000${n}`,
      name: `acme/r${n}`,
      url: `${URL_A}-${n}`,
    });
  });
  const api = createFakeApi({ session: ADMIN, repos: made });
  const { root, dialog } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const panel = root.querySelector("#setup-panel-repos");
  // Another admin decides three shown rows and one not yet shown; one of them, r010, this
  // admin then approves as well, which the server answers as done.
  for (const n of ["003", "010", "020", "060"])
    await api.approveRepo(`00000${n}`, `${URL_A}-${n}`);
  await decide(root, dialog, "Approve acme/r010");
  await decide(root, dialog, "Approve acme/r011");
  named(panel, "Load more").click();
  await settle();
  named(panel, "Load more").click();
  await settle();
  const shown = names(root);
  assert.equal(new Set(shown).size, shown.length);
  const waits = made
    .map((r) => r.name)
    .filter((n) => !/r0(03|10|11|20|60)$/.test(n));
  // r003 and r020 stay on screen as they were read; everything that waits is there.
  assert.deepEqual(
    waits.filter((n) => !shown.includes(n)),
    [],
  );
  assert.equal(shown.includes("acme/r010"), false);
  assert.equal(shown.includes("acme/r060"), false);
  assert.notEqual(named(panel, "Load more").getAttribute("hidden"), null);
});

// 400 wait and five pages (250 rows) are shown; another admin then approves the first `n` of
// the shown ones, and this admin asks for more.
for (const n of [49, 50, 51, 250])
  test(`Load more ends in a few reads after another admin approved ${n} of 250 shown rows`, async (t) => {
    const made = Array.from({ length: 400 }, (_, i) => {
      const k = String(i).padStart(3, "0");
      return pending({
        hash: `00000${k}`,
        name: `acme/r${k}`,
        url: `${URL_A}-${k}`,
      });
    });
    const api = createFakeApi({ session: ADMIN, repos: made });
    const { root, toasts } = await mount(t, admin, api, "#/admin/repos", ADMIN);
    const panel = root.querySelector("#setup-panel-repos");
    const more = named(panel, "Load more");
    for (let i = 0; i < 4; i++) {
      more.click();
      await settle();
    }
    assert.equal(names(root).length, 250);
    for (const r of made.slice(0, n)) await api.approveRepo(r.hash, r.url);
    // A load that never ends is stopped here, so the test fails and does not hang.
    const list = api.adminRepos;
    let reads = 0;
    api.adminRepos = async (params) => {
      if (++reads > 40) throw new Error("the load does not end");
      return list(params);
    };
    more.click();
    for (let i = 0; i < 6; i++) await settle();
    t.diagnostic(`${n} approved elsewhere: ${reads} reads`);
    assert.ok(reads <= 5, `${reads} reads`);
    assert.deepEqual(toasts, []);
    assert.equal(more.disabled, false);
    assert.equal(more.getAttribute("aria-busy"), null);
    const shown = names(root);
    assert.equal(new Set(shown).size, shown.length);
    assert.ok(shown.length > 250, `${shown.length} rows`);
    // Nothing skipped: the waiting ones on screen are the first of all that wait.
    const waits = made.slice(n).map((r) => r.name);
    const got = waits.filter((name) => shown.includes(name));
    assert.deepEqual(got, waits.slice(0, got.length));
    assert.equal(got.length, shown.length - n);
  });

test("a list that will not settle ends Load more with an error, and the button works again", async (t) => {
  const made = Array.from({ length: 120 }, (_, i) => {
    const k = String(i).padStart(3, "0");
    return pending({
      hash: `00000${k}`,
      name: `acme/r${k}`,
      url: `${URL_A}-${k}`,
    });
  });
  const api = createFakeApi({ session: ADMIN, repos: made });
  const { root, toasts } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const more = named(root.querySelector("#setup-panel-repos"), "Load more");
  // A list that grows as fast as it is read: every window holds rows already shown, and the end
  // stays as far away.
  const list = api.adminRepos;
  let reads = 0;
  api.adminRepos = async (params) => {
    if (params.limit === 1) return list(params);
    reads++;
    const out = await list({ ...params, offset: 0 });
    return { repos: out.repos.slice(0, 50), total: params.offset + 120 };
  };
  more.click();
  for (let i = 0; i < 6; i++) await settle();
  t.diagnostic(`a list that keeps growing: ${reads} reads`);
  assert.ok(reads <= 5, `${reads} reads`);
  assert.equal(toasts.length, 1);
  assert.match(toasts[0][0], /changed too much/);
  assert.equal(more.disabled, false);
  assert.equal(more.getAttribute("aria-busy"), null);
  assert.equal(names(root).length, 50);
});

test("a held Enter or Space presses nothing in the question", async (t) => {
  const { root, dialog } = await mount(
    t,
    admin,
    queue(),
    "#/admin/repos",
    ADMIN,
  );
  named(root, "Approve acme/app").click();
  for (const button of dialog.querySelectorAll("button"))
    for (const key of ["Enter", " "]) {
      const press = (repeat) =>
        button.dispatchEvent({ type: "keydown", key, repeat });
      assert.equal(press(true), false);
      assert.equal(press(false), true);
    }
});

test("with every repository listed, a decision redraws its row in place", async (t) => {
  const { root, doc, dialog } = await mount(
    t,
    admin,
    queue(),
    "#/admin/repos?q=acme",
    ADMIN,
  );
  await decide(root, dialog, "Approve acme/no");
  assert.equal(names(root).length, 4);
  const row = rows(root)[3];
  assert.equal(row.querySelector(".admin-name").textContent, "acme/no");
  assert.equal(row.querySelector(".admin-decide"), null);
  assert.match(row.textContent, /Approved byroot/);
  assert.equal(doc.activeElement, row);
});

test("with nothing waiting, approving the last rejected one puts focus on the heading", async (t) => {
  const api = createFakeApi({
    session: ADMIN,
    repos: [repo({ review: "rejected" })],
  });
  const { root, doc, dialog } = await mount(
    t,
    admin,
    api,
    "#/admin/repos?review=rejected",
    ADMIN,
  );
  assert.equal(root.querySelector(".admin-waiting").textContent, "");
  await decide(root, dialog, "Approve acme/app");
  assert.equal(doc.activeElement.id, "admin-repos");
});

test("a decision keeps the pages loaded, and Load more goes on where the list does", async (t) => {
  const api = createFakeApi({
    session: ADMIN,
    repos: Array.from({ length: 120 }, (_, i) => {
      const n = String(i).padStart(3, "0");
      return pending({
        hash: `00000${n}`,
        name: `acme/r${n}`,
        url: `${URL_A}-${n}`,
      });
    }),
  });
  const { root, dialog } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const panel = root.querySelector("#setup-panel-repos");
  named(panel, "Load more").click();
  await settle();
  assert.equal(names(root).length, 100);
  const kept = rows(root)[99];
  const reads = () =>
    api.calls.filter((c) => c.method === "adminRepos" && c.args[0].limit > 1)
      .length;
  const before = reads();
  await decide(root, dialog, "Approve acme/r070");
  assert.equal(reads(), before);
  assert.equal(names(root).length, 99);
  assert.equal(rows(root)[98], kept);
  assert.equal(
    panel.querySelector(".list-count").textContent,
    "99 of 119 shown",
  );
  named(panel, "Load more").click();
  await settle();
  assert.equal(new Set(names(root)).size, 119);
  assert.equal(names(root).length, 119);
});

test("Reject asks first, naming the repository and its URL", async (t) => {
  const api = queue();
  const { root, dialog, toasts, doc } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
  );
  named(root, "Reject acme/app").click();
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector("#admin-confirm-title").textContent,
    "Reject acme/app?",
  );
  assert.equal(dialog.querySelector(".admin-url").textContent, URL_A);
  assert.match(dialog.textContent, /You can still approve it later\./);
  assert.equal(doc.activeElement, named(dialog, "Cancel"));
  named(dialog, "Cancel").click();
  assert.deepEqual(decisions(api), []);
  named(root, "Reject acme/app").click();
  submit(dialog);
  await settle();
  assert.equal(dialog.open, false);
  assert.deepEqual(decisions(api), [
    { method: "rejectRepo", args: [HASH, URL_A] },
  ]);
  assert.deepEqual(toasts, [["Rejected acme/app"]]);
  assert.deepEqual(names(root), ["acme/two"]);
});

// Changes the stored repository after the panel read it, as an import or another admin does.
const meanwhile = (api, change) => {
  let now = null;
  const list = api.adminRepos;
  const patch = (r) => (now && r.hash === HASH ? { ...r, ...now } : r);
  for (const method of ["approveRepo", "rejectRepo"]) {
    const real = api[method];
    api[method] = async (hash, url) => {
      if (hash !== HASH) return real(hash, url);
      now ??= change;
      api.calls.push({ method: "refused", args: [hash, url] });
      await new Promise((r) => setTimeout(r, 200));
      throw Object.assign(new Error("the server's own words"), {
        code: "conflict",
      });
    };
  }
  // The stored names changed too, so the old one finds nothing.
  api.adminRepos = async (params) => {
    if (now?.name && params.q === "acme/app") return { repos: [], total: 0 };
    const out = await list(params);
    return { ...out, repos: out.repos.map(patch) };
  };
};
const slow = async () => {
  await new Promise((r) => setTimeout(r, 250));
  await settle();
};

for (const change of [
  { url: "https://github.com/evil/app" },
  { url: "https://github.com/evil/app", name: "evil/app" },
])
  test(`a conflict over ${Object.keys(change).join(" and ")} reloads the row by its hash and says why; the next decision asks again`, async (t) => {
    const api = queue();
    meanwhile(api, change);
    const { root, dialog, toasts, doc } = await mount(
      t,
      admin,
      api,
      "#/admin/repos",
      ADMIN,
    );
    named(root, "Approve acme/app").click();
    submit(dialog);
    submit(dialog);
    await settle();
    assert.equal(dialog.open, true);
    await slow();
    assert.equal(dialog.open, false);
    const why =
      "Nothing was decided: its URL changed after it was shown. Check the new one first.";
    assert.deepEqual(toasts, [[why, "error"]]);
    const name = change.name ?? "acme/app";
    assert.deepEqual(names(root), [name, "acme/two"]);
    const [row] = rows(root);
    assert.equal(row.querySelector(".admin-flag").textContent, why);
    assert.equal(row.querySelector(".admin-url").textContent, change.url);
    assert.equal(doc.activeElement, row);
    const sent = () =>
      api.calls.filter((c) => c.method === "refused").map((c) => c.args[1]);
    assert.deepEqual(sent(), [URL_A]);
    named(row, `Approve ${name}`).click();
    assert.equal(dialog.querySelector(".admin-url").textContent, change.url);
    assert.deepEqual(sent(), [URL_A]);
    submit(dialog);
    await slow();
    assert.deepEqual(sent(), [URL_A, change.url]);
  });

test("focus the admin moved elsewhere during a decision stays there", async (t) => {
  const api = queue();
  meanwhile(api, { url: `${URL_A}-new` });
  const { root, dialog, doc } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
  );
  named(root, "Approve acme/app").click();
  submit(dialog);
  // The browser closes a dialog on a second Escape whatever the page says.
  dialog.close();
  const search = root.querySelector("#admin-repo-q");
  search.focus();
  await slow();
  assert.ok(rows(root)[0].querySelector(".admin-flag"));
  assert.equal(doc.activeElement, search);
});

test("rejecting one approved meanwhile closes the question and shows it approved, with the reason", async (t) => {
  const api = queue();
  meanwhile(api, { review: "approved", reviewedBy: "other" });
  const { root, dialog, toasts } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
  );
  named(root, "Reject acme/app").click();
  submit(dialog);
  await slow();
  assert.equal(dialog.open, false);
  assert.match(toasts[0][0], /approved meanwhile/);
  const [row] = rows(root);
  assert.match(
    row.querySelector(".admin-flag").textContent,
    /cannot be rejected/,
  );
  assert.match(row.textContent, /Approved byother/);
  assert.equal(row.querySelector(".admin-decide"), null);
});

test("a repository deleted meanwhile leaves the list; another failure keeps its row and the question", async (t) => {
  const api = queue();
  const { root, dialog, toasts, doc } = await mount(
    t,
    admin,
    api,
    "#/admin/repos",
    ADMIN,
  );
  await api.deleteRepo(HASH);
  await decide(root, dialog, "Approve acme/app");
  assert.deepEqual(toasts, [
    ["Nothing was decided: acme/app is no longer on this server.", "error"],
  ]);
  assert.deepEqual(names(root), ["acme/two"]);
  api.approveRepo = async () => {
    throw new Error("the database is down");
  };
  await decide(root, dialog, "Approve acme/two");
  assert.equal(dialog.open, true);
  assert.equal(
    dialog.querySelector(".form-error").textContent,
    "The database is down",
  );
  assert.equal(doc.activeElement, named(dialog, "Cancel"));
  named(dialog, "Cancel").click();
  assert.equal(doc.activeElement, rows(root)[0]);
});

test("refusedText names each reason in the board's language, never the server's words", () => {
  const was = pending();
  const say = (now, approve = true) => refusedText(was, now, approve);
  assert.match(say({ ...was, url: null }), /no longer has the URL/);
  assert.match(say({ ...was, url: "https://x.example/a/b" }), /URL changed/);
  assert.match(
    say({ ...was, review: "approved" }, false),
    /cannot be rejected/,
  );
  assert.match(say(null), /acme\/app is no longer on this server/);
  for (const now of [was, undefined])
    assert.match(say(now), /changed after it was shown\. Check it again/);
  setLocale("zh-TW");
  assert.match(say(null), /已不在這台伺服器上/);
  assert.match(say(undefined), /請再確認一次/);
});

test("one waiting without a URL offers no decision and says what it needs", async (t) => {
  const api = createFakeApi({
    session: ADMIN,
    repos: [
      pending({ url: null, reviewRequestedBy: null, reviewRequestedAt: null }),
    ],
  });
  const { root } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const [row] = rows(root);
  assert.equal(row.querySelector(".admin-decide"), null);
  assert.match(row.textContent, /nothing to approve yet/);
  assert.match(row.textContent, /Asked byUnknownAsked onUnknown/);
});

test("the panel's review reads in Traditional Chinese", async (t) => {
  setLocale("zh-TW");
  const { root, dialog, toasts } = await mount(
    t,
    admin,
    queue(),
    "#/admin/repos",
    ADMIN,
  );
  assert.equal(
    root.querySelector(".admin-waiting").textContent,
    "2 個儲存庫正在等待核准。",
  );
  assert.match(rows(root)[0].textContent, /等待核准/);
  named(root, "拒絕 acme/app").click();
  assert.match(dialog.textContent, /你之後仍可核准它/);
  named(dialog, "取消").click();
  await decide(root, dialog, "核准 acme/app");
  assert.deepEqual(toasts, [["已核准 acme/app"]]);
});

// ---- Hostile text ----

const HOSTILE = '<img src=x onerror=alert(1)>"><a href="javascript:alert(1)">x';

test("hostile names, URLs and logins stay text, in the panel, its question and the board", async (t) => {
  const evil = pending({
    name: HOSTILE,
    url: `javascript:alert(1)//${HOSTILE}`,
    workspace: "default",
    reviewRequestedBy: HOSTILE,
  });
  const api = createFakeApi({ session: ADMIN, repos: [evil] });
  const { root, dialog } = await mount(t, admin, api, "#/admin/repos", ADMIN);
  const [row] = rows(root);
  assert.equal(row.querySelector(".admin-name").textContent, HOSTILE);
  assert.equal(row.querySelector(".admin-url").textContent, evil.url);
  named(row, `Reject ${HOSTILE}`).click();
  for (const node of [row, dialog]) {
    assert.ok(node.textContent.includes(HOSTILE));
    assert.equal(node.querySelector("a"), null);
    assert.equal(node.querySelector("img"), null);
  }
  const source = await mount(
    t,
    settings,
    createFakeApi({ session: MEMBER, repos: [evil] }),
    `#/repo/settings/source?repo=${HASH}`,
  );
  const panel = source.root.querySelector("#setup-panel-source");
  assert.ok(panel.textContent.includes(evil.url));
  assert.equal(panel.querySelector("a"), null);
});

// ---- What members see ----

const closedApi = (review = "pending", opts = {}) =>
  createFakeApi({
    session: MEMBER,
    repos: [pending({ review })],
    cards: [card(1), card(2, { status: "processing" })],
    ...opts,
  });

test("isClosed, reviewOption and closedLabel", () => {
  assert.deepEqual(
    [undefined, "approved", "pending", "rejected", "other"].map((review) =>
      isClosed({ review }),
    ),
    [false, false, true, true, false],
  );
  assert.equal(isClosed(null), false);
  assert.equal(reviewOption(repo()), "acme/app");
  assert.equal(reviewOption(pending()), "acme/app (Waiting for approval)");
  assert.equal(
    closedLabel("Queue"),
    "Queue: a CardOut admin has not approved this repository",
  );
});

test("the read badge, the notice and the merge checker say waiting or rejected", (t) => {
  const dom = installDom();
  t.after(dom.uninstall);
  const rejected = pending({ review: "rejected" });
  assert.deepEqual(readState(pending()), {
    tone: "warn",
    label: "Waiting for approval",
  });
  assert.deepEqual(readState(rejected), { tone: "alarm", label: "Rejected" });
  const text = (r) => reviewNotice(r)?.textContent;
  assert.match(
    text(pending()),
    /^This repository waits for a CardOut admin's approval\. .*cannot be added, queued or picked.*can still be finished\.$/,
  );
  assert.match(
    text(rejected),
    /^A CardOut admin rejected this repository\..*can still be finished\. An admin can still approve it later\.$/,
  );
  assert.match(text(pending({ url: null })), /only once it has a URL\.$/);
  assert.equal(text(repo()), undefined);
  assert.equal(reviewNotice(pending()).getAttribute("role"), "status");
  // No token or sign-in helps while it is closed.
  const asks = {
    readStatus: "unreadable",
    needsRelink: true,
    linkDeactivated: true,
  };
  assert.ok(
    authNotice(pending(asks), { next: "#/" }).className.includes(
      "review-notice",
    ),
  );
  for (const r of [pending(), rejected]) {
    assert.equal(needsAttention(r), true);
    assert.deepEqual(checkTip(r), {
      state: "never",
      lines: [
        "No merge checks: a CardOut admin has not approved this repository",
      ],
    });
  }
  assert.match(
    attentionAction(rejected, "#/x").getAttribute("aria-label"),
    /rejected this repository/,
  );
});

for (const [review, says] of [
  ["pending", /waits for a CardOut admin's approval/],
  ["rejected", /A CardOut admin rejected this repository/],
])
  test(`the board of a ${review} repository says so and offers no new or queued card`, async (t) => {
    const { root } = await mount(
      t,
      board,
      closedApi(review),
      `#/board?repo=${HASH}`,
    );
    assert.match(root.querySelector(".review-notice").textContent, says);
    assert.equal(root.querySelectorAll(".board-card").length, 2);
    assert.equal(root.querySelector(".add-card"), null);
    const off = named(
      root,
      "Queue: a CardOut admin has not approved this repository",
    );
    assert.equal(off.disabled, true);
  });

test("an empty board that waits says why no card can be added", async (t) => {
  const { root } = await mount(
    t,
    board,
    closedApi("pending", { cards: [] }),
    `#/board?repo=${HASH}`,
  );
  const notice = root.querySelector(".board-notice");
  assert.match(notice.textContent, /once a CardOut admin approves/);
  assert.equal(notice.querySelector("button"), null);
});

test("a decision shows on an open board without a reload, either way", async (t) => {
  const api = closedApi();
  const { root } = await mount(t, board, api, `#/board?repo=${HASH}`);
  const list = api.listRepos;
  let review = "approved";
  api.listRepos = async () =>
    (await list()).map((r) => ({ ...r, review, readStatus: "ok" }));
  api.remote.live({ repos: true });
  await settle();
  assert.equal(root.querySelector(".review-notice"), null);
  assert.ok(root.querySelector(".add-card"));
  assert.equal(named(root, "Queue").disabled, false);
  review = "rejected";
  api.remote.live({ repos: true });
  await settle();
  assert.match(root.querySelector(".review-notice").textContent, /rejected/);
  assert.equal(root.querySelector(".add-card"), null);
});

test("the navbar marks a closed repository and turns New card off, live", async (t) => {
  const dom = installDom();
  t.after(dom.uninstall);
  const api = closedApi();
  const opened = [];
  const toasts = [];
  const nav = createNavbar({
    api,
    go() {},
    badge: dom.doc.createElement("span"),
    win: null,
    media: { matches: false, addEventListener() {}, removeEventListener() {} },
    open: (...args) => opened.push(args),
  });
  t.after(nav.stop);
  nav.show({
    route: parse(`#/board?repo=${HASH}`),
    ctx: { api, session: MEMBER, toast: (...a) => toasts.push(a), go() {} },
  });
  await settle();
  const create = nav.el.querySelector(".nav-new");
  const off = "New card: a CardOut admin has not approved this repository";
  assert.equal(create.getAttribute("aria-disabled"), "true");
  assert.equal(create.getAttribute("aria-label"), off);
  assert.equal(tipOf(create), off);
  assert.match(
    nav.el.querySelector(".icon-button-alarm").getAttribute("aria-label"),
    /waits for a CardOut admin's approval/,
  );
  assert.deepEqual(texts(nav.el, "option"), [
    "acme/app (Waiting for approval)",
  ]);
  nav.create();
  assert.equal(opened.length, 0);
  assert.equal(toasts.length, 1);
  assert.match(toasts[0][0], /^A CardOut admin.*can still be finished/);

  const list = api.listRepos;
  api.listRepos = async () =>
    (await list()).map((r) => ({ ...r, review: "approved", readStatus: "ok" }));
  api.remote.live({ repos: true });
  await settle();
  assert.equal(create.getAttribute("aria-disabled"), null);
  assert.equal(nav.el.querySelector(".icon-button-alarm"), null);
  assert.deepEqual(texts(nav.el, "option"), ["acme/app"]);
  nav.create();
  assert.equal(opened.length, 1);
});

test("cardMenu and cardActions turn off only what files or queues cards", () => {
  const c = { ...card(1), status: "initial", activity: [] };
  const menu = cardMenu(c, { closed: true });
  assert.deepEqual(
    menu.filter((m) => m.disabled).map((m) => m.run),
    ["queue"],
  );
  assert.equal(
    cardMenu(c).some((m) => m.disabled),
    false,
  );
  const off = cardActions(c, [], null, true).filter((a) => a.disabled);
  assert.deepEqual(off.map((a) => a.name).sort(), ["child", "queue"]);
  assert.equal(
    off.some((a) => a.primary),
    false,
  );
  const queued = cardActions({ ...c, status: "queued" }, [], null, true);
  assert.equal(queued.find((a) => a.name === "unqueue").disabled, undefined);
});

test("the card view says so, and a blocked card is not offered Queued", async (t) => {
  const api = closedApi("pending", {
    cards: [card(1, { status: "blocked", blockCause: "decision" })],
  });
  const { doc, dialog, ctx } = await mount(
    t,
    () => null,
    api,
    `#/card/CO-${HASH}-1`,
  );
  t.after(() => hide());
  show(
    {
      ...ctx,
      route: { params: { key: `CO-${HASH}-1` }, query: new URLSearchParams() },
    },
    { base: "#/board" },
  );
  await settle();
  const modal = doc.querySelector(".card-modal");
  assert.match(
    modal.querySelector(".review-notice").textContent,
    /waits for a CardOut admin/,
  );
  modal.querySelector("[data-action=unblock]").click();
  const targets = texts(dialog, "[name=to] option");
  assert.ok(targets.length > 0);
  assert.equal(targets.includes("Queued"), false);
});

test("the Blocked page of a closed repository says so", async (t) => {
  const { root } = await mount(
    t,
    status,
    closedApi(),
    `#/status/blocked?repo=${HASH}`,
  );
  assert.ok(root.querySelector(".review-notice"));
});

test("Repo setup opens on Connection with the state; refresh and issue import wait", async (t) => {
  const { root } = await mount(
    t,
    settings,
    closedApi(),
    `#/repo/settings?repo=${HASH}`,
  );
  const panel = (id) => root.querySelector(`#setup-panel-${id}`);
  assert.equal(
    root.querySelector("#setup-tab-source").getAttribute("aria-selected"),
    "true",
  );
  assert.equal(
    panel("source").querySelector(".read-badge").textContent,
    "Waiting for approval",
  );
  assert.ok(panel("source").querySelector(".review-notice"));
  for (const [tab, name, hint] of [
    ["rules", "Refresh rules", /Not read until a CardOut admin approves/],
    ["issues", "Import issues", /once a CardOut admin approves/],
  ]) {
    assert.equal(named(panel(tab), closedLabel(name)).disabled, true, tab);
    assert.match(panel(tab).textContent, hint);
  }
});

test("a not_approved answer has one clear message, in both languages", async () => {
  const api = createApi({
    fetchFn: async () => ({
      ok: false,
      status: 423,
      json: async () => ({
        error: {
          code: "not_approved",
          message: `repository ${HASH} waits for a CardOut admin's approval`,
        },
      }),
    }),
  });
  const refused = () => api.queueCard("CO-1").then(assert.fail, (err) => err);
  const en = await refused();
  assert.equal(en.code, "not_approved");
  assert.equal(en.status, 423);
  assert.match(en.message, /has not approved this repository/);
  setLocale("zh-TW");
  assert.match((await refused()).message, /尚未核准這個儲存庫/);
});

// ---- Before and after adding ----

const typeIn = (form, name, value) => {
  const input = form.querySelector(`[name=${name}]`);
  input.value = value;
  input.dispatchEvent({ type: "input" });
};

test("Add repository warns on both tabs only while it will wait, and says after that it does", async (t) => {
  const api = closedApi("pending", {
    repos: [],
    cards: [],
    github: [{ fullName: "me/alpha" }, { fullName: "me/beta" }],
  });
  const { root, toasts, ctx } = await mount(t, () => null, api, "#/board");
  const added = [];
  const opts = { ...ctx, github: true, onCreated: (r) => added.push(r) };
  const plain = addRepoView(opts);
  plain.select("manual");
  assert.equal(plain.el.querySelector(".review-warning"), null);

  const view = addRepoView({ ...opts, review: true });
  root.append(view.el);
  await settle();
  const { github, manual } = view.panels;
  for (const panel of [github, manual]) {
    const warning = panel.querySelector(".review-warning");
    assert.match(warning.textContent, /A CardOut admin approves each new/);
    assert.equal(
      panel.querySelector("[type=submit]").getAttribute("aria-describedby"),
      warning.id,
    );
  }

  typeIn(manual, "url", "https://github.com/acme/new");
  submit(manual);
  await settle();
  assert.equal(added[0].review, "pending");
  assert.deepEqual(toasts.pop(), [
    "Registered acme/new; it waits for a CardOut admin's approval",
  ]);

  const box =
    github.querySelector("input[value='me/alpha']") ??
    [...github.querySelectorAll("[name=repo]")][0];
  box.checked = true;
  box.dispatchEvent({ type: "change" });
  submit(github);
  await settle();
  assert.match(
    toasts.pop()[0],
    /^Imported 1 repository.*1 waits for a CardOut/,
  );
  assert.equal(
    github.querySelector(".gh-note").textContent,
    "Imported, waits for approval",
  );
});

test("a picker that needs no review says nothing of it", async (t) => {
  const api = createFakeApi({
    session: ADMIN,
    github: [{ fullName: "me/alpha" }],
  });
  const { ctx } = await mount(t, () => null, api, "#/board", ADMIN);
  const { form, ready } = repoPicker(ctx);
  await ready;
  assert.equal(form.querySelector(".review-warning"), null);
});

test("a first URL warns, then says that it waits", async (t) => {
  const api = createFakeApi({
    session: MEMBER,
    repos: [repo({ url: null, name: "legacy" })],
  });
  const { toasts, root, ctx } = await mount(t, () => null, api, "#/board");
  const [legacy] = await api.listRepos();
  assert.equal(
    sourceForm({ ...ctx, repo: legacy }).querySelector(".review-warning"),
    null,
  );
  const holder = globalThis.document.createElement("div");
  holder.append(sourceForm({ ...ctx, repo: legacy, review: true }));
  root.append(holder);
  assert.ok(holder.querySelector(".review-warning"));
  typeIn(holder, "url", URL_A);
  submit(holder);
  await settle();
  assert.deepEqual(toasts, [
    ["Added the URL to legacy; it waits for a CardOut admin's approval"],
  ]);
  assert.equal((await api.listRepos())[0].review, "pending");
});

test("the import preview shows each URL and state as text, and the result names what waits", async (t) => {
  const api = createFakeApi({
    session: MEMBER,
    repos: [
      repo({ hash: "HERE00AA", name: "me/no", url: URL_A, review: "rejected" }),
      repo({ hash: "HERE00BB", name: "me/yes", url: `${URL_A}-yes` }),
    ],
  });
  const { root, ctx } = await mount(t, () => null, api, "#/board");
  const s = workspaceImportSection({
    ...ctx,
    slug: () => "default",
    relinkHref: (h) => `#/repo/settings/source?repo=${h}`,
  });
  root.append(s.node);
  const file = (...repositories) =>
    new File(
      [JSON.stringify({ format: "cardout-board", version: 4, repositories })],
      "b.json",
    );
  const one = (hash, name, url) => ({ hash, name, url, cards: [] });
  await s.pick(
    file(
      one("NEW000CC", HOSTILE, "javascript:alert(1)"),
      one("HERE00AA", "me/no", URL_A),
      one("HERE00BB", "me/yes", `${URL_A}-yes`),
    ),
  );
  await settle();
  const items = [...s.node.querySelectorAll(".ws-import-preview li")];
  assert.deepEqual(
    items.map((li) => [
      li.querySelector(".ws-import-url").textContent,
      li.querySelector(".ws-import-review")?.textContent ?? null,
    ]),
    [
      ["javascript:alert(1)", "Will wait for a CardOut admin's approval"],
      [URL_A, "Stays rejected by a CardOut admin"],
      [`${URL_A}-yes`, null],
    ],
  );
  assert.ok(items[0].textContent.includes(HOSTILE));
  assert.equal(s.node.querySelector(".ws-import-preview a"), null);

  await s.pick(file(one("NEW000CC", "me/new", `${URL_A}-new`)));
  await s.run();
  await settle();
  assert.deepEqual(texts(s.node, ".ws-import-waiting li"), ["me/new"]);
});

test("the member's words read in Traditional Chinese", (t) => {
  const dom = installDom();
  t.after(dom.uninstall);
  setLocale("zh-TW");
  assert.match(
    reviewNotice(pending()).textContent,
    /等待 CardOut 管理員核准.*仍可完成/,
  );
  assert.match(
    reviewNotice(pending({ review: "rejected" })).textContent,
    /拒絕了這個儲存庫.*之後仍可核准/,
  );
  assert.equal(readState(pending()).label, "等待核准");
  assert.equal(reviewOption(pending()), "acme/app（等待核准）");
  assert.equal(tr("review.before").includes("核准"), true);
});

test("a refused Alt+Right leaves the narrow board on its column", async (t) => {
  const api = closedApi();
  const { root } = await mount(t, board, api, `#/board?repo=${HASH}`, MEMBER, {
    narrow: true,
  });
  const tile = root.querySelector(`.board-card[data-key="CO-${HASH}-1"]`);
  tile.focus();
  const event = { type: "keydown", key: "ArrowRight", altKey: true };
  tile.dispatchEvent(event);
  await settle();
  assert.ok(api.calls.some((c) => c.method === "queueCard"));
  api.remote.live({ repos: true });
  await settle();
  const shown = [...root.querySelectorAll(".pile")].filter((p) =>
    p.classList.contains("is-current"),
  );
  assert.deepEqual(
    shown.map((p) => p.className.match(/pile-(\w+)/)[1]),
    ["initial"],
  );
});
