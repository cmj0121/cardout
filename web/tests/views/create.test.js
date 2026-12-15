// Tests for views/create.js: the New card form's fields and checks, and the
// cards it creates.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  assignField,
  checkAssign,
  parentOptions,
  parseAC,
  render,
  routineToggle,
  sentence,
  trackDirty,
} from "../../static/js/views/create.js";
import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { settle } from "../support/helpers.js";

test("trackDirty flags the form only while a value differs from the start", () => {
  const realFormData = globalThis.FormData;
  const listeners = {};
  const form = {
    values: { subject: "", ac: "" },
    attrs: new Set(),
    addEventListener: (type, fn) => (listeners[type] = fn),
    setAttribute: (name) => form.attrs.add(name),
    removeAttribute: (name) => form.attrs.delete(name),
  };
  globalThis.FormData = class {
    constructor(f) {
      return Object.entries(f.values);
    }
  };
  try {
    const dirty = trackDirty(form);
    form.values.subject = "Ship";
    listeners.input();
    assert.ok(form.attrs.has("data-dirty"));
    form.values.subject = "";
    listeners.change();
    assert.ok(!form.attrs.has("data-dirty"));
    form.values.ac = "first";
    listeners.input();
    dirty.clear();
    assert.ok(!form.attrs.has("data-dirty"));
    dirty.check();
    assert.ok(form.attrs.has("data-dirty"));
    dirty.rebase();
    assert.ok(!form.attrs.has("data-dirty"));
    listeners.input();
    assert.ok(!form.attrs.has("data-dirty"));
  } finally {
    globalThis.FormData = realFormData;
  }
});

test("parseAC keeps one trimmed criterion per non-empty line", () => {
  assert.deepEqual(parseAC("  first \r\n\n second\n   \nthird"), [
    "first",
    "second",
    "third",
  ]);
  assert.deepEqual(parseAC(""), []);
  assert.deepEqual(parseAC(null), []);
});

const card = (key, repo, rank, parent = null) => ({
  key,
  repo,
  rank,
  parent,
  subject: `S${key}`,
});

test("parentOptions lists only the chosen repo, as a tree in rank order", () => {
  const cards = [
    card("A-3", "A", 2, "A-1"),
    card("B-1", "B", 0),
    card("A-1", "A", 1),
    card("A-2", "A", 0),
    card("A-4", "A", 3, "A-3"),
  ];
  assert.deepEqual(parentOptions(cards, "A"), [
    { value: "A-2", label: "A-2 SA-2" },
    { value: "A-1", label: "A-1 SA-1" },
    { value: "A-3", label: "\u00a0\u00a0\u2013 A-3 SA-3" },
    { value: "A-4", label: "\u00a0\u00a0\u00a0\u00a0\u2013 A-4 SA-4" },
  ]);
  assert.deepEqual(
    parentOptions(cards, "B").map((o) => o.value),
    ["B-1"],
  );
  assert.deepEqual(parentOptions(cards, "C"), []);
});

test("parentOptions orders by sparse and negative ranks, then by id", () => {
  const cards = [
    { ...card("A-4", "A", 65536), id: 4 },
    { ...card("A-3", "A", 0), id: 3 },
    { ...card("A-2", "A", 0), id: 2 },
    { ...card("A-1", "A", -131072), id: 1 },
    { ...card("A-5", "A", 32768), id: 5 },
  ];
  assert.deepEqual(
    parentOptions(cards, "A").map((o) => o.value),
    ["A-1", "A-2", "A-3", "A-5", "A-4"],
  );
});

test("parentOptions treats a card whose parent is elsewhere as a root", () => {
  const cards = [card("A-1", "A", 0, "B-9")];
  assert.deepEqual(
    parentOptions(cards, "A").map((o) => o.value),
    ["A-1"],
  );
});

test("parentOptions drops the excluded card and its whole subtree", () => {
  const cards = [
    card("A-1", "A", 0),
    card("A-2", "A", 1, "A-1"),
    card("A-3", "A", 2, "A-2"),
    card("A-4", "A", 3),
  ];
  assert.deepEqual(
    parentOptions(cards, "A", { exclude: "A-2" }).map((o) => o.value),
    ["A-1", "A-4"],
  );
});

test("parentOptions leaves out closed cards but keeps their children", () => {
  const cards = [
    { ...card("A-1", "A", 0), status: "closed" },
    card("A-2", "A", 1, "A-1"),
    { ...card("A-3", "A", 2), status: "closed", derived: true },
  ];
  assert.deepEqual(parentOptions(cards, "A"), [
    { value: "A-2", label: "A-2 SA-2" },
    { value: "A-3", label: "A-3 SA-3" },
  ]);
  assert.deepEqual(
    parentOptions(cards, "A", { keep: "A-1" }).map((o) => o.value),
    ["A-1", "A-2", "A-3"],
  );
});

test("sentence capitalises store messages", () => {
  assert.equal(sentence("subject is required"), "Subject is required");
});

test("checkAssign mirrors the server's agent and model rules", () => {
  assert.deepEqual(checkAssign({}), {});
  assert.deepEqual(checkAssign({ agent: "  ", model: "" }), {});
  assert.deepEqual(checkAssign({ agent: null, model: null }), {});
  assert.deepEqual(
    checkAssign({ agent: " Codex ", model: "claude-opus-4-6[1m]" }),
    {},
  );
  for (const model of [
    "opus",
    "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
    "openai/gpt-5",
  ])
    assert.deepEqual(checkAssign({ model }), {}, model);
  for (const agent of ["1claude", "-x", "co dex", "codex_1", "a".repeat(41)])
    assert.ok(checkAssign({ agent }).agent, agent);
  for (const model of ["-opus", ".x", "opus 4", "m".repeat(101)])
    assert.ok(checkAssign({ model }).model, model);
  assert.equal(
    checkAssign({ agent: "a".repeat(41) }).agent,
    "Agent is 41 characters, the limit is 40",
  );
});

test("assignField finds the agent or model a server message is about", () => {
  assert.equal(
    assignField(
      "agent must start with a letter and hold only letters, digits and -",
    ),
    "agent",
  );
  assert.equal(
    assignField("model is 101 characters, the limit is 100"),
    "model",
  );
  assert.equal(assignField("subject is required"), null);
});

test("routineToggle is on only for a task, and a type change away clears it", () => {
  const { doc, uninstall } = installDom();
  try {
    const select = doc.createElement("select");
    const off = routineToggle(select, "story", true);
    assert.equal(off.input.disabled, true);
    assert.equal(off.input.checked, false);

    const on = routineToggle(select, "task", true);
    assert.equal(on.input.disabled, false);
    assert.equal(on.input.checked, true);
    assert.equal(on.input.attrs.name, "routine");
    assert.match(on.field.textContent, /Routine task/);
    select.value = "bug";
    select.dispatchEvent({ type: "change" });
    assert.equal(on.input.disabled, true);
    assert.equal(on.input.checked, false);
    select.value = "task";
    select.dispatchEvent({ type: "change" });
    assert.equal(on.input.disabled, false);
  } finally {
    uninstall();
  }
});

test("the create form files a routine task when its box is ticked", async () => {
  const { doc, uninstall } = installDom();
  const real = globalThis.FormData;
  const values = {
    repo: "A",
    type: "task",
    subject: "Weekly Dependabot",
    summary: "",
    ac: "",
    parent: "",
    agent: "",
    model: "",
    place: "bottom",
  };
  globalThis.FormData = class {
    constructor() {
      this.map = new Map(Object.entries(values));
    }
    get(name) {
      return this.map.get(name) ?? null;
    }
    [Symbol.iterator]() {
      return this.map[Symbol.iterator]();
    }
  };
  try {
    const api = createFakeApi({ repos: [{ hash: "A", name: "a" }] });
    const root = doc.createElement("dialog");
    doc.body.append(root);
    const made = [];
    render(root, {
      api,
      toast() {},
      onCreated: (card) => made.push(card),
    });
    await settle();
    const form = root.querySelector(".create-form");
    const submit = form.querySelector("button[type=submit]");
    assert.equal(submit.getAttribute("aria-label"), "Create card");
    assert.equal(submit.querySelector("svg").attrs.class, "icon icon-deal");
    const box = form.querySelector("input[name=routine]");
    assert.equal(box.disabled, false);
    box.checked = true;
    await form.listeners.submit[0].fn({
      preventDefault() {},
      currentTarget: form,
    });
    assert.equal(made.length, 1);
    assert.equal(made[0].routine, true);
    assert.equal(
      api.calls.find((c) => c.method === "createCard").args[0].routine,
      true,
    );

    const type = form.querySelector("select[name=type]");
    type.value = "epic";
    type.dispatchEvent({ type: "change" });
    assert.equal(box.disabled, true);
    values.type = "epic";
    await form.listeners.submit[0].fn({
      preventDefault() {},
      currentTarget: form,
    });
    assert.equal(made.at(-1).type, "epic");
    assert.equal(made.at(-1).routine, false);
  } finally {
    globalThis.FormData = real;
    uninstall();
  }
});

// A FormData the fake DOM can build: every field empty.
function emptyFormData() {
  const real = globalThis.FormData;
  globalThis.FormData = class {
    get() {
      return "";
    }
    *[Symbol.iterator]() {}
  };
  return () => (globalThis.FormData = real);
}

test("the create form folds its secondary fields and files on Ctrl+Enter", async () => {
  const { doc, uninstall } = installDom();
  const restore = emptyFormData();
  try {
    const api = createFakeApi({ repos: [{ hash: "A", name: "a" }] });
    const root = doc.createElement("dialog");
    doc.body.append(root);
    render(root, { api, toast() {} });
    await settle();
    const form = root.querySelector(".create-form");
    const more = form.querySelector(".create-more");
    assert.equal(more.tag ?? more.tagName?.toLowerCase(), "details");
    assert.equal(more.getAttribute("open"), null, "folded at first");
    for (const name of ["repo", "parent", "agent", "model", "routine", "place"])
      assert.ok(more.querySelector(`[name=${name}]`), name);
    for (const name of ["type", "subject", "summary", "ac"])
      assert.equal(more.querySelector(`[name=${name}]`), null, name);
    assert.equal(
      form.getAttribute("aria-keyshortcuts"),
      "Control+Enter Meta+Enter",
    );

    let sent = 0;
    form.requestSubmit = () => sent++;
    const key = (init) => {
      let stopped = false;
      form.listeners.keydown[0].fn({
        ...init,
        preventDefault: () => (stopped = true),
      });
      return stopped;
    };
    assert.equal(key({ key: "Enter" }), false);
    assert.equal(key({ key: "a", ctrlKey: true }), false);
    assert.equal(key({ key: "Enter", ctrlKey: true }), true);
    assert.equal(key({ key: "Enter", metaKey: true }), true);
    assert.equal(sent, 2);
  } finally {
    restore();
    uninstall();
  }
});

test("a preset parent opens the create form's secondary fields", async () => {
  const { doc, uninstall } = installDom();
  const restore = emptyFormData();
  try {
    const api = createFakeApi({ repos: [{ hash: "A", name: "a" }] });
    const root = doc.createElement("dialog");
    doc.body.append(root);
    render(root, { api, toast() {}, preset: { repo: "A", parent: "CO-A-1" } });
    await settle();
    assert.notEqual(
      root.querySelector(".create-more").getAttribute("open"),
      null,
    );
  } finally {
    restore();
    uninstall();
  }
});
