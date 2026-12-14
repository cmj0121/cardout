// Tests for views/workspace-export.js: who may export a workspace and the file
// the button downloads.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { ApiError } from "../../static/js/lib/api.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  canExport,
  workspaceExportSection,
} from "../../static/js/views/workspace-export.js";

const settle = async () => {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
};

const NOW = "2026-12-09T08:00:00.000Z";
const ws = (role, slug = "default") => ({
  slug,
  name: slug,
  role,
  createdAt: "2026-11-01T00:00:00Z",
});

function mount(api) {
  const dom = installDom();
  const toasts = [];
  const saved = [];
  const s = workspaceExportSection({
    api,
    toast: (...args) => toasts.push(args),
    save: (filename, blob) => saved.push({ filename, blob }),
  });
  dom.doc.body.append(s.node);
  const button = s.node.querySelector("button");
  return { s, button, toasts, saved, stop: dom.uninstall };
}

test("canExport is for owners and admins, or anyone while sign-in is off", () => {
  const on = { authEnabled: true, user: { login: "me" } };
  assert.equal(canExport(on, { role: "owner" }), true);
  assert.equal(canExport(on, { role: "admin" }), true);
  // manageData answers null for a member or a viewer.
  assert.equal(canExport(on, null), false);
  assert.equal(canExport({ authEnabled: true, user: null }, null), false);
  assert.equal(canExport({ authEnabled: false, user: null }, null), true);
  assert.equal(canExport(undefined, null), true);
});

test("the button downloads the workspace's board file under its slug and date", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "me/demo", workspace: "acme" }],
    cards: [{ key: "CO-AB12CD34-1", repo: "AB12CD34", subject: "One" }],
    workspaces: [ws("admin", "acme")],
    now: () => NOW,
  });
  api.setWorkspace("acme");
  const { s, button, toasts, saved, stop } = mount(api);
  assert.equal(button.attrs["aria-label"], "Export workspace");
  assert.equal(s.node.querySelector("h2").textContent, "Export workspace");
  button.click();
  assert.equal(button.disabled, true);
  await settle();
  assert.equal(button.disabled, false);
  assert.equal(saved.length, 1);
  assert.equal(saved.at(-1).filename, "cardout-acme-2026-12-09.json");
  const file = JSON.parse(await saved.at(-1).blob.text());
  assert.equal(file.format, "cardout-board");
  assert.deepEqual(
    file.cards.map((c) => c.key),
    ["CO-AB12CD34-1"],
  );
  assert.deepEqual(toasts.at(-1), ["Downloaded cardout-acme-2026-12-09.json"]);
  stop();
});

test("a failed export says why in an error toast and saves nothing", async () => {
  const api = createFakeApi({ workspaces: [ws("viewer")] });
  const { s, toasts, saved, stop } = mount(api);
  await s.run();
  assert.deepEqual(saved, []);
  assert.deepEqual(toasts, [
    [
      "Export failed: Only an owner or admin of this workspace can manage it",
      "error",
    ],
  ]);
  api.exportWorkspace = () =>
    Promise.reject(new ApiError("network", "cannot reach the server", 0));
  setLocale("zh-TW");
  try {
    await s.run();
  } finally {
    setLocale("en");
  }
  assert.deepEqual(toasts.at(-1), [
    "匯出失敗：Cannot reach the server",
    "error",
  ]);
  stop();
});
