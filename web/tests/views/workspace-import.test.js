// Tests for views/workspace-import.js: the import dialog's preview, its replace
// guard, its limits and its result.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  MAX_IMPORT_BYTES,
  canImport,
  confirmsImport,
  workspaceImportSection,
} from "../../static/js/views/workspace-import.js";

const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
};

const ws = (role, slug = "acme") => ({
  slug,
  name: slug,
  role,
  createdAt: "2026-11-01T00:00:00Z",
});

const board = (...repositories) =>
  new File(
    [JSON.stringify({ format: "cardout-board", version: 1, repositories })],
    "cardout-acme-2026-12-09.json",
    { type: "application/json" },
  );

const repo = (hash, name, n) => ({
  hash,
  name,
  url: `https://github.com/${name}`,
  cards: Array.from({ length: n }, (_, i) => ({
    key: `CO-${hash}-${i + 1}`,
    id: i + 1,
    subject: `Card ${i + 1}`,
  })),
});

// acme holds HERE00AA with two cards; other holds ELSE00BB.
function fakeApi(opts = {}) {
  const api = createFakeApi({
    repos: [
      { hash: "HERE00AA", name: "me/here", workspace: "acme" },
      { hash: "ELSE00BB", name: "me/else", workspace: "other" },
    ],
    cards: [
      { key: "CO-HERE00AA-1", id: 1, repo: "HERE00AA", subject: "a" },
      { key: "CO-HERE00AA-2", id: 2, repo: "HERE00AA", subject: "b" },
    ],
    workspaces: [ws("admin"), ws("owner", "other")],
    ...opts,
  });
  api.setWorkspace("acme");
  return api;
}

function mount(api) {
  const dom = installDom();
  const toasts = [];
  const s = workspaceImportSection({
    api,
    toast: (...args) => toasts.push(args),
    slug: () => api.workspace() ?? "default",
    relinkHref: (hash) => `#/w/acme/repo/settings/source?repo=${hash}`,
  });
  dom.doc.body.append(s.node);
  const q = (sel) => s.node.querySelector(sel);
  const button = s.node.querySelector("button");
  const replace = q(".ws-import-replace-input");
  const confirm = q("#ws-import-confirm");
  const type = (value) => {
    confirm.value = value;
    confirm.dispatchEvent({ type: "input" });
  };
  const tick = (on) => {
    replace.checked = on;
    replace.dispatchEvent({ type: "change" });
  };
  const choose = async (file) => {
    q("#ws-import-file").files = [file];
    q("#ws-import-file").dispatchEvent({ type: "change" });
    await settle();
  };
  return { s, q, button, type, tick, choose, toasts, stop: dom.uninstall };
}

const imports = (api) =>
  api.calls.filter((c) => c.method === "importWorkspace");
const items = (node) =>
  node ? node.querySelectorAll("li").map((li) => li.textContent) : [];

test("canImport needs a clean preview, and a ticked replace with the slug for a repo here", () => {
  const clean = { added: [{}], replaced: [], refused: [] };
  const swap = { added: [], replaced: [{}], refused: [] };
  const ok = { replace: true, typed: " acme ", slug: "acme" };
  assert.equal(canImport(null, ok), false);
  assert.equal(
    canImport(clean, { replace: false, typed: "", slug: "acme" }),
    true,
  );
  assert.equal(canImport({ ...clean, refused: ["no"] }, ok), false);
  assert.equal(canImport(swap, ok), true);
  assert.equal(canImport(swap, { ...ok, replace: false }), false);
  assert.equal(canImport(swap, { ...ok, typed: "acm" }), false);
  assert.equal(confirmsImport("acme", "Acme"), false);
});

test("picking a file previews what it adds and replaces, and writes nothing", async () => {
  const api = fakeApi();
  const { q, button, choose, stop } = mount(api);
  assert.equal(button.disabled, true);
  assert.equal(q(".ws-import-replace").hidden, true);
  await choose(
    board(repo("NEW000CC", "me/new", 3), repo("HERE00AA", "me/here", 1)),
  );
  const preview = q(".ws-import-preview");
  assert.deepEqual(items(preview), [
    "me/new (NEW000CC): 3 cards",
    "me/here (HERE00AA): 1 card from the file, in place of the 2 cards here",
  ]);
  assert.equal(
    preview.querySelector(".setup-hint").textContent,
    "Afterwards this workspace holds 2 repositories and 4 cards.",
  );
  assert.deepEqual(
    imports(api).map((c) => c.args[1]),
    [{ dryRun: true, replace: true, confirm: "acme" }],
  );
  // Nothing written: the dry run left the workspace as it was.
  const repos = await api.listRepos();
  assert.deepEqual(
    repos.map((r) => r.hash),
    ["HERE00AA"],
  );
  assert.equal(q(".ws-import-replace").hidden, false);
  assert.equal(button.disabled, true);
  stop();
});

test("a repo already here imports only once replace is ticked and the slug typed", async () => {
  const api = fakeApi();
  const { q, button, choose, tick, type, s, toasts, stop } = mount(api);
  await choose(board(repo("HERE00AA", "me/here", 1)));
  const block = q(".ws-import-replace");
  assert.match(
    block.textContent,
    /deletes, for good.*cards with comments and history, and their tokens/,
  );
  assert.equal(
    block.querySelector(".field-label").textContent,
    "Type acme to confirm",
  );
  const confirm = q("#ws-import-confirm");
  assert.equal(confirm.disabled, true);
  type("acme");
  assert.equal(button.disabled, true);
  tick(true);
  assert.equal(confirm.disabled, false);
  type("acm");
  assert.equal(button.disabled, true);
  await s.run();
  assert.equal(imports(api).length, 1);
  assert.equal(
    q("#ws-import-error").textContent,
    "Type this workspace's slug exactly as shown",
  );
  type("acme");
  assert.equal(button.disabled, false);
  // Unticking clears the slug again.
  tick(false);
  assert.equal(confirm.value, "");
  assert.equal(button.disabled, true);
  tick(true);
  type("acme");
  q("form").dispatchEvent({ type: "submit" });
  await settle();
  assert.deepEqual(imports(api).at(-1).args[1], {
    dryRun: false,
    replace: true,
    confirm: "acme",
  });
  assert.deepEqual(toasts.at(-1), ["Imported 1 repository and 1 card"]);
  const cards = await api.listCards({ repo: "HERE00AA" });
  assert.equal(cards.length, 1);
  stop();
});

test("a refused preview says why and cannot be imported", async () => {
  const api = fakeApi({
    plan: {
      name: "free",
      maxRepos: 1,
      maxMembers: null,
      maxCards: null,
      state: "ok",
      graceUntil: null,
    },
  });
  const { q, button, choose, s, stop } = mount(api);
  await choose(
    board(repo("ELSE00BB", "me/else", 1), repo("NEW000CC", "me/new", 1)),
  );
  assert.equal(
    q(".ws-import-error, #ws-import-error").textContent.startsWith(
      "This file cannot be imported:",
    ),
    true,
  );
  assert.deepEqual(items(q("#ws-import-error")), [
    "Repository ELSE00BB belongs to another workspace on this server; a workspace cannot be copied within one server",
    "The free plan allows 1 repositories, and this import would make 2",
  ]);
  assert.equal(button.disabled, true);
  assert.equal(q(".ws-import-replace").hidden, true);
  await s.run();
  assert.equal(imports(api).length, 1);
  stop();
});

test("a file over 50 MiB is refused before it is sent, as the server's 413 is", async () => {
  const api = fakeApi();
  const { q, button, choose, stop } = mount(api);
  await choose({ name: "big.json", size: MAX_IMPORT_BYTES + 1 });
  assert.deepEqual(items(q("#ws-import-error")), [
    "The file is over 50 MiB: import it on the server with cardout import instead",
  ]);
  assert.equal(imports(api).length, 0);
  assert.equal(button.disabled, true);
  api.importWorkspace = async () => {
    const { ApiError } = await import("../../static/js/lib/api.js");
    throw new ApiError("too_large", "over", 413);
  };
  await choose(board(repo("NEW000CC", "me/new", 1)));
  assert.deepEqual(items(q("#ws-import-error")), [
    "The file is over 50 MiB: import it on the server with cardout import instead",
  ]);
  assert.equal(button.disabled, true);
  stop();
});

test("a file that is not a board file is refused with the server's reason", async () => {
  const api = fakeApi();
  const { q, button, choose, stop } = mount(api);
  await choose(new File(["{}"], "x.json"));
  assert.deepEqual(items(q("#ws-import-error")), [
    "The file is not a cardout-board file",
  ]);
  assert.equal(button.disabled, true);
  stop();
});

test("the result names the workspace's totals and links each repo that needs re-linking", async () => {
  const api = fakeApi();
  const { q, button, choose, toasts, stop } = mount(api);
  await choose(
    board(repo("NEW000CC", "me/new", 2), repo("NEW000DD", "me/two", 1)),
  );
  assert.equal(button.disabled, false);
  q("form").dispatchEvent({ type: "submit" });
  await settle();
  assert.deepEqual(imports(api).at(-1).args[1], {
    dryRun: false,
    replace: false,
    confirm: undefined,
  });
  const result = q(".ws-import-result");
  assert.match(
    result.textContent,
    /^Imported\. This workspace now holds 3 repositories and 5 cards\.These repositories need re-linking/,
  );
  assert.deepEqual(
    result.querySelectorAll("a").map((a) => [a.textContent, a.attrs.href]),
    [
      ["me/new", "#/w/acme/repo/settings/source?repo=NEW000CC"],
      ["me/two", "#/w/acme/repo/settings/source?repo=NEW000DD"],
    ],
  );
  assert.deepEqual(toasts.at(-1), ["Imported 2 repositories and 3 cards"]);
  // The form starts over for the next file.
  assert.equal(q(".ws-import-preview"), null);
  assert.equal(button.disabled, true);
  stop();
});

test("a repo the workspace's GitHub App reads needs no re-linking", async () => {
  const api = fakeApi({
    app: { installs: {}, linked: { installationId: 1, account: "me" } },
  });
  const { q, choose, s, stop } = mount(api);
  await choose(board(repo("NEW000CC", "me/new", 1)));
  await s.run();
  assert.equal(q(".ws-import-result").querySelectorAll("a").length, 0);
  stop();
});

test("a failed import says why, in zh-TW too", async () => {
  const api = fakeApi();
  const { q, choose, s, toasts, stop } = mount(api);
  await choose(board(repo("NEW000CC", "me/new", 1)));
  api.importWorkspace = () =>
    Promise.reject(
      Object.assign(new Error("workspace acme is read only"), {
        code: "read_only",
      }),
    );
  setLocale("zh-TW");
  try {
    await s.run();
  } finally {
    setLocale("en");
  }
  assert.deepEqual(toasts.at(-1), [
    "匯入失敗：Workspace acme is read only",
    "error",
  ]);
  assert.equal(
    q("#ws-import-error").textContent,
    "匯入失敗：Workspace acme is read only",
  );
  stop();
});

test("a file picked while another imports keeps its own preview", async () => {
  const api = fakeApi();
  const { q, choose, s, stop } = mount(api);
  await choose(board(repo("NEW000CC", "me/new", 1)));
  const running = s.run();
  await choose(board(repo("NEW000DD", "me/two", 2)));
  await running;
  await settle();
  assert.match(
    q(".ws-import-preview").textContent,
    /me\/two \(NEW000DD\): 2 cards/,
  );
  assert.match(q(".ws-import-result").textContent, /^Imported\./);
  stop();
});
