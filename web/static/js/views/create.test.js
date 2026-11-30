import { test } from "node:test";
import assert from "node:assert/strict";

import {
  assignField,
  checkAssign,
  parentOptions,
  parseAC,
  sentence,
  trackDirty,
} from "./create.js";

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
